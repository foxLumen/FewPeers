package agents

import (
	"bufio"
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"fewpeers/internal/agent"
)

// Feed the Pi RPC parser directly. Even the successful case ends the
// synthetic pipe before any attempt to look up a saved session.
func runPiUsageFrames(t *testing.T, frames ...object) (agent.Result, error) {
	t.Helper()
	var incoming bytes.Buffer
	enc := json.NewEncoder(&incoming)
	state := object{"sessionId": "test", "model": object{"provider": "a", "id": "draft"}}
	_ = enc.Encode(object{"type": "response", "id": "get_state", "success": true, "data": state})
	for _, frame := range frames {
		if err := enc.Encode(frame); err != nil {
			t.Fatal(err)
		}
	}
	out := &acpWire{}
	peer := peerProcess{ctx: t.Context(), in: out, out: bufio.NewScanner(&incoming)}
	req := agent.Request{Target: agent.Target{Route: "pi", Model: "a/draft"}, Messages: []agent.Message{{Role: "user", Content: "问题"}}}
	got, err := new(Manager).runPi(&peer, req, "", func(agent.Progress) {})
	if !strings.Contains(out.String(), `"type":"prompt"`) || got.NativeModel != req.Target.Model {
		t.Fatalf("did not reach prompt: %+v, %v", got, err)
	}
	return got, err
}

func TestPiRPCUsageSurvivesEveryInterruptedExit(t *testing.T) {
	usage := object{"input": 10, "output": 3, "cacheRead": 4, "cacheWrite": 2,
		"cost": object{"total": 0.02, "totalFromProvider": true}}
	zero := object{"input": 0, "output": 0, "cacheRead": 0, "cacheWrite": 0, "totalTokens": 0,
		"cost": object{"input": 0, "output": 0, "cacheRead": 0, "cacheWrite": 0, "total": 0}}
	update := object{"type": "message_update", "usage": usage}
	partial := object{"role": "assistant", "usage": usage}
	failure := object{"role": "assistant", "stopReason": "error", "usage": zero}
	end := object{"type": "message_end", "message": failure}
	for _, tc := range []struct {
		name   string
		frames []object
	}{
		{"failed response", []object{update, {"type": "response", "success": false}}},
		{"handled", []object{update, {"type": "response", "success": true, "data": object{"disposition": "handled"}}}},
		{"extension", []object{update, {"type": "extension_ui_request"}}},
		{"missing end", []object{update, {"type": "agent_settled"}}},
		{"pipe closed", []object{update}},
		{"error placeholder", []object{update, end}},
		{"error with only a total", []object{update, {"type": "message_end", "message": object{
			"role": "assistant", "stopReason": "error", "usage": object{"totalTokens": 19},
		}}}},
		{"error with only input and output", []object{update, {"type": "message_end", "message": object{
			"role": "assistant", "stopReason": "error", "usage": object{"input": 10, "output": 3},
		}}}},
		{"sparse updates", []object{update, {"type": "message_update", "usage": object{"output": 3}}, end}},
		{"top projection corrects a stale total", []object{update, {
			"type": "message_update", "usage": object{"totalTokens": 19},
			"message": object{"role": "assistant", "usage": object{"input": 10, "output": 3, "totalTokens": 13}},
		}, end}},
		{"complementary projections", []object{{
			"type": "message_update", "usage": object{"output": 3, "totalTokens": 19},
			"message":               object{"role": "assistant", "usage": object{"input": 10, "cacheRead": 4}},
			"assistantMessageEvent": object{"partial": object{"usage": object{"cacheWrite": 2, "cost": usage["cost"]}}},
		}, end}},
		{"failure restarts message", []object{update, {"type": "message_start", "message": failure}, end}},
		{"message usage", []object{{"type": "message_update", "message": partial}}},
		{"event usage", []object{{"type": "message_update", "assistantMessageEvent": object{"partial": partial}}}},
		{"multiple projections", []object{
			{"type": "message_update", "usage": object{"input": 10, "output": 1}},
			{"type": "message_update", "message": partial, "assistantMessageEvent": object{"partial": partial}},
			{"type": "message_update", "usage": zero}, end,
		}},
		{"invalid cost flag", []object{update, {"type": "message_update", "usage": object{"cost": object{"totalFromProvider": true}}}}},
		{"confirmed start only", []object{{"type": "message_start", "message": partial}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := runPiUsageFrames(t, tc.frames...)
			m := got.Metrics
			if err == nil || m.Requests != 1 || !m.Partial || !m.InputKnown || !m.OutputKnown ||
				got.InputTokens != 16 || got.OutputTokens != 3 || m.PairedInput != 16 ||
				m.CacheRead == nil || *m.CacheRead != 4 || m.CacheWrite == nil || *m.CacheWrite != 2 ||
				m.Uncached == nil || *m.Uncached != 10 || m.CostUSD == nil || *m.CostUSD != 0.02 {
				t.Fatalf("expected the last measured snapshot once: %+v, %v", got, err)
			}
		})
	}
}

func TestPiRPCSparseFinalUsageMergesOneMessage(t *testing.T) {
	start := object{"type": "message_update", "usage": object{
		"input": 10, "output": 3, "cacheRead": 4, "cacheWrite": 2, "totalTokens": 19,
		"cost": object{"total": 0.02, "totalFromProvider": true},
	}}
	for _, tc := range []struct {
		name   string
		tail   object
		output int
		cost   float64
	}{
		{"new cumulative output", object{"output": 5, "totalTokens": 21}, 5, 0.02},
		{"cost only", object{"cost": object{"total": 0.03, "totalFromProvider": true}}, 3, 0.03},
		{"confirmed free", object{"cost": object{"total": 0, "totalFromProvider": true}}, 3, 0},
		{"estimate and invalid fields", object{"input": -1, "output": 4, "cacheRead": "4", "cost": object{"total": 1}}, 4, 0.02},
		{"total only", object{"totalTokens": 19}, 3, 0.02},
		{"stale total alone cannot erase detailed evidence", object{"totalTokens": 13}, 3, 0.02},
	} {
		t.Run(tc.name, func(t *testing.T) {
			final := object{"role": "assistant", "stopReason": "stop", "usage": tc.tail}
			got, err := runPiUsageFrames(t, start, object{"type": "message_end", "message": final}, object{"type": "agent_settled"})
			m := got.Metrics
			if err != nil || !m.Partial || m.Requests != 1 || !m.InputKnown || !m.OutputKnown ||
				got.InputTokens != 16 || got.OutputTokens != tc.output || m.PairedInput != 16 ||
				m.CacheRead == nil || *m.CacheRead != 4 || m.CacheWrite == nil || *m.CacheWrite != 2 ||
				m.Uncached == nil || *m.Uncached != 10 || m.CostUSD == nil || *m.CostUSD != tc.cost {
				t.Fatalf("lost a measured field or counted the projection twice: %+v, %v", got, err)
			}
		})
	}
}

func TestPiRPCSameFrameConflictsDoNotCreateCachePairs(t *testing.T) {
	for _, tc := range []struct {
		name        string
		top, nested object
	}{
		{"known total", object{"input": 10, "output": 3, "totalTokens": 13}, object{"cacheRead": 4}},
		{"lower total", object{"input": 10, "output": 3}, object{"cacheRead": 4, "totalTokens": 13}},
		{"stale copy", object{"input": 10, "output": 3}, object{"input": 6, "output": 3, "cacheRead": 4}},
		{"nested contradicts its own total", object{"input": 10, "output": 3, "totalTokens": 17}, object{"input": 10, "output": 3, "cacheRead": 4, "totalTokens": 13}},
		{"different cumulative snapshot", object{"input": 10, "output": 3, "totalTokens": 17}, object{"cacheRead": 4, "totalTokens": 19}},
		{"single inconsistent source", object{"input": 10, "output": 3, "cacheRead": 4, "totalTokens": 13}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := runPiUsageFrames(t, object{"type": "message_update", "usage": tc.top,
				"message":               object{"role": "assistant", "usage": tc.nested},
				"assistantMessageEvent": object{"partial": object{"usage": object{"cost": object{"total": 0.02, "totalFromProvider": true}}}},
			})
			m := got.Metrics
			if err == nil || !m.Partial || m.Requests != 1 || got.InputTokens != 10 || got.OutputTokens != 3 ||
				m.CacheRead != nil || m.CacheWrite != nil || m.PairedInput != 0 || m.Uncached == nil || *m.Uncached != 10 ||
				m.CostUSD == nil || *m.CostUSD != 0.02 {
				t.Fatalf("paired incompatible fields or lost known usage: %+v, %v", got, err)
			}
		})
	}
}

func TestPiRPCConflictingTailDoesNotInventCacheOrLeakIntoNextMessage(t *testing.T) {
	update := object{"type": "message_update", "usage": object{"input": 10, "output": 3, "cacheRead": 4, "cacheWrite": 2}}
	end := func(usage object) object {
		return object{"type": "message_end", "message": object{"role": "assistant", "stopReason": "stop", "usage": usage}}
	}
	got, err := runPiUsageFrames(t, update, end(object{"input": 10, "output": 3, "totalTokens": 13}),
		object{"type": "message_start", "message": object{"role": "assistant"}},
		end(object{"input": 2, "output": 1}), object{"type": "agent_settled"})
	m := got.Metrics
	if err != nil || !m.Partial || m.Requests != 2 || got.InputTokens != 12 || got.OutputTokens != 4 ||
		m.CacheRead != nil || m.CacheWrite != nil || m.PairedInput != 0 || m.Uncached == nil || *m.Uncached != 12 {
		t.Fatalf("incompatible counts were merged: %+v, %v", got, err)
	}
}

func TestPiRPCFinalUsageDistinguishesZeroAndFailure(t *testing.T) {
	zero := object{"input": 0, "output": 0, "cacheRead": 0, "cacheWrite": 0, "totalTokens": 0,
		"cost": object{"total": 0}}
	for _, reason := range []string{"error", "aborted", "stop"} {
		t.Run(reason, func(t *testing.T) {
			message := object{"role": "assistant", "stopReason": reason, "usage": zero}
			got, err := runPiUsageFrames(t, object{"type": "message_start", "message": message},
				object{"type": "message_end", "message": message}, object{"type": "agent_settled"})
			m := got.Metrics
			if reason == "stop" {
				if err != nil || m.Requests != 1 || m.Partial || !m.InputKnown || !m.OutputKnown ||
					got.InputTokens != 0 || got.OutputTokens != 0 || m.CacheRead == nil || *m.CacheRead != 0 ||
					m.CacheWrite == nil || *m.CacheWrite != 0 || m.Uncached == nil || *m.Uncached != 0 || m.CostUSD != nil {
					t.Fatalf("lost confirmed zero: %+v, %v", got, err)
				}
			} else if err == nil || m.Requests != 0 || m.RequestsKnown || !m.Partial || m.InputKnown || m.OutputKnown ||
				m.CacheRead != nil || m.CacheWrite != nil || m.Uncached != nil || m.CostUSD != nil {
				t.Fatalf("failure placeholder became a measurement: %+v, %v", got, err)
			}
		})
	}
}

func TestPiRPCMeasuredFinalUsageReplacesTheStreamOnce(t *testing.T) {
	for _, reason := range []string{"stop", "error", "aborted", "length"} {
		t.Run(reason, func(t *testing.T) {
			update := object{"type": "message_update", "usage": object{"input": 4, "output": 1}}
			final := object{"role": "assistant", "stopReason": reason, "usage": object{
				"input": 4, "output": 7, "cacheRead": 2, "cacheWrite": 0,
				"cost": object{"total": 0, "totalFromProvider": true},
			}}
			got, err := runPiUsageFrames(t, update, object{"type": "message_end", "message": final},
				object{"type": "agent_settled"})
			m := got.Metrics
			// Pi emitted a default zero write without a matching total. The
			// measured parts replace the stream but cannot establish a rate.
			if (err == nil) != (reason == "stop") || m.Requests != 1 || !m.Partial || !m.InputKnown || !m.OutputKnown ||
				got.InputTokens != 6 || got.OutputTokens != 7 || m.PairedInput != 0 || m.PairedRead != 0 || !m.CacheWriteUnverified ||
				m.CacheRead == nil || *m.CacheRead != 2 || m.CacheWrite == nil || *m.CacheWrite != 0 ||
				m.CostUSD == nil || *m.CostUSD != 0 {
				t.Fatalf("expected only the measured final receipt: %+v, %v", got, err)
			}
		})
	}
}

func TestPiResponseModelDoesNotReplaceSessionSelector(t *testing.T) {
	end := func(model string) object {
		message := object{"role": "assistant", "provider": "a", "model": "draft", "stopReason": "stop", "usage": object{"input": 2, "output": 3, "totalTokens": 5}}
		if model != "" {
			message["responseModel"] = model
		}
		return object{"type": "message_end", "message": message}
	}
	for _, tc := range []struct {
		models []string
		want   string
		mixed  bool
	}{
		{[]string{"sol"}, "a/sol", false},
		{[]string{"sol", "a/sol"}, "a/sol", false},
		{[]string{"sol", "astra"}, "a/astra", true},
		{[]string{"", "sol"}, "a/sol", true},
		{[]string{"sol", ""}, "a/draft", true},
	} {
		var frames []object
		for _, model := range tc.models {
			frames = append(frames, end(model))
		}
		frames = append(frames, object{"type": "agent_settled"})
		got, err := runPiUsageFrames(t, frames...)
		if err != nil || got.Model != tc.want || got.NativeModel != "a/draft" || got.Metrics.MixedModel != tc.mixed || got.Metrics.Requests != len(tc.models) {
			t.Fatalf("models %q: %+v, %v", tc.models, got, err)
		}
	}
	stream := object{"type": "message_update", "message": object{"responseModel": "sol", "usage": object{"input": 2, "output": 1}}}
	got, err := runPiUsageFrames(t, stream)
	if err == nil || got.Model != "a/sol" || got.NativeModel != "a/draft" || !got.Metrics.Partial || got.OutputTokens != 1 {
		t.Fatalf("missing model after interrupted stream: %+v, %v", got, err)
	}
}

func TestPiRPCStreamCostDoesNotMakeCompleteTokensPartial(t *testing.T) {
	early := object{"type": "message_update", "usage": object{"input": 10, "cost": object{"total": 0.02, "totalFromProvider": true}}}
	final := object{"type": "message_end", "message": object{"role": "assistant", "stopReason": "stop", "usage": object{
		"input": 10, "output": 4, "cacheRead": 2, "cacheWrite": 1, "totalTokens": 17,
	}}}
	got, err := runPiUsageFrames(t, early, final, object{"type": "agent_settled"})
	m := got.Metrics
	if err != nil || m.Partial || !m.CostPartial || m.CostUSD == nil || *m.CostUSD != 0.02 || got.InputTokens != 13 || got.OutputTokens != 4 {
		t.Fatalf("mixed cost and token coverage: %+v, %v", got, err)
	}
}

func TestPiRPCMissingReceiptCannotCompleteOtherCharges(t *testing.T) {
	end := func(usage object) object {
		return object{"type": "message_end", "message": object{
			"role": "assistant", "stopReason": "stop", "provider": "a", "model": "draft",
			"content": []object{{"type": "text", "text": "ok"}}, "usage": usage,
		}}
	}
	measured := end(object{"input": 10, "output": 5, "cacheRead": 2, "cacheWrite": 3, "totalTokens": 20,
		"cost": object{"total": 0.01, "totalFromProvider": true}})
	for _, tc := range []struct {
		name  string
		usage object
		count int
	}{
		{"total only", object{"totalTokens": 25}, 2},
		{"tokens without price", object{"input": 8, "output": 2, "totalTokens": 10}, 2},
		{"no usage", nil, 1},
	} {
		for _, reverse := range []bool{false, true} {
			first, second := measured, end(tc.usage)
			if reverse {
				first, second = second, first
			}
			got, err := runPiUsageFrames(t, first, second, object{"type": "agent_settled"})
			m := got.Metrics
			if err != nil || !m.Partial || m.Requests != tc.count || m.RequestsPartial != (tc.count == 1) ||
				m.CostUSD == nil || *m.CostUSD != 0.01 || !m.CostPartial || m.PairedInput != 15 || m.PairedRead != 2 {
				t.Errorf("%s reverse=%t: %+v, %v", tc.name, reverse, got, err)
			}
		}
	}
	got, err := runPiUsageFrames(t, end(nil), object{"type": "agent_settled"})
	if err != nil || got.Metrics.Requests != 0 || got.Metrics.RequestsPartial || got.Metrics.CostPartial || got.Metrics.CostUSD != nil || !got.Metrics.Partial {
		t.Errorf("estimated calls or charges without a single receipt: %+v, %v", got, err)
	}
	// A local abort can synthesize a placeholder. It does not prove an additional model request.
	abort := object{"type": "message_end", "message": object{"role": "assistant", "stopReason": "aborted",
		"usage": object{"input": 0, "output": 0, "totalTokens": 0}}}
	got, err = runPiUsageFrames(t, measured, abort)
	if err == nil || got.Metrics.Requests != 1 || got.Metrics.CostUSD == nil || *got.Metrics.CostUSD != 0.01 {
		t.Fatalf("abort placeholder changed measured amount: %+v, %v", got, err)
	}
}
