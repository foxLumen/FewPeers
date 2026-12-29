package agents

import (
	"strings"

	"fewpeers/internal/agent"
)

// Pi also reports estimates calculated from local prices.
func piProviderCost(usage object) *float64 {
	cost := obj(usage["cost"])
	if total, ok := cost["total"].(float64); ok && total >= 0 && total <= 1e9 && cost["totalFromProvider"] == true {
		return &total
	}
	return nil
}

// Pi's streaming usage is cumulative for one assistant message. All-zero
// updates are placeholders until the final usage is confirmed.
type piMeter struct {
	latest        object
	responseModel string
	unmetered     bool // An earlier assistant message had no usage at all.
}

func (meter *piMeter) observeModel(messages ...object) {
	for _, message := range messages {
		if id := str(message["responseModel"]); id != "" {
			meter.responseModel = id
		}
	}
}

// Pi's session selector is stable even if the provider resolves an alias.
// Track the actual response for cost and self-review, never for routing.
func (meter *piMeter) record(result *agent.Result, receipt object) {
	actual := result.NativeModel
	if meter.responseModel != "" {
		provider, _, _ := strings.Cut(result.NativeModel, "/")
		id := strings.TrimPrefix(meter.responseModel, provider+"/")
		actual = piModelID(object{"provider": provider, "id": id})
	}
	if result.Metrics.Requests > 0 && result.Model != actual {
		result.Metrics.MixedModel = true
		result.Metrics.Partial = true
	}
	result.Model = actual
	meter.responseModel = ""
	if receipt != nil {
		recordUsage(result, "pi", receipt)
	}
	if meter.unmetered {
		result.Metrics.RequestsPartial = result.Metrics.Requests > 0
		result.Metrics.CostPartial = result.Metrics.CostUSD != nil
	}
}

var piTokenFields = [...]string{"input", "output", "cacheRead", "cacheWrite"}

func measuredPiUsage(usage object, allowZero bool) bool {
	if count := tokenCount(usage["totalTokens"]); count != nil && (allowZero || *count > 0) {
		return true
	}
	for _, key := range piTokenFields {
		if count := tokenCount(usage[key]); count != nil && (allowZero || *count > 0) {
			return true
		}
	}
	return piProviderCost(usage) != nil
}

// Resolve all projections of one event before comparing it to the stream.
// Pi RPC's top-level fields take precedence over nested copies. Keep the
// provider flag and amount together, never taking a local price estimate.
func piProjection(allowZero bool, snapshots ...object) object {
	var current object
	for _, usage := range snapshots {
		if !measuredPiUsage(usage, allowZero) {
			continue
		}
		if current == nil {
			current = object{}
		}
		if current["cost"] == nil && piProviderCost(usage) != nil {
			current["cost"] = usage["cost"]
		}
		mergePiProjection(current, usage)
	}
	return current
}

// Never pair an older copy's cache with a different input or output.
// Add the read/write split as a unit, only if it fits the receipt. An
// incompatible split does not invalidate the measured input or output.
func mergePiProjection(current, usage object) {
	var known, main, cache int
	hasFields := false
	for _, key := range piTokenFields {
		old, next := tokenCount(current[key]), tokenCount(usage[key])
		if old != nil {
			if next != nil && *next != *old {
				return
			}
			known += *old
			hasFields = true
		} else if next != nil {
			if key == "input" || key == "output" {
				main += *next
			} else {
				cache += *next
			}
		}
	}
	total, nextTotal := tokenCount(current["totalTokens"]), tokenCount(usage["totalTokens"])
	if total != nil && nextTotal != nil && *total != *nextTotal {
		// Both receipts identify different cumulative snapshots, even
		// if borrowing a new bucket would exactly fill the first total.
		return
	}
	if total == nil {
		total = nextTotal
	}
	if total != nil && hasFields && known+main > *total {
		return
	}
	if total != nil && current["totalTokens"] == nil {
		current["totalTokens"] = usage["totalTokens"]
	}
	for _, key := range piTokenFields {
		if current[key] != nil || tokenCount(usage[key]) == nil {
			continue
		}
		if (key == "cacheRead" || key == "cacheWrite") && total != nil && known+main+cache > *total {
			continue
		}
		current[key] = usage[key]
	}
}

// Cumulative fields replace earlier values. A field that only appeared
// in the stream is still evidence, but the final receipt is incomplete.
func (meter *piMeter) merge(current object) bool {
	partial := false
	if current["cost"] == nil && meter.latest["cost"] != nil {
		current["cost"] = meter.latest["cost"]
	}
	var reported, carried int
	hasBreakdown := false
	for _, key := range piTokenFields {
		previous := tokenCount(meter.latest[key])
		if count := tokenCount(current[key]); count != nil {
			hasBreakdown = true
			reported += *count
			if previous != nil && *count < *previous {
				partial = true
			}
		} else if previous != nil {
			carried += *previous
			partial = true
		}
	}
	// A total alone cannot replace or split measured fields. If the new
	// breakdown plus older buckets would exceed its total,
	// keep only the new breakdown instead of guessing which buckets fit.
	if total := tokenCount(current["totalTokens"]); total != nil && reported+carried != *total {
		partial = true
		if !hasBreakdown && carried > 0 {
			// The only measured breakdown still belongs to the previous
			// snapshot. A new total alone cannot replace its denominator.
			current["totalTokens"] = meter.latest["totalTokens"]
		} else if reported+carried > *total {
			return true
		}
	}
	oldInput, nextInput := tokenCount(meter.latest["input"]), tokenCount(current["input"])
	changedInput := oldInput != nil && nextInput != nil && *oldInput != *nextInput
	for _, key := range piTokenFields {
		if current[key] == nil && meter.latest[key] != nil {
			// A corrected prompt invalidates its earlier cache split.
			if changedInput && (key == "cacheRead" || key == "cacheWrite") {
				continue
			}
			current[key] = meter.latest[key]
		}
	}
	return partial
}

func (meter *piMeter) update(snapshots ...object) {
	if receipt := piProjection(false, snapshots...); receipt != nil {
		meter.merge(receipt)
		meter.latest = receipt
	}
}

func (meter *piMeter) interrupted(result *agent.Result) {
	if meter.latest != nil {
		if meter.latest["cost"] != nil {
			result.Metrics.CostPartial = true
		}
		meter.record(result, meter.latest)
		result.Metrics.Partial = true
		meter.latest = nil
	}
	meter.responseModel = ""
}

func (meter *piMeter) finish(result *agent.Result, message object) {
	// Both local errors and cancellation can synthesize an EMPTY_USAGE
	// message. Only a successful stop confirms an all-zero snapshot.
	meter.observeModel(message)
	receipt := piProjection(message["stopReason"] == "stop", obj(message["usage"]))
	if receipt["cost"] == nil && meter.latest["cost"] != nil {
		result.Metrics.CostPartial = true
	}
	partial := receipt == nil
	if partial {
		receipt = meter.latest
		// A completed message is evidence of a gap, not a request count.
		// A synthesized local abort without usage is neither.
		if receipt == nil && (message["stopReason"] == "stop" || message["stopReason"] == "length") {
			meter.unmetered = true
		}
	} else {
		partial = meter.merge(receipt)
	}
	meter.latest = nil
	meter.record(result, receipt)
	result.Metrics.Partial = result.Metrics.Partial || partial
}
