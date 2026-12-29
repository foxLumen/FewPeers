package agents

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"fewpeers/internal/agent"
)

func TestGrokACPUsesFullPromptOnce(t *testing.T) {
	var got agent.Result
	usage := object{"inputTokens": 100.0, "outputTokens": 7.0, "cachedReadTokens": 40.0, "cacheCreationTokens": 15.0, "modelCalls": 3.0, "apiDurationMs": 560.0, "modelUsage": object{
		"a": object{"modelCalls": 1.0, "inputTokens": 40.0}, "b": object{"modelCalls": 2.0, "inputTokens": 60.0},
	}}
	recordACPUsage(&got, "grok", object{"usage": object{"inputTokens": 45.0, "outputTokens": 7.0, "cachedReadTokens": 40.0, "cachedWriteTokens": 15.0}, "_meta": object{"usage": usage}})
	m := got.Metrics
	if got.InputTokens != 100 || got.OutputTokens != 7 || m.Requests != 3 || m.ModelMS != 560 || m.CacheRead == nil || *m.CacheRead != 40 || m.Uncached == nil || *m.Uncached != 45 || m.PairedInput != 100 || m.CacheWrite == nil || *m.CacheWrite != 15 {
		t.Fatalf("lost or double-counted Grok usage: %+v", got)
	}
}

func TestGrokACPUsesPerModelEvidence(t *testing.T) {
	var got agent.Result
	usage := object{"usageIsIncomplete": true, "modelUsage": object{
		"a": object{"inputTokens": 100.0, "cachedReadTokens": 10.0, "outputTokens": 2.0, "modelCalls": 2.0, "apiDurationMs": 360.0},
		"b": object{"inputTokens": 200.0, "outputTokens": 3.0, "modelCalls": 3.0, "apiDurationMs": 290.0},
	}}
	recordACPUsage(&got, "grok", object{"_meta": object{"usage": usage}})
	m := got.Metrics
	if got.InputTokens != 300 || got.OutputTokens != 5 || m.Requests != 5 || m.ModelMS != 650 || !m.Partial || m.CacheRead == nil || *m.CacheRead != 10 || m.PairedInput != 100 {
		t.Fatalf("partial samples must not share denominators: %+v", got)
	}

	// A write subtotal from one model cannot narrow the prompt's confirmed
	// read coverage. Nor does it prove a zero write count for the other model.
	for _, tc := range []struct {
		name                     string
		summaryRead, secondWrite any
		paired, write            int
	}{
		{"only model reads", nil, nil, 100, 5},
		{"full prompt reads", 10.0, nil, 300, 5},
		{"complete writes", 10.0, 7.0, 300, 12},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got agent.Result
			recordACPUsage(&got, "grok", object{"_meta": object{"usage": object{
				"inputTokens": 300.0, "outputTokens": 5.0, "cachedReadTokens": tc.summaryRead,
				"modelUsage": object{
					"a": object{"inputTokens": 100.0, "outputTokens": 2.0, "cachedReadTokens": 10.0, "cachedWriteTokens": 5.0},
					"b": object{"inputTokens": 200.0, "outputTokens": 3.0, "cachedWriteTokens": tc.secondWrite},
				},
			}}})
			m := got.Metrics
			if got.InputTokens != 300 || got.OutputTokens != 5 || m.CacheRead == nil || *m.CacheRead != 10 ||
				m.PairedInput != tc.paired || m.UnpairedRead != 0 || m.CacheWrite == nil || *m.CacheWrite != tc.write ||
				tc.secondWrite == nil && (!m.Partial || m.Uncached == nil || *m.Uncached != 85) {
				t.Fatalf("model breakdown changed confirmed coverage: %+v", got)
			}
		})
	}
}

func TestACPExplicitZeroAndMissingUsage(t *testing.T) {
	for _, tc := range []struct {
		input object
		route string
		known bool
	}{
		{object{"_meta": object{"usage": object{"modelCalls": 0.0, "apiDurationMs": 0.0}}}, "grok", true},
		{object{"_meta": object{"usage": object{"modelCalls": -1.0, "apiDurationMs": 0.5}}}, "grok", false},
		{object{"_meta": object{"usage": object{"modelCalls": 2.0, "apiDurationMs": 30.0}}}, "antigravity", false},
		{object{"durationMs": 99.0, "stopReason": "end_turn"}, "grok", false},
	} {
		var got agent.Result
		recordACPUsage(&got, tc.route, tc.input)
		if m := got.Metrics; m.Requests != 0 || m.ModelMS != 0 || m.RequestsKnown != tc.known || m.ModelMSKnown != tc.known || m.CacheRead != nil {
			t.Errorf("zero or unsupported metadata: %+v", m)
		}
	}
}

func TestStandardACPPromptUsageKeepsTokensWithoutInventingCalls(t *testing.T) {
	for _, route := range []string{"antigravity", "cursor"} {
		t.Run(route, func(t *testing.T) {
			for _, n := range []float64{0, 4} {
				var got agent.Result
				recordACPUsage(&got, route, object{
					"usage": object{"inputTokens": n, "outputTokens": n * 2, "cachedReadTokens": n * 3, "cachedWriteTokens": n * 4},
					"_meta": object{"usage": object{"modelCalls": 9.0}},
				})
				m := got.Metrics
				if m.Requests != 0 || m.RequestsKnown || m.Partial || !m.InputKnown || !m.OutputKnown ||
					got.InputTokens != int(n*8) || got.OutputTokens != int(n*2) || m.PairedInput != got.InputTokens ||
					m.Uncached == nil || *m.Uncached != int(n) || m.CacheRead == nil || *m.CacheRead != int(n*3) ||
					m.CacheWrite == nil || *m.CacheWrite != int(n*4) {
					t.Errorf("incorrect aggregate usage: %+v", got)
				}
			}
			var partial agent.Result
			recordACPUsage(&partial, route, object{"usage": object{"cachedReadTokens": 6.0, "outputTokens": 0.0}})
			if m := partial.Metrics; m.Requests != 0 || m.RequestsKnown || !m.Partial || m.InputKnown ||
				!m.OutputKnown || partial.OutputTokens != 0 || m.CacheRead == nil || *m.CacheRead != 6 ||
				m.UnpairedRead != 6 || m.PairedInput != 0 {
				t.Errorf("lost or extrapolated partial usage: %+v", partial)
			}
		})
	}
}

func TestRelayUsageCountsActualCallsAlongsideAggregateTokens(t *testing.T) {
	for _, tc := range []struct {
		name    string
		metrics agent.Metrics
		calls   int
		partial bool
	}{
		{"complete ACP aggregate", agent.Metrics{InputKnown: true, OutputKnown: true}, 3, false},
		{"incomplete ACP aggregate", agent.Metrics{InputKnown: true, Partial: true}, 1, true},
		{"missing usage", agent.Metrics{}, 1, true},
		{"no requests", agent.Metrics{}, 0, false},
		{"partial receipts", agent.Metrics{Requests: 1, InputKnown: true, OutputKnown: true}, 2, true},
		{"explicit zero disagrees", agent.Metrics{RequestsKnown: true, InputKnown: true, OutputKnown: true}, 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.metrics
			duration := int64(10 * tc.calls)
			recordRelayUsage(&got, tc.calls, duration)
			if got.Requests != tc.calls || !got.RequestsKnown || got.ModelMSKnown != (tc.calls > 0) ||
				got.ModelMS != duration || got.Partial != tc.partial ||
				got.InputKnown != tc.metrics.InputKnown || got.OutputKnown != tc.metrics.OutputKnown {
				t.Fatalf("incorrect relay coverage: %+v", got)
			}
		})
	}
}

func TestCodexUsageDeduplicatesNotifications(t *testing.T) {
	u := object{"inputTokens": 100.0, "outputTokens": 7.0, "cachedInputTokens": 40.0}
	for _, counts := range [][2]int{{0, 2}, {1, 2}, {2, 0}, {1, 1}} {
		var meter codexMeter
		var got agent.Result
		got.Model = "selected"
		for i := range counts[0] {
			for range 2 {
				meter.observe("thread/tokenUsage/updated", object{"tokenUsage": object{"last": u, "total": object{"totalTokens": float64(107 * (i + 1))}}})
			}
		}
		for i := range counts[1] {
			for range 2 {
				meter.observe("rawResponse/completed", object{"responseId": []string{"a", "b"}[i], "usage": u})
			}
		}
		meter.observe("rawResponse/completed", object{"usage": u})
		meter.finish(&got)
		want := max(counts[0], counts[1])
		if got.Metrics.Requests != want || got.InputTokens != 100*want || got.Metrics.CacheRead == nil || *got.Metrics.CacheRead != 40*want || got.Model != "selected" {
			t.Errorf("duplicate or missing receipt %v: %+v", counts, got)
		}
	}
}

func TestPiInterruptedUsageIsCumulative(t *testing.T) {
	for _, interrupted := range []bool{true, false} {
		var meter piMeter
		var got agent.Result
		meter.update(object{"input": 10.0, "output": 1.0, "cacheRead": 3.0})
		meter.update(object{"input": 10.0, "output": 2.0, "cacheRead": 3.0})
		if !interrupted {
			meter.finish(&got, object{"usage": object{"input": 10.0, "output": 3.0, "cacheRead": 3.0, "totalTokens": 16.0}})
		}
		meter.interrupted(&got)
		want := 3
		if interrupted {
			want = 2
		}
		if got.InputTokens != 13 || got.OutputTokens != want || got.Metrics.Requests != 1 || got.Metrics.Partial != interrupted {
			t.Errorf("unexpected cumulative counts: %+v", got)
		}
	}
	var meter piMeter
	var got agent.Result
	meter.update(object{"input": 0.0, "output": 0.0, "cacheRead": 0.0})
	meter.interrupted(&got)
	if got.Metrics.Requests != 0 || got.Metrics.CacheRead != nil {
		t.Fatal("streaming placeholders became billed usage")
	}
}

func TestGrokACPDoesNotLoseMatchingStandardUsage(t *testing.T) {
	for _, meta := range []object{
		{"modelCalls": 2.0, "apiDurationMs": 80.0},
		{"modelCalls": 2.0, "apiDurationMs": 80.0, "inputTokens": 100.0, "outputTokens": 7.0},
	} {
		var got agent.Result
		recordACPUsage(&got, "grok", object{
			"usage": object{"inputTokens": 60.0, "cachedReadTokens": 40.0, "outputTokens": 7.0, "cachedWriteTokens": 0.0},
			"_meta": object{"usage": meta},
		})
		m := got.Metrics
		if m.Partial || m.Requests != 2 || m.ModelMS != 80 || got.InputTokens != 100 || got.OutputTokens != 7 ||
			m.CacheRead == nil || *m.CacheRead != 40 || m.PairedInput != 100 {
			t.Errorf("complete standard receipt ignored: %+v", got)
		}
	}
}

func TestGrokACPSparseStandardUsage(t *testing.T) {
	for _, tc := range []struct {
		name     string
		standard object
		wantRead int
	}{
		{"missing output", object{"inputTokens": 60.0, "cachedReadTokens": 40.0}, 40},
		{"explicit zero read", object{"inputTokens": 100.0, "cachedReadTokens": 0.0}, 0},
		{"conflicting input", object{"inputTokens": 61.0, "cachedReadTokens": 40.0}, -1},
		{"conflicting output", object{"inputTokens": 60.0, "cachedReadTokens": 40.0, "outputTokens": 8.0}, -1},
		{"read without input", object{"cachedReadTokens": 40.0}, -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got agent.Result
			recordACPUsage(&got, "grok", object{
				"_meta": object{"usage": object{"inputTokens": 100.0, "outputTokens": 7.0, "modelCalls": 2.0}},
				"usage": tc.standard,
			})
			m := got.Metrics
			if !m.InputKnown || !m.OutputKnown || got.InputTokens != 100 || got.OutputTokens != 7 || !m.RequestsKnown || m.Requests != 2 {
				t.Fatalf("lost the prompt totals: %+v", got)
			}
			if tc.wantRead < 0 {
				if m.CacheRead != nil || m.PairedInput != 0 {
					t.Fatalf("combined incompatible receipts: %+v", got)
				}
			} else if !m.Partial || m.RequestsPartial || m.PairedInput != 100 ||
				m.CacheRead == nil || *m.CacheRead != tc.wantRead || m.Uncached == nil || *m.Uncached != 100-tc.wantRead {
				t.Fatalf("lost the sparse receipt's own cache sample: %+v", got)
			}
		})
	}
}

func TestGrokACPMatchesBeforeFillingMissingFields(t *testing.T) {
	t.Run("filling output preserves the fuller breakdown", func(t *testing.T) {
		var got agent.Result
		recordACPUsage(&got, "grok", object{"_meta": object{"usage": object{
			"inputTokens": 300.0, "cachedReadTokens": 10.0,
			"modelUsage": object{
				"a": object{"inputTokens": 100.0, "outputTokens": 2.0, "cachedReadTokens": 10.0},
				"b": object{"inputTokens": 200.0, "outputTokens": 3.0},
			},
		}}})
		if m := got.Metrics; !m.OutputKnown || got.OutputTokens != 5 || got.InputTokens != 300 ||
			m.PairedInput != 300 || m.Uncached != nil || m.CacheRead == nil || *m.CacheRead != 10 || !m.Partial {
			t.Fatalf("lost the full prompt breakdown when filling output: %+v", got)
		}
	})
	t.Run("unpaired zero read does not match inputs", func(t *testing.T) {
		var got agent.Result
		recordACPUsage(&got, "grok", object{
			"_meta": object{"usage": object{"outputTokens": 7.0, "cachedReadTokens": 0.0}},
			"usage": object{"inputTokens": 100.0, "cachedReadTokens": 0.0},
		})
		if m := got.Metrics; !m.OutputKnown || got.OutputTokens != 7 || m.InputKnown || m.PairedInput != 0 ||
			m.CacheRead == nil || *m.CacheRead != 0 || !m.Partial {
			t.Fatalf("invented a denominator from unrelated inputs: %+v", got)
		}
	})
	t.Run("conflicting write count", func(t *testing.T) {
		var got agent.Result
		recordACPUsage(&got, "grok", object{
			"_meta": object{"usage": object{"inputTokens": 100.0, "outputTokens": 7.0, "cachedWriteTokens": 5.0}},
			"usage": object{"inputTokens": 56.0, "cachedReadTokens": 40.0, "cachedWriteTokens": 4.0},
		})
		if m := got.Metrics; got.InputTokens != 100 || got.OutputTokens != 7 || m.PairedInput != 0 ||
			m.CacheRead != nil || m.CacheWrite == nil || *m.CacheWrite != 5 {
			t.Fatalf("reconciled incompatible cache buckets: %+v", got)
		}
	})
	t.Run("matching total reads include unpaired samples", func(t *testing.T) {
		var got agent.Result
		recordACPUsage(&got, "grok", object{"_meta": object{"usage": object{
			"inputTokens": 300.0, "outputTokens": 5.0, "cachedReadTokens": 10.0,
			"modelUsage": object{
				"a": object{"inputTokens": 300.0, "outputTokens": 2.0, "cachedReadTokens": 0.0, "cachedWriteTokens": 5.0},
				"b": object{"outputTokens": 3.0, "cachedReadTokens": 10.0},
			},
		}}})
		if m := got.Metrics; got.InputTokens != 300 || m.PairedInput != 300 || m.UnpairedRead != 0 ||
			m.CacheRead == nil || *m.CacheRead != 10 || m.Uncached != nil {
			t.Fatalf("an unpaired read changed the confirmed numerator: %+v", got)
		}
	})
}

func TestGrokACPDoesNotGuessPartialModelCallsOrDuration(t *testing.T) {
	var got agent.Result
	recordACPUsage(&got, "grok", object{"_meta": object{"usage": object{
		"modelUsage": object{
			"a": object{"inputTokens": 95.0, "outputTokens": 5.0, "modelCalls": 3.0, "apiDurationMs": 30.0},
			"b": object{"inputTokens": 125.0, "outputTokens": 7.0},
		},
	}}})
	if m := got.Metrics; !m.Partial || m.Requests != 3 || !m.RequestsPartial ||
		m.ModelMS != 0 || m.ModelMSKnown || got.InputTokens != 220 || got.OutputTokens != 12 {
		t.Fatalf("model count or partial duration mistaken for complete measurement: %+v", got)
	}
}

func TestGrokRequestCoverageDistinguishesSubtotalsAndIncompleteTokens(t *testing.T) {
	for _, tc := range []struct {
		name            string
		calls           float64
		total           any
		want            int
		known, subtotal bool
	}{
		{"one model reported", 3, nil, 3, true, true},
		{"partial zero is not a total", 0, nil, 0, false, false},
		{"explicit total with partial tokens", 3, 5.0, 5, true, false},
		{"explicit zero", 0, 0.0, 0, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got agent.Result
			recordACPUsage(&got, "grok", object{"_meta": object{"usage": object{
				"modelCalls": tc.total, "modelUsage": object{
					"a": object{"inputTokens": 95.0, "outputTokens": 5.0, "modelCalls": tc.calls},
					"b": object{"inputTokens": 125.0},
				},
			}}})
			data, err := json.Marshal(got.Metrics)
			var wire object
			if err != nil || json.Unmarshal(data, &wire) != nil || !got.Metrics.Partial ||
				got.Metrics.RequestsKnown != tc.known || got.Metrics.Requests != tc.want ||
				(wire["requestsPartial"] == true) != tc.subtotal {
				t.Fatalf("incorrect request coverage: %s, %v", data, err)
			}
		})
	}
}

func TestCodexUsagePrefersCompleteMatchingReceipt(t *testing.T) {
	var meter codexMeter
	var got agent.Result
	meter.observe("thread/tokenUsage/updated", object{"tokenUsage": object{"last": object{"inputTokens": 100.0}}})
	meter.observe("rawResponse/completed", object{"responseId": "a", "usage": object{"inputTokens": 100.0, "outputTokens": 7.0, "cachedInputTokens": 20.0}})
	meter.finish(&got)
	if got.Metrics.Requests != 1 || got.InputTokens != 100 || got.OutputTokens != 7 || got.Metrics.CacheRead == nil || *got.Metrics.CacheRead != 20 {
		t.Fatalf("incomplete stream obscured complete receipt: %+v", got)
	}
}

func TestCodexUsagePreservesMatchingCoverage(t *testing.T) {
	var meter codexMeter
	var got agent.Result
	for _, u := range []object{
		{"inputTokens": 100.0, "outputTokens": 2.0, "cachedInputTokens": 10.0},
		{"inputTokens": 200.0, "outputTokens": 3.0, "cachedInputTokens": 0.0},
	} {
		meter.observe("thread/tokenUsage/updated", object{"tokenUsage": object{"last": u}})
	}
	meter.observe("rawResponse/completed", object{"responseId": "a", "usage": object{"inputTokens": 100.0, "outputTokens": 2.0, "cachedInputTokens": 10.0, "cacheWriteInputTokens": 5.0}})
	meter.observe("rawResponse/completed", object{"responseId": "b", "usage": object{"inputTokens": 200.0, "outputTokens": 3.0}})
	meter.finish(&got)
	if m := got.Metrics; m.Requests != 2 || got.InputTokens != 300 || got.OutputTokens != 5 ||
		m.PairedInput != 100 || m.UnpairedRead != 0 || !m.CacheReadUnverified || m.CacheRead == nil || *m.CacheRead != 10 ||
		m.CacheWrite == nil || *m.CacheWrite != 5 || !m.Partial {
		t.Fatalf("a default zero was used to widen the thread's read coverage: %+v", got)
	}
}

func TestPiAbortPlaceholdersDoNotOverrideActualUsage(t *testing.T) {
	for _, received := range []bool{false, true} {
		var meter piMeter
		var got agent.Result
		if received {
			meter.update(object{"input": 15.0, "output": 2.0})
		}
		meter.finish(&got, object{"stopReason": "aborted", "usage": object{"input": 0.0, "output": 0.0, "cacheRead": 0.0, "cacheWrite": 0.0}})
		if !got.Metrics.Partial || received && (got.Metrics.Requests != 1 || got.InputTokens != 15 || got.OutputTokens != 2) ||
			!received && (got.Metrics.Requests != 0 || got.Metrics.CacheRead != nil) {
			t.Fatalf("abort placeholder miscounted: %+v", got)
		}
	}
}

func TestGrokPromptTotalsAreNotModelCalls(t *testing.T) {
	for _, summary := range []object{
		nil,
		{"inputTokens": 100.0, "outputTokens": 5.0},
		{"modelUsage": object{"a": object{"inputTokens": 40.0, "outputTokens": 2.0}, "b": object{"inputTokens": 60.0, "outputTokens": 3.0}}},
		{"apiDurationMs": 200.0},
	} {
		var got agent.Result
		recordACPUsage(&got, "grok", object{"_meta": object{"usage": summary}, "usage": object{"inputTokens": 100.0, "outputTokens": 5.0}})
		if got.Metrics.Requests != 0 || got.Metrics.RequestsKnown || got.InputTokens != 100 || got.OutputTokens != 5 {
			t.Errorf("aggregate receipt fabricated a count or lost known tokens: %+v", got)
		}
	}
}

// This exact reply shape is also priced in tests/usage-estimates.mjs.
func TestCodexMissingWriteLeavesRemainderUnsplit(t *testing.T) {
	data, err := os.ReadFile("testdata/codex-read-only.json")
	if err != nil {
		t.Fatal(err)
	}
	var sample struct {
		Receipt  object
		Expected agent.Result
	}
	if err := json.Unmarshal(data, &sample); err != nil {
		t.Fatal(err)
	}
	var meter codexMeter
	meter.observe("rawResponse/completed", object{"responseId": "one", "usage": sample.Receipt})
	var got agent.Result
	meter.finish(&got)
	if !reflect.DeepEqual(got, sample.Expected) {
		actual, _ := json.Marshal(got)
		t.Fatalf("missing write was not preserved: %s", actual)
	}
}

func TestGrokMatchingSubtotalsDoNotConfirmInput(t *testing.T) {
	var got agent.Result
	recordACPUsage(&got, "grok", object{
		"_meta": object{"usage": object{"modelUsage": object{
			"a": object{"inputTokens": 100.0, "outputTokens": 4.0, "modelCalls": 1.0},
			"b": object{"outputTokens": 6.0, "modelCalls": 1.0},
		}}},
		"usage": object{"inputTokens": 70.0, "outputTokens": 10.0, "cachedReadTokens": 30.0},
	})
	if m := got.Metrics; !m.Partial || m.PairedRead != 0 || m.PairedInput != 0 || m.CacheRead == nil || *m.CacheRead != 30 {
		t.Fatalf("two partial receipts do not confirm a denominator: %+v", m)
	}
}
