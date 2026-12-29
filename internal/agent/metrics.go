package agent

import (
	"cmp"
	"encoding/json"
	"time"
)

// A provider may emit usage alongside the terminal choice, in a later
// metadata-only frame or both. Keep one snapshot per HTTP exchange.
type tokenUsage struct {
	Prompt, Completion, Hit, Miss *int
	Cached, Write                 *int
	CostUSD                       *float64
}

// Usage is optional metadata. A malformed counter must not discard the
// answer or discard the other counters in the same receipt.
func (usage *tokenUsage) UnmarshalJSON(raw []byte) error {
	var fields, details map[string]json.RawMessage
	_ = json.Unmarshal(raw, &fields)
	_ = json.Unmarshal(fields["prompt_tokens_details"], &details)
	*usage = tokenUsage{
		Prompt:     metricCount(fields["prompt_tokens"]),
		Completion: metricCount(fields["completion_tokens"]),
		Hit:        metricCount(fields["prompt_cache_hit_tokens"]),
		Miss:       metricCount(fields["prompt_cache_miss_tokens"]),
		Cached:     metricCount(details["cached_tokens"]),
		Write:      metricCount(details["cache_write_tokens"]),
		CostUSD:    metricNumber(fields["cost_usd"]),
	}
	return nil
}

func metricNumber(raw json.RawMessage) *float64 {
	var value *float64
	if len(raw) > 0 && json.Unmarshal(raw, &value) == nil {
		return value
	}
	return nil
}

func metricCount(raw json.RawMessage) *int {
	value := metricNumber(raw)
	if value == nil || *value < 0 || *value > 1<<30 || float64(int(*value)) != *value {
		return nil
	}
	count := int(*value)
	return &count
}

func validCount(value *int) bool {
	return value != nil && *value >= 0 && *value <= 1<<30
}

func changedCount(earlier, current *int) bool {
	return validCount(earlier) && validCount(current) && *earlier != *current
}

func (usage tokenUsage) update(result *Result) {
	metrics := &result.Metrics
	changedInput := validCount(usage.Prompt) && metrics.InputKnown && result.InputTokens != *usage.Prompt
	if validCount(usage.Prompt) {
		result.InputTokens = *usage.Prompt
		metrics.InputKnown = true
	}
	if validCount(usage.Completion) {
		result.OutputTokens = *usage.Completion
		metrics.OutputKnown = true
	}

	read := usage.Hit
	if !validCount(read) {
		read = usage.Cached
	}
	// Some providers duplicate the read count in two fields. Conflicting
	// values cannot prove a hit or a miss. A corrected snapshot also cannot
	// inherit a breakdown tied to the earlier input or split.
	conflict := changedCount(usage.Hit, usage.Cached)
	if conflict || changedInput || changedCount(metrics.CacheRead, read) ||
		changedCount(metrics.CacheWrite, usage.Write) || changedCount(metrics.Uncached, usage.Miss) {
		metrics.CacheRead, metrics.CacheWrite, metrics.Uncached = nil, nil, nil
	}
	if conflict {
		metrics.Partial = true
	} else {
		if validCount(read) {
			metrics.CacheRead = read
		}
		if validCount(usage.Miss) {
			metrics.Uncached = usage.Miss
		}
	}
	if validCount(usage.Write) {
		metrics.CacheWrite = usage.Write
	}
	if usage.CostUSD != nil && *usage.CostUSD >= 0 && *usage.CostUSD <= 1e9 {
		metrics.CostUSD = usage.CostUSD
	}
}

func reportedCount(value *int) int {
	if value == nil {
		return 0
	}
	return *value
}

// A missing input can still have reliable cache counts. Keep their
// provenance before merging, even if another request supplied input.
func (usage Result) cacheBreakdown() Metrics {
	metrics := usage.Metrics
	if !metrics.InputKnown {
		metrics.UnpairedRead = reportedCount(metrics.CacheRead)
		metrics.UnpairedWrite = reportedCount(metrics.CacheWrite)
		metrics.UnpairedUncached = reportedCount(metrics.Uncached)
		return metrics
	}
	remainder := usage.InputTokens - reportedCount(metrics.CacheRead) - reportedCount(metrics.CacheWrite)
	if remainder < reportedCount(metrics.Uncached) ||
		(metrics.CacheRead != nil && metrics.Uncached != nil && *metrics.Uncached != remainder) {
		metrics.CacheRead, metrics.CacheWrite, metrics.Uncached = nil, nil, nil
		metrics.Partial = true
		return metrics
	}
	read := metrics.CacheRead != nil && !metrics.CacheReadUnverified
	write := metrics.CacheWrite != nil && !metrics.CacheWriteUnverified
	if read && !usage.InputSubtotal {
		metrics.PairedInput, metrics.PairedRead = usage.InputTokens, *metrics.CacheRead
	}
	// Do not use another exchange's write or fresh count to classify
	// this exchange's residual input.
	remainder -= reportedCount(metrics.Uncached)
	switch {
	case read && write && metrics.Uncached == nil:
		metrics.Uncached = &remainder
	case read && !write:
		metrics.UnsplitWithRead = remainder
	case write && !read:
		metrics.UnsplitWithWrite = remainder
	}
	return metrics
}

func sumReported[Number int | float64](total, part *Number) *Number {
	if total == nil {
		return part
	}
	if part == nil {
		return total
	}
	sum := *total + *part
	return &sum
}

// AddUsage combines the token and cost values reported for one request.
// Set prior when at least one earlier request contributed to this result.
func AddUsage(result *Result, usage Result, prior bool) {
	result.addUsage(usage, prior, "")
}

// A direct request without a reported model uses the selection for comparison
// only. Keep the receipt empty when no exchange supplied an actual model.
func (result *Result) addUsage(usage Result, prior bool, selected string) {
	before, next := cmp.Or(result.Model, selected), cmp.Or(usage.Model, selected)
	if prior && before != "" && next != "" && before != next {
		result.Metrics.Partial = true
		result.Metrics.MixedModel = true
	}
	if usage.Model != "" {
		result.Model = usage.Model
	}
	result.InputTokens += usage.InputTokens
	result.OutputTokens += usage.OutputTokens
	total, part := &result.Metrics, usage.cacheBreakdown()
	// A known subtotal remains useful even if a different request omitted it.
	if usage.InputSubtotal || part.Partial || (prior && (total.InputKnown != part.InputKnown || total.OutputKnown != part.OutputKnown ||
		(total.CacheRead == nil) != (part.CacheRead == nil) || (total.CacheWrite == nil) != (part.CacheWrite == nil) ||
		(total.Uncached == nil) != (part.Uncached == nil))) {
		total.Partial = true
	}
	total.InputKnown = total.InputKnown || part.InputKnown
	total.OutputKnown = total.OutputKnown || part.OutputKnown
	total.CacheReadUnverified = total.CacheReadUnverified || part.CacheReadUnverified
	total.CacheWriteUnverified = total.CacheWriteUnverified || part.CacheWriteUnverified
	total.CacheRead = sumReported(total.CacheRead, part.CacheRead)
	total.CacheWrite = sumReported(total.CacheWrite, part.CacheWrite)
	total.Uncached = sumReported(total.Uncached, part.Uncached)
	total.PairedInput += part.PairedInput
	total.PairedRead += part.PairedRead
	total.UnsplitWithRead += part.UnsplitWithRead
	total.UnsplitWithWrite += part.UnsplitWithWrite
	total.UnpairedRead += part.UnpairedRead
	total.UnpairedWrite += part.UnpairedWrite
	total.UnpairedUncached += part.UnpairedUncached
	// Omitted service charges do not change measured token coverage.
	total.CostPartial = total.CostPartial || part.CostPartial ||
		prior && (total.CostUSD == nil) != (part.CostUSD == nil)
	total.CostUSD = sumReported(total.CostUSD, part.CostUSD)
}

type runTimer struct {
	start    time.Time
	first    time.Duration
	model    time.Duration
	observer time.Duration
	requests int
}

func (timer *runTimer) beginRequest() func() {
	start := time.Now()
	timer.requests++
	return func() { timer.model += time.Since(start) }
}

func (timer *runTimer) finish(result *Result) {
	result.Metrics.Requests = timer.requests
	result.Metrics.RequestsKnown = true
	result.Metrics.ModelMSKnown = timer.requests > 0
	result.Metrics.ModelMS = (timer.model - timer.observer).Milliseconds()
	result.Metrics.FirstTokenMS = timer.first.Milliseconds()
	result.Metrics.DurationMS = time.Since(timer.start).Milliseconds()
}
