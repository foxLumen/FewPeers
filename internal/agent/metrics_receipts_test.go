package agent

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
)

func TestNativeCacheReceiptsFollowProviderStream(t *testing.T) {
	for _, tc := range []struct {
		name, route, preview, final string
		read, write                 *int
		input, output, paired       int
		partial                     bool
	}{
		{
			name: "DeepSeek hit and miss with no write field", route: "deepseek",
			final: `{"prompt_tokens":100,"completion_tokens":12,"prompt_cache_hit_tokens":64,"prompt_cache_miss_tokens":36,"prompt_tokens_details":{"cached_tokens":64}}`,
			read:  fixtureCount(64), input: 100, output: 12, paired: 100,
		},
		{
			name: "GLM nested read on finish frame", route: "glm",
			final: `{"prompt_tokens":81,"completion_tokens":12,"prompt_tokens_details":{"cached_tokens":19}}`,
			read:  fixtureCount(19), input: 81, output: 12, paired: 81,
		},
		{
			name: "Gemini omits cache details", route: "gemini",
			final: `{"prompt_tokens":100,"completion_tokens":12,"prompt_tokens_details":null}`,
			input: 100, output: 12,
		},
		{
			name: "Gemini reports an explicit read zero", route: "gemini",
			final: `{"prompt_tokens":100,"completion_tokens":12,"prompt_tokens_details":{"cached_tokens":0}}`,
			read:  fixtureCount(0), input: 100, output: 12, paired: 100,
		},
		{
			name: "compatible duplicate totals retain a split", route: "gemini",
			preview: `{"prompt_tokens":100,"completion_tokens":7,"prompt_tokens_details":{"cached_tokens":10,"cache_write_tokens":4}}`,
			final:   `{"prompt_tokens":100,"completion_tokens":12}`,
			read:    fixtureCount(10), write: fixtureCount(4), input: 100, output: 12, paired: 100,
		},
		{
			name: "corrected input invalidates old cache split", route: "gemini",
			preview: `{"prompt_tokens":80,"completion_tokens":7,"prompt_tokens_details":{"cached_tokens":0,"cache_write_tokens":4}}`,
			final:   `{"prompt_tokens":100,"completion_tokens":12}`,
			input:   100, output: 12,
		},
		{
			name: "corrected read invalidates a stale miss value", route: "deepseek",
			preview: `{"prompt_tokens":100,"completion_tokens":7,"prompt_cache_hit_tokens":0,"prompt_cache_miss_tokens":100}`,
			final:   `{"prompt_tokens":100,"completion_tokens":12,"prompt_cache_hit_tokens":64}`,
			read:    fixtureCount(64), input: 100, output: 12, paired: 100,
		},
		{
			name: "conflicting aliases cannot prove a cache hit", route: "deepseek",
			final: `{"prompt_tokens":100,"completion_tokens":12,"prompt_cache_hit_tokens":0,"prompt_cache_miss_tokens":100,"prompt_tokens_details":{"cached_tokens":64}}`,
			input: 100, output: 12, partial: true,
		},
		{
			name: "malformed optional counter keeps answer and valid fields", route: "glm",
			final: `{"prompt_tokens":100,"completion_tokens":12,"prompt_tokens_details":{"cached_tokens":64,"cache_write_tokens":"invalid"}}`,
			read:  fixtureCount(64), input: 100, output: 12, paired: 100,
		},
		{
			name: "explicit write zero remains distinct", route: "gemini",
			final: `{"prompt_tokens":100,"completion_tokens":12,"prompt_tokens_details":{"cache_write_tokens":0}}`,
			write: fixtureCount(0), input: 100, output: 12,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			engine := injectServer(t, func(w http.ResponseWriter, req *http.Request) {
				var request struct {
					Stream        bool            `json:"stream"`
					StreamOptions map[string]bool `json:"stream_options"`
				}
				if err := json.NewDecoder(req.Body).Decode(&request); err != nil || !request.Stream {
					t.Error("stream request:", request, err)
				}
				if tc.route != "glm" && !request.StreamOptions["include_usage"] {
					t.Error("provider's usage flag is missing")
				}
				w.Header().Set("Content-Type", "text/event-stream")
				if tc.preview != "" {
					fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":\"复\"}}],\"usage\":%s}\n\n", tc.preview)
				}
				if tc.route == "glm" {
					fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":\"核\"},\"finish_reason\":\"stop\"}],\"usage\":%s}\n\n", tc.final)
				} else {
					fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"核\"},\"finish_reason\":\"stop\"}]}\n\n")
					fmt.Fprintf(w, "data: {\"choices\":[],\"usage\":%s}\n\n", tc.final)
				}
				fmt.Fprint(w, "data: [DONE]\n\n")
			})
			var text string
			result, err := engine.Run(t.Context(), prompt(tc.route), func(p Progress) { text += p.Delta })
			wantText := "核"
			if tc.preview != "" {
				wantText = "复核"
			}
			m := result.Metrics
			if err != nil || text != wantText || m.Requests != 1 ||
				!m.InputKnown || !m.OutputKnown || result.InputTokens != tc.input || result.OutputTokens != tc.output ||
				!sameCount(m.CacheRead, tc.read) || !sameCount(m.CacheWrite, tc.write) ||
				m.PairedInput != tc.paired || m.Partial != tc.partial || m.CostUSD != nil {
				raw, _ := json.Marshal(m)
				t.Fatalf("text=%q in=%d out=%d metrics=%s err=%v", text, result.InputTokens, result.OutputTokens, raw, err)
			}
		})
	}
}

func fixtureCount(value int) *int {
	return &value
}

func sameCount(got, want *int) bool {
	return got == nil && want == nil || got != nil && want != nil && *got == *want
}

func TestMixedModelReceiptsMarkTheSubtotal(t *testing.T) {
	var total Result
	first := Result{Model: "earlier", InputTokens: 20, OutputTokens: 2, Metrics: Metrics{InputKnown: true, OutputKnown: true}}
	second := Result{Model: "later", InputTokens: 30, OutputTokens: 3, Metrics: Metrics{InputKnown: true, OutputKnown: true}}
	AddUsage(&total, first, false)
	AddUsage(&total, second, true)
	if total.InputTokens != 50 || total.OutputTokens != 5 || !total.Metrics.Partial || !total.Metrics.MixedModel {
		t.Fatal(total)
	}
}

func TestPerExchangeRemainders(t *testing.T) {
	var total Result
	AddUsage(&total, Result{InputTokens: 100, OutputTokens: 10, Metrics: Metrics{InputKnown: true, OutputKnown: true, CacheRead: fixtureCount(30)}}, false)
	AddUsage(&total, Result{InputTokens: 100, OutputTokens: 10, Metrics: Metrics{InputKnown: true, OutputKnown: true, CacheWrite: fixtureCount(50)}}, true)
	m := total.Metrics
	if !m.Partial || m.PairedRead != 30 || m.PairedInput != 100 || m.UnsplitWithRead != 70 || m.UnsplitWithWrite != 50 || m.Uncached != nil {
		t.Fatalf("a different exchange changed known residuals: %+v", m)
	}
}
func TestSelectedModelOnlyFillsMissingReceiptsForComparison(t *testing.T) {
	for _, tc := range []struct {
		first, second, reported string
		mixed                   bool
	}{
		{"", "", "", false}, {"", "chosen", "chosen", false}, {"actual", "", "actual", true}, {"actual", "actual", "actual", false},
	} {
		var total Result
		total.addUsage(Result{Model: tc.first}, false, "chosen")
		total.addUsage(Result{Model: tc.second}, true, "chosen")
		if total.Model != tc.reported || total.Metrics.MixedModel != tc.mixed {
			t.Errorf("(%q,%q) became %+v", tc.first, tc.second, total)
		}
	}
}

func TestCostCoverageIsIndependentFromTokenCoverage(t *testing.T) {
	amount := 0.0
	for _, first := range []bool{true, false} {
		var total Result
		for i := 0; i < 3; i++ {
			part := Result{InputTokens: 10, OutputTokens: 2, Metrics: Metrics{InputKnown: true, OutputKnown: true}}
			if (i == 0) == first {
				part.Metrics.CostUSD = &amount
			}
			AddUsage(&total, part, i > 0)
		}
		if total.Metrics.Partial || !total.Metrics.CostPartial || total.Metrics.CostUSD == nil || *total.Metrics.CostUSD != 0 || total.InputTokens != 30 || total.OutputTokens != 6 {
			t.Fatal(total)
		}
	}
}
