package agents

import (
	"testing"

	"fewpeers/internal/agent"
)

func TestExternalUsagePartialCache(t *testing.T) {
	var result agent.Result
	recordUsage(&result, "codex", object{"inputTokens": 100.0, "outputTokens": 7.0, "cachedInputTokens": 25.0})
	recordUsage(&result, "codex", object{"inputTokens": 20.0, "outputTokens": 0.0})
	metrics := result.Metrics
	if result.InputTokens != 120 || result.OutputTokens != 7 || metrics.Requests != 2 || !metrics.InputKnown || !metrics.OutputKnown || !metrics.Partial ||
		metrics.CacheRead == nil || *metrics.CacheRead != 25 || metrics.PairedInput != 100 || metrics.Uncached != nil || metrics.CacheWrite != nil {
		t.Fatalf("incomplete cache incorrectly extrapolated or discarded: %+v", result)
	}
}

func TestExternalUsageInvalidCache(t *testing.T) {
	var result agent.Result
	recordUsage(&result, "codex", object{"inputTokens": 3.0, "outputTokens": 0.0, "cachedInputTokens": 4.0})
	if !result.Metrics.Partial || result.InputTokens != 3 || !result.Metrics.OutputKnown || result.Metrics.CacheRead != nil || result.Metrics.Uncached != nil {
		t.Fatalf("invalid cache split: %+v", result)
	}
}

func TestPiEstimatedAndBilledCosts(t *testing.T) {
	var result agent.Result
	for _, billed := range []bool{true, false} {
		recordUsage(&result, "pi", object{"input": 1.0, "cacheRead": 4.0, "cacheWrite": 3.0, "output": 7.0, "reasoning": 2.0, "cost": object{"total": 0.2, "totalFromProvider": billed}})
	}
	if result.Metrics.Partial || !result.Metrics.CostPartial || result.Metrics.CostUSD == nil || *result.Metrics.CostUSD != 0.2 || result.InputTokens != 16 || result.OutputTokens != 14 {
		t.Fatalf("unknown cost or duplicated usage: %+v", result)
	}
}

func TestExternalRequestNeedsReportedUsage(t *testing.T) {
	for _, tc := range []struct {
		route string
		usage object
		count int
	}{
		{"pi", nil, 0}, {"pi", object{"input": 0.0, "output": 0.0}, 1}, {"pi", object{"cost": object{"total": 0.01, "totalFromProvider": true}}, 1},
		{"pi", object{"cost": object{"total": 0.01}}, 0}, {"codex", object{"totalTokens": 5.0}, 1}, {"codex", object{"inputTokens": -1.0}, 0},
	} {
		var result agent.Result
		recordUsage(&result, tc.route, tc.usage)
		if result.Metrics.Requests != tc.count {
			t.Errorf("%s counted %+v with %v", tc.route, result.Metrics, tc.usage)
		}
	}
}

func TestPiLocalAbortDoesNotCountAsInference(t *testing.T) {
	manager, req := fixture(t, "pi", "pi-aborted")
	req.Target.Model = "a/test-model"
	result, err := manager.Run(t.Context(), req, func(agent.Progress) {})
	if err == nil || result.Metrics.Requests != 0 || !result.Metrics.Partial {
		t.Fatal("inferred request from local abort", result, err)
	}
}

func TestSeparateCacheBucketsNeedCoverageForTotalInput(t *testing.T) {
	for _, route := range []string{"pi", "acp", "antigravity"} {
		t.Run(route, func(t *testing.T) {
			for _, withTotal := range []bool{false, true} {
				u := object{"inputTokens": 70.0, "outputTokens": 10.0, "cachedReadTokens": 30.0}
				if route == "pi" {
					u = object{"input": 70.0, "output": 10.0, "cacheRead": 30.0}
				}
				if withTotal {
					u["totalTokens"] = 110.0
				}
				var result agent.Result
				recordUsage(&result, route, u)
				m := result.Metrics
				if result.InputTokens != 100 || result.OutputTokens != 10 || m.CacheRead == nil || *m.CacheRead != 30 || m.Uncached == nil || *m.Uncached != 70 || m.CacheWrite != nil || m.Partial == withTotal || (m.PairedInput == 100 && m.PairedRead == 30) != withTotal {
					t.Fatalf("total=%v: lost measured parts or claimed complete usage: %+v", withTotal, result)
				}
			}
		})
	}
}

func TestPiFreshInputSurvivesAnotherUnverifiedWrite(t *testing.T) {
	var got agent.Result
	recordUsage(&got, "pi", object{"input": 60.0, "cacheRead": 40.0, "output": 7.0, "totalTokens": 107.0})
	recordUsage(&got, "pi", object{"input": 50.0, "cacheRead": 10.0, "cacheWrite": 0.0, "output": 5.0, "totalTokens": 65.0})
	m := got.Metrics
	if !m.Partial || got.InputTokens != 160 || got.OutputTokens != 12 || m.PairedInput != 160 || m.PairedRead != 50 ||
		m.Uncached == nil || *m.Uncached != 60 || m.UnsplitWithRead != 50 || !m.CacheWriteUnverified {
		t.Fatalf("unrelated default zero changed prior measured input: %+v", got)
	}
}

func TestClientPlaceholderNeedsConfirmedTotal(t *testing.T) {
	for _, route := range []string{"pi", "antigravity"} {
		for _, total := range []any{nil, 120.0, 110.0} {
			u := object{"inputTokens": 70.0, "cachedReadTokens": 30.0, "cachedWriteTokens": 0.0, "outputTokens": 10.0, "totalTokens": total}
			if route == "pi" {
				u = object{"input": 70.0, "cacheRead": 30.0, "cacheWrite": 0.0, "output": 10.0, "totalTokens": total}
			}
			var got agent.Result
			recordUsage(&got, route, u)
			m := got.Metrics
			paired := total == 110.0
			if m.CacheRead == nil || *m.CacheRead != 30 || !m.CacheWriteUnverified || m.Partial == paired ||
				(m.PairedInput == 100 && m.PairedRead == 30) != paired {
				t.Errorf("%s total=%v: fabricated denominator or dropped read: %+v", route, total, m)
			}
		}
	}
}

func TestPiReconstructedTotalDoesNotProveAllHits(t *testing.T) {
	// Two different provider responses can collapse to this receipt if
	// the adapter received no prompt count and reconstructed the total.
	for _, read := range []float64{0, 30} {
		u := object{"input": 0.0, "cacheRead": read, "cacheWrite": 0.0, "output": 10.0}
		if read > 0 {
			u["totalTokens"] = read + 10
		}
		var got agent.Result
		recordUsage(&got, "pi", u)
		m := got.Metrics
		if !m.Partial || m.PairedInput != 0 || m.PairedRead != 0 || m.CacheRead == nil || *m.CacheRead != int(read) || got.OutputTokens != 10 {
			t.Fatalf("derived an input total from placeholders: %+v", got)
		}
	}
}

func TestPiReconstructedZeroDoesNotProveMissingBuckets(t *testing.T) {
	for _, input := range []float64{0, 10} {
		u := object{"input": input, "output": 10 - input, "cacheRead": 0.0, "cacheWrite": 0.0, "totalTokens": 10.0}
		var got agent.Result
		recordUsage(&got, "pi", u)
		m := got.Metrics
		if !m.Partial || m.InputKnown != (input > 0) || m.OutputKnown != (input == 0) || m.Uncached != nil ||
			got.InputTokens != int(input) || got.OutputTokens != 10-int(input) {
			t.Fatalf("pi placeholder treated as measured: %+v", got)
		}
	}
}

func TestPiCorrectedInputCannotInheritCache(t *testing.T) {
	for _, total := range []any{nil, 140.0} {
		var meter piMeter
		meter.update(object{"input": 80.0, "output": 5.0, "cacheRead": 10.0, "cacheWrite": 5.0})
		var got agent.Result
		meter.finish(&got, object{"stopReason": "stop", "usage": object{"input": 100.0, "output": 10.0, "totalTokens": total}})
		m := got.Metrics
		if got.InputTokens != 100 || got.OutputTokens != 10 || m.PairedInput != 0 || m.CacheRead != nil || m.CacheWrite != nil || !m.Partial {
			t.Fatalf("cache came from a different prompt count: %+v", got)
		}
	}
}
