package agents

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fewpeers/internal/agent"
)

func TestVerifiedOptionsAndCounts(t *testing.T) {
	for _, tc := range []struct {
		target agent.Target
		actual string
	}{
		{agent.Target{Route: "codex", Model: "test-model", Effort: "high", ServiceTier: "priority"}, "test-model"},
		{agent.Target{Route: "antigravity", Model: "test-model", Effort: "high"}, "test-model"},
		{agent.Target{Route: "grok", Model: "test-model", Effort: "high"}, "test-model"},
		{agent.Target{Route: "cursor", Model: "test-model-high", ServiceTier: "fast"}, "test-model-high-fast"},
		{agent.Target{Route: "pi", Model: "a/test-model", Effort: "high"}, "a/test-model"},
	} {
		t.Run(tc.target.Route, func(t *testing.T) {
			t.Parallel()
			manager, req := fixture(t, tc.target.Route, "requested")
			req.Target = tc.target
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			var output strings.Builder
			got, err := manager.Run(ctx, req, func(update agent.Progress) { output.WriteString(update.Delta) })
			if err != nil || got.Model != tc.actual || output.String() != "流式回答" {
				t.Fatalf("unconfirmed reply: %+v %v", got, err)
			}
			usage := got.Metrics
			// The two standard ACP clients report a prompt total. Only Grok
			// supplies an explicit modelCalls counter alongside that total.
			switch tc.target.Route {
			case "antigravity", "cursor":
				if usage.Requests != 0 || usage.RequestsKnown {
					t.Fatalf("inferred model count from prompt total: %+v", usage)
				}
			default:
				if usage.Requests != 1 || tc.target.Route == "grok" && !usage.RequestsKnown {
					t.Fatalf("lost confirmed request: %+v", usage)
				}
			}
			if usage.FirstTokenMS < 1 || usage.DurationMS < usage.FirstTokenMS ||
				got.InputTokens != 100 || got.OutputTokens != 8 || !usage.InputKnown || !usage.OutputKnown ||
				usage.CacheRead == nil || *usage.CacheRead != 30 || usage.CacheWrite == nil || *usage.CacheWrite != 10 ||
				usage.Uncached == nil || *usage.Uncached != 60 || usage.PairedInput != 100 {
				t.Fatalf("inaccurate usage: %+v", got)
			}
			if usage.CostUSD != nil {
				t.Fatal("unconfirmed cost")
			}
		})
	}
}

func TestOptionsFailClosed(t *testing.T) {
	for _, tc := range []struct {
		mode   string
		target agent.Target
	}{
		{"missing-ack", agent.Target{Route: "codex", Model: "test-model", Effort: "high"}},
		{"missing-ack", agent.Target{Route: "codex", Model: "test-model", ServiceTier: "priority"}},
		{"requested", agent.Target{Route: "codex", Model: "test-model", Effort: "impossible"}},
		{"requested", agent.Target{Route: "codex", Model: "test-model", ServiceTier: "fast"}},
		{"missing-ack", agent.Target{Route: "antigravity", Model: "test-model", Effort: "high"}},
		{"missing-ack", agent.Target{Route: "grok", Model: "test-model", Effort: "high"}},
		{"missing-ack", agent.Target{Route: "cursor", Model: "test-model-high", ServiceTier: "fast"}},
		{"requested", agent.Target{Route: "pi", Model: "test-model"}},
		{"requested", agent.Target{Route: "pi", Model: "b/test-model"}},
		{"requested", agent.Target{Route: "pi", Model: "a/test-model", Effort: "low"}},
		{"requested", agent.Target{Route: "pi", Model: "a/test-model", ServiceTier: "fast"}},
		{"requested", agent.Target{Route: "pi", Model: "a/test-model", Executor: "codex"}},
	} {
		t.Run(tc.target.Route+"-"+tc.mode, func(t *testing.T) {
			t.Parallel()
			manager, req := fixture(t, tc.target.Route, tc.mode)
			req.Target = tc.target
			ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
			defer cancel()
			if _, err := manager.Run(ctx, req, func(agent.Progress) {}); err == nil || ctx.Err() != nil {
				t.Fatalf("wrong failure for %+v: %v", tc.target, err)
			}
			assertNoPrompt(t, req)
		})
	}
}

func TestChangedModelAndIncompleteUsage(t *testing.T) {
	manager, req := fixture(t, "codex", "rerouted")
	req.Target.Model = "test-model"
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	res, err := manager.Run(ctx, req, func(agent.Progress) {})
	if err == nil || res.Model != "other-model" || !res.Metrics.InputKnown || res.InputTokens != 10 ||
		!res.Metrics.OutputKnown || res.OutputTokens != 0 || res.Metrics.CacheRead != nil || res.Metrics.CostUSD != nil {
		t.Fatalf("unexpected model change or lost usage: %+v %v", res, err)
	}
	if err := os.WriteFile(filepath.Join(req.Folder, "case"), []byte(""), 0600); err != nil {
		t.Fatal(err)
	}
	res, err = manager.Run(ctx, req, func(agent.Progress) {})
	if err != nil || res.Metrics.InputKnown || res.Metrics.OutputKnown || res.Metrics.CacheRead != nil || res.Metrics.Uncached != nil {
		t.Fatalf("fabricated usage: %+v %v", res, err)
	}
}

// Check the effective settings after every change. A successful model change
// must not silently turn a review into a writable session.
func TestUnverifiedSessionNeverGetsPrompt(t *testing.T) {
	for _, test := range []struct{ route, mode, model, effort string }{
		{"codex", "absent-model", "", ""}, {"antigravity", "absent-model", "", ""},
		{"antigravity", "switch-mode", "test-model", ""},
		{"antigravity", "switch-effort-mode", "test-model", "high"},
		{"antigravity", "switch-after-start", "", ""}, {"codex", "switch-after-start", "", ""},
		{"grok", "late-billing", "", ""}, {"cursor", "late-billing", "", ""},
	} {
		t.Run(test.route+"-"+test.mode, func(t *testing.T) {
			t.Parallel()
			manager, req := fixture(t, test.route, test.mode)
			req.Review = test.route != "codex"
			req.Target.Model, req.Target.Effort = test.model, test.effort
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			_, err := manager.Run(ctx, req, func(agent.Progress) {})
			if err == nil || ctx.Err() != nil {
				t.Fatalf("session transition accepted: %v", err)
			}
			assertNoPrompt(t, req)
		})
	}
}

func TestACPRespectsConfirmedLiteralEffortModel(t *testing.T) {
	manager, req := fixture(t, "antigravity", "literal-effort")
	req.Target.Model, req.Target.Effort = "test-model", "high"
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	result, err := manager.Run(ctx, req, func(agent.Progress) {})
	if err != nil || result.Model != "test-model-high" {
		t.Fatalf("literal option lost: %q, %v", result.Model, err)
	}
}

func TestACPStopsOnLateChange(t *testing.T) {
	for _, mode := range []string{"late-model", "late-mode"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			manager, req := fixture(t, "antigravity", mode)
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			var output strings.Builder
			req.Target.Model = "test-model"
			result, err := manager.Run(ctx, req, func(update agent.Progress) { output.WriteString(update.Delta) })
			if err == nil || output.Len() != 0 || result.NativeVersion != "" || mode == "late-model" && result.Model != "other-model" {
				t.Fatalf("late change ignored: result=%+v, err=%v", result, err)
			}
		})
	}
}
