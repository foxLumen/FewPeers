package agents

import (
	"math"
	"time"

	"fewpeers/internal/agent"
)

func elapsedMS(start time.Time) int64 {
	return max(1, time.Since(start).Milliseconds())
}

func tokenCount(raw any) *int {
	value, ok := raw.(float64)
	if !ok || value < 0 || value > math.MaxInt32 || value != math.Trunc(value) {
		return nil
	}
	count := int(value)
	return &count
}

func reportedUsage(m agent.Metrics) bool {
	return m.InputKnown || m.OutputKnown || m.CacheRead != nil || m.CacheWrite != nil || m.CostUSD != nil
}

// Pi and standard ACP input exclude cache buckets. Codex and Grok's own
// PromptUsage include cache in the reported input. Reconcile each receipt
// separately so a missing field never changes another request's breakdown.
func recordUsage(result *agent.Result, route string, usage object) {
	var part agent.Result
	metrics := &part.Metrics
	var input, output *int
	switch route {
	case "pi":
		input = tokenCount(usage["input"])
		output = tokenCount(usage["output"])
		metrics.CacheRead = tokenCount(usage["cacheRead"])
		metrics.CacheWrite = tokenCount(usage["cacheWrite"])
		metrics.CostUSD = piProviderCost(usage)
	case "acp", "antigravity", "grok":
		input = tokenCount(usage["inputTokens"])
		output = tokenCount(usage["outputTokens"])
		metrics.CacheRead = tokenCount(usage["cachedReadTokens"])
		metrics.CacheWrite = tokenCount(usage["cachedWriteTokens"])
		if route == "grok" {
			if metrics.CacheRead == nil {
				metrics.CacheRead = tokenCount(usage["cacheReadTokens"])
			}
			if metrics.CacheWrite == nil {
				metrics.CacheWrite = tokenCount(usage["cacheCreationTokens"])
			}
		}
	case "codex":
		input = tokenCount(usage["inputTokens"])
		output = tokenCount(usage["outputTokens"])
		metrics.CacheRead = tokenCount(usage["cachedInputTokens"])
		metrics.CacheWrite = tokenCount(usage["cacheWriteInputTokens"])
	}
	// These clients flatten missing upstream cache counts into zero. The
	// normalized payload cannot distinguish that case from a measured zero.
	if route == "codex" || route == "antigravity" || route == "pi" {
		metrics.CacheReadUnverified = metrics.CacheRead != nil && *metrics.CacheRead == 0
		metrics.CacheWriteUnverified = metrics.CacheWrite != nil && *metrics.CacheWrite == 0
	}
	if input != nil {
		part.InputTokens = *input
		metrics.InputKnown = true
		if route == "pi" || route == "acp" || route == "antigravity" {
			if *input == 0 || !metrics.CacheReadUnverified && !metrics.CacheWriteUnverified {
				metrics.Uncached = input
			}
			if metrics.CacheRead != nil {
				part.InputTokens += *metrics.CacheRead
			}
			if metrics.CacheWrite != nil {
				part.InputTokens += *metrics.CacheWrite
			}
		}
	}
	if output != nil {
		part.OutputTokens = *output
		metrics.OutputKnown = true
	}
	if !reportedUsage(*metrics) && tokenCount(usage["totalTokens"]) == nil {
		result.Metrics.Partial = true
		return
	}
	// Here input excludes reads and writes. An absent bucket can only
	// be ruled out by a matching total from this same receipt.
	if (route == "pi" || route == "acp" || route == "antigravity") && input != nil {
		incomplete := metrics.CacheRead == nil || metrics.CacheWrite == nil ||
			metrics.CacheReadUnverified || metrics.CacheWriteUnverified
		if total := tokenCount(usage["totalTokens"]); total != nil && output != nil {
			part.InputSubtotal = *total != part.InputTokens+part.OutputTokens
		} else {
			part.InputSubtotal = incomplete && (part.InputTokens > 0 || part.OutputTokens > 0)
		}
	}
	// Pi can default a missing prompt or completion to zero and rebuild
	// totalTokens from the same buckets. A one-sided receipt cannot prove
	// that the other side was free. Keep positive cache amounts as subtotals.
	if route == "pi" && (part.InputTokens > 0 || part.OutputTokens > 0) {
		if input != nil && *input == 0 {
			metrics.InputKnown = part.InputTokens > 0
			metrics.Uncached = nil
			part.InputSubtotal = true
		}
		metrics.OutputKnown = part.OutputTokens > 0
	}
	metrics.Partial = !metrics.InputKnown || !metrics.OutputKnown
	agent.AddUsage(result, part, result.Metrics.Requests > 0 || reportedUsage(result.Metrics))
	// Each Pi assistant message and each deduplicated Codex response is a
	// single receipt. ACP prompt and per-model totals can span many calls.
	if route == "pi" || route == "codex" {
		result.Metrics.Requests++
	}
}

// Reconcile overlapping totals, never sum them. Once the normalized input
// matches, a missing output does not invalidate a measured cache breakdown.
func reconcileUsage(current, candidate agent.Result) agent.Result {
	a, b := current.Metrics, candidate.Metrics
	if !reportedUsage(b) ||
		a.InputKnown && (!b.InputKnown || current.InputTokens != candidate.InputTokens) ||
		a.OutputKnown && b.OutputKnown && current.OutputTokens != candidate.OutputTokens ||
		a.CacheRead != nil && b.CacheRead != nil && *a.CacheRead != *b.CacheRead ||
		a.CacheWrite != nil && b.CacheWrite != nil && *a.CacheWrite != *b.CacheWrite {
		return current
	}
	// Prefer the more detailed breakdown only if it accounts for the known
	// buckets. Keep writes and the corresponding uncached subtotal together.
	covers := (a.CacheRead == nil || b.CacheRead != nil && b.UnpairedRead <= a.UnpairedRead) &&
		(a.CacheWrite == nil || b.CacheWrite != nil && b.UnpairedWrite <= a.UnpairedWrite) &&
		(a.PairedInput <= b.PairedInput || a.UnpairedRead == b.UnpairedRead)
	if !a.InputKnown {
		// Without a common input, only accept a receipt that repeats every
		// known field. A shared zero read alone is not enough.
		if covers && (!a.OutputKnown || b.OutputKnown) {
			return candidate
		}
		return current
	}
	adds := a.CacheRead == nil && b.CacheRead != nil || a.CacheWrite == nil && b.CacheWrite != nil ||
		b.PairedInput > a.PairedInput || b.UnpairedRead < a.UnpairedRead || b.UnpairedWrite < a.UnpairedWrite ||
		a.Partial && !b.Partial
	if covers && adds {
		current, candidate = candidate, current
	}
	m, other := &current.Metrics, candidate.Metrics
	if !m.OutputKnown && other.OutputKnown {
		current.OutputTokens, m.OutputKnown = candidate.OutputTokens, true
	}
	m.CacheReadUnverified = m.CacheReadUnverified || other.CacheReadUnverified
	m.CacheWriteUnverified = m.CacheWriteUnverified || other.CacheWriteUnverified
	// Preserve the wider same-source read sample when its paired numerator
	// agrees. Never turn unpaired reads into hits on a different input.
	if m.CacheRead != nil && other.CacheRead != nil && m.UnpairedRead == other.UnpairedRead &&
		other.PairedInput > m.PairedInput {
		m.PairedRead, m.PairedInput = other.PairedRead, other.PairedInput
	}
	return current
}

// Grok's ACP prompt metadata and standard usage can describe the same calls.
// Prefer the prompt totals, never add the per-model reports on top of them.
func recordACPUsage(result *agent.Result, route string, reply object) {
	usage := obj(obj(reply["_meta"])["usage"])
	if route != "grok" {
		protocol := "acp"
		if route == "antigravity" || route == "gemini" {
			protocol = "antigravity"
		}
		recordUsage(result, protocol, obj(reply["usage"]))
		return
	}
	var summary, byModel agent.Result
	recordUsage(&summary, "grok", usage)
	models := obj(usage["modelUsage"])
	var calls, counted, milliseconds int
	haveDuration := len(models) > 0
	for _, raw := range models {
		model := obj(raw)
		recordUsage(&byModel, "grok", model)
		if count := tokenCount(model["modelCalls"]); count != nil {
			calls += *count
			counted++
		}
		if elapsed := tokenCount(model["apiDurationMs"]); elapsed != nil {
			milliseconds += *elapsed
		} else {
			haveDuration = false
		}
	}
	summary = reconcileUsage(summary, byModel)
	if standard := obj(reply["usage"]); len(standard) > 0 {
		var receipt agent.Result
		recordUsage(&receipt, "acp", standard)
		// An inclusive Grok total can confirm the denominator of a sparse
		// standard receipt for the same prompt.
		m := &receipt.Metrics
		prompt := tokenCount(usage["inputTokens"])
		if prompt != nil && usage["usageIsIncomplete"] != true && m.InputKnown && m.CacheRead != nil && *prompt == receipt.InputTokens {
			m.PairedInput, m.PairedRead = receipt.InputTokens, *m.CacheRead
		}
		summary = reconcileUsage(summary, receipt)
	}
	// Model-specific rates cannot be applied to a multi-model aggregate.
	summary.Metrics.MixedModel = len(models) > 1
	subtotal := false
	if count := tokenCount(usage["modelCalls"]); count != nil {
		summary.Metrics.Requests, summary.Metrics.RequestsKnown = *count, true
	} else if counted > 0 {
		// A per-model record may aggregate many calls. A missing count
		// cannot be inferred from the number of models or the tool events.
		subtotal = counted < len(models)
		summary.Metrics.Requests, summary.Metrics.RequestsKnown = calls, !subtotal || calls > 0
		summary.Metrics.Partial = summary.Metrics.Partial || subtotal
	}
	if elapsed := tokenCount(usage["apiDurationMs"]); elapsed != nil {
		milliseconds, haveDuration = *elapsed, true
	}
	if haveDuration {
		summary.Metrics.ModelMS, summary.Metrics.ModelMSKnown = int64(milliseconds), true
	}
	if usage["usageIsIncomplete"] == true {
		summary.Metrics.Partial = true
	}
	summary.Metrics.RequestsPartial = subtotal && summary.Metrics.RequestsKnown
	result.InputTokens, result.OutputTokens, result.Metrics = summary.InputTokens, summary.OutputTokens, summary.Metrics
}

// Codex can publish two overlapping streams. They have different identities
// (thread total vs. response ID), so choose one set of receipts for this turn.
type codexMeter struct {
	lastTotal   *int
	responses   map[string]bool
	thread, raw agent.Result
}

func (meter *codexMeter) observe(method string, params object) {
	switch method {
	case "thread/tokenUsage/updated":
		usage := obj(params["tokenUsage"])
		total := tokenCount(obj(usage["total"])["totalTokens"])
		if total != nil && meter.lastTotal != nil && *total == *meter.lastTotal {
			return
		}
		if last := obj(usage["last"]); len(last) > 0 {
			recordUsage(&meter.thread, "codex", last)
			meter.lastTotal = total
		}
	case "rawResponse/completed":
		id := str(params["responseId"])
		usage := obj(params["usage"])
		if !validID.MatchString(id) || len(usage) == 0 || meter.responses[id] {
			return
		}
		if meter.responses == nil {
			meter.responses = make(map[string]bool)
		}
		meter.responses[id] = true
		recordUsage(&meter.raw, "codex", usage)
	}
}
func (meter *codexMeter) finish(result *agent.Result) {
	chosen := meter.thread
	if meter.raw.Metrics.Requests > chosen.Metrics.Requests {
		if meter.raw.Metrics.Partial && (meter.raw.InputTokens < chosen.InputTokens || meter.raw.OutputTokens < chosen.OutputTokens) {
			chosen.Metrics.Requests = meter.raw.Metrics.Requests
			chosen.Metrics.Partial = true
		} else {
			chosen = meter.raw
		}
	} else if meter.raw.Metrics.Requests == chosen.Metrics.Requests {
		chosen = reconcileUsage(chosen, meter.raw)
	}
	result.InputTokens, result.OutputTokens, result.Metrics = chosen.InputTokens, chosen.OutputTokens, chosen.Metrics
}
