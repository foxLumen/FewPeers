package agent

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestNativeMeasuredToolRoundsAndContinuation(t *testing.T) {
	for _, route := range []string{"deepseek", "glm"} {
		t.Run(route, func(t *testing.T) {
			var hits atomic.Int32
			engine := injectServer(t, func(w http.ResponseWriter, r *http.Request) {
				var body struct {
					Messages []struct {
						Role         string
						Content      string
						Continuation string `json:"reasoning_content"`
					}
					Effort string `json:"reasoning_effort"`
				}
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Effort != "high" {
					t.Error(err, "reasoning option")
				}
				w.Header().Set("Content-Type", "text/event-stream")
				time.Sleep(3 * time.Millisecond)
				switch hits.Add(1) {
				case 1:
					fmt.Fprintln(w, `data: {"choices":[{"delta":{"reasoning_content":"opaque-"}}]}`)
					fmt.Fprintln(w, `data: {"choices":[{"delta":{"reasoning_content":"state","tool_calls":[{"id":"a","index":0,"type":"function","function":{"name":"calculate","arguments":"{\"expression\":\"1+2\"}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":42,"completion_tokens":1,"prompt_cache_hit_tokens":30,"prompt_cache_miss_tokens":12,"prompt_tokens_details":{"cached_tokens":30},"cost_usd":0.001}}`)
					fmt.Fprintln(w, `data: {"choices":[],"usage":{"prompt_tokens":42,"completion_tokens":1}}`)
				case 2:
					if len(body.Messages) != 4 || body.Messages[2].Role != "assistant" || body.Messages[2].Continuation != "opaque-state" || body.Messages[2].Content != "" || body.Messages[3].Content != "3" {
						t.Error("continuation lost")
					}
					fmt.Fprintln(w, `data: {"choices":[{"delta":{"content":"three"},"finish_reason":"stop"}],"model":"verified"}`)
					fmt.Fprintln(w, `data: {"choices":[],"usage":{"prompt_tokens":15,"completion_tokens":4,"prompt_tokens_details":{"cached_tokens":8,"cache_write_tokens":3},"cost_usd":0.002}}`)
				default:
					t.Error("unintended request")
				}
				fmt.Fprintln(w, "data: [DONE]")
			})
			in := prompt(route)
			in.Target.Effort = "high"
			in.Target.Model = map[string]string{"deepseek": "deepseek-v4-pro", "glm": "glm-5.3"}[route]
			var visible string
			result, err := engine.Run(t.Context(), in, func(update Progress) {
				visible += update.Delta
				if update.Action != "" {
					time.Sleep(8 * time.Millisecond)
				}
			})
			metrics := result.Metrics
			if err != nil || result.Model != "verified" || hits.Load() != 2 || visible != "three" {
				t.Error(visible, result, err)
			}
			if !metrics.MixedModel || !metrics.Partial {
				t.Error("the first request only has a selected model, the second reports a different one")
			}
			if metrics.Requests != 2 || !metrics.InputKnown || !metrics.OutputKnown || result.InputTokens != 57 || result.OutputTokens != 5 ||
				metrics.CacheRead == nil || *metrics.CacheRead != 38 || metrics.CacheWrite == nil || *metrics.CacheWrite != 3 ||
				metrics.Uncached == nil || *metrics.Uncached != 16 || metrics.CostUSD == nil || *metrics.CostUSD != 0.003 {
				t.Errorf("usage %#v", result)
			}
			if metrics.ModelMS < 5 || metrics.FirstTokenMS < 12 || metrics.DurationMS < metrics.FirstTokenMS || metrics.DurationMS-metrics.ModelMS < 6 {
				t.Errorf("elapsed %#v", metrics)
			}
			raw, _ := json.Marshal(result)
			if strings.Contains(string(raw), "opaque") {
				t.Fatal("private continuation leaked to state")
			}
		})
	}
}

func TestNativePartialUsageAndExplicitZero(t *testing.T) {
	for _, tc := range []struct {
		name, body    string
		status        int
		known, failed bool
	}{
		{"partial", `data: {"choices":[{"delta":{"content":"unfinished"}}],"usage":{"prompt_tokens":0,"completion_tokens":0,"prompt_tokens_details":{"cached_tokens":0},"cost_usd":0}}` + "\n\ndata: {", 200, true, true},
		{"unavailable", `data: {"choices":[{"delta":{"content":"answer"},"finish_reason":"stop"}]}`, 200, false, false},
		{"negative", `data: {"choices":[{"delta":{"content":"answer"},"finish_reason":"stop"}],"usage":{"prompt_tokens":-1,"completion_tokens":-3,"prompt_cache_hit_tokens":-2,"cost_usd":-1}}`, 200, false, false},
		{"status", "", 429, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			engine := injectServer(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				w.WriteHeader(tc.status)
				fmt.Fprintln(w, tc.body)
			})
			result, err := engine.Run(t.Context(), prompt("gemini"), func(Progress) {})
			m := result.Metrics
			if (err != nil) != tc.failed || m.Requests != 1 || m.InputKnown != tc.known || m.OutputKnown != tc.known || (m.CostUSD != nil) != tc.known || (m.CacheRead != nil) != tc.known || result.InputTokens != 0 || result.OutputTokens != 0 {
				t.Error(result, err)
			}
		})
	}
}

func TestNativePreflightDoesNotCountAsInference(t *testing.T) {
	in := prompt("glm")
	in.Messages[0].Content = strings.Repeat("x", 3<<20)
	engine := NewEngine(func(string) string { return "test-glm" })
	engine.client.Transport = roundTrip(func(*http.Request) (*http.Response, error) { t.Fatal("unexpected model request"); return nil, nil })
	result, err := engine.Run(t.Context(), in, func(Progress) {})
	if err == nil || result.Metrics.Requests != 0 || result.Metrics.ModelMS != 0 || result.Metrics.FirstTokenMS != 0 {
		t.Error(result, err)
	}
}

func TestNativePartialCacheCoverageIsMarked(t *testing.T) {
	for _, missing := range []int{1, 2} {
		var hits atomic.Int32
		engine := injectServer(t, func(w http.ResponseWriter, r *http.Request) {
			n := int(hits.Add(1))
			usage := `"prompt_tokens":10,"completion_tokens":2,"prompt_cache_hit_tokens":7,"prompt_cache_miss_tokens":3,"cost_usd":0.01`
			if n == missing {
				usage = `"prompt_tokens":15,"completion_tokens":3`
			}
			w.Header().Set("Content-Type", "application/json")
			if n == 1 {
				fmt.Fprintf(w, `{"usage":{%s},"choices":[{"message":{"tool_calls":[{"id":"a","type":"function","function":{"name":"calculate","arguments":"{\"expression\":\"1+2\"}"}}]},"finish_reason":"tool_calls"}]}`, usage)
			} else {
				fmt.Fprintf(w, `{"usage":{%s},"choices":[{"message":{"content":"ok"},"finish_reason":"stop"}]}`, usage)
			}
		})
		result, err := engine.Run(t.Context(), prompt("deepseek"), nil)
		m := result.Metrics
		if err != nil || m.Requests != 2 || !m.Partial || result.InputTokens != 25 || m.CacheRead == nil || *m.CacheRead != 7 ||
			m.Uncached == nil || *m.Uncached != 3 || m.CostUSD == nil || *m.CostUSD != 0.01 {
			t.Fatal(result, err)
		}
	}
}

func TestNativePreservesUsageBeforeFailedExchange(t *testing.T) {
	var hits atomic.Int32
	engine := injectServer(t, func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) > 1 {
			w.WriteHeader(503)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"usage":{"prompt_tokens":3,"completion_tokens":2},"choices":[{"message":{"tool_calls":[{"id":"a","type":"function","function":{"name":"calculate","arguments":"{\"expression\":\"1+2\"}"}}]},"finish_reason":"tool_calls"}]}`)
	})
	result, err := engine.Run(t.Context(), prompt("deepseek"), nil)
	if err == nil || hits.Load() != 2 || result.Metrics.Requests != 2 || !result.Metrics.Partial || result.InputTokens != 3 || result.OutputTokens != 2 {
		t.Error(result, err)
	}
}

func TestNativeModelTimingExcludesProgressConsumer(t *testing.T) {
	engine := injectServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"choices":[{"message":{"content":"ok"},"finish_reason":"stop"}]}`)
	})
	result, err := engine.Run(t.Context(), prompt("glm"), func(Progress) { time.Sleep(18 * time.Millisecond) })
	if err != nil || result.Metrics.DurationMS-result.Metrics.ModelMS < 15 {
		t.Error("counted local progress handling as model time", result.Metrics, err)
	}
}
