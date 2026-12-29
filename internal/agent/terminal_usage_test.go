package agent

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

const truncatedStream = "data: " + `{"choices":[{"delta":{"content":"部分","tool_calls":[{"id":"x","type":"function","function":{"name":"calculate","arguments":"{}"}}]},"finish_reason":"length"}]}` + "\n\n"

func TestUsageAfterTerminalFailure(t *testing.T) {
	const usage = "data: " + `{"model":"actual","choices":[],"usage":{"prompt_tokens":100,"completion_tokens":21,"prompt_cache_hit_tokens":60,"cost_usd":0.041}}` + "\n\n"
	const extraChoice = "data: " + `{"choices":[{"delta":{"content":"继续"},"finish_reason":"stop"}],"usage":{"prompt_tokens":999}}` + "\n\n"
	for _, tc := range []struct {
		name, reason, tail string
		billed             bool
	}{
		{"length", "length", ": heartbeat\n\n" + usage + "data: [DONE]\n\n", true},
		{"max-tokens", "max_tokens", usage + extraChoice, true},
		{"safety", "safety", usage, true},
		{"split", "length", "data: " + `{"choices":[],"usage":{"prompt_tokens":100}}` + "\n\ndata: " + `{"model":"actual","usage":{"completion_tokens":21,"prompt_cache_hit_tokens":60,"cost_usd":0.041}}` + "\n\n", true},
		{"bad-tail", "length", "data: {\n\n" + usage, false},
		{"ambiguous-tail", "length", "data: " + `{"usage":{"prompt_tokens":999},"usage":{"prompt_tokens":100}}` + "\n\n", false},
		{"another-choice", "length", extraChoice + usage, false},
		{"after-done", "length", "data: [DONE]\n\n" + usage, false},
		{"too-many-lines", "length", strings.Repeat(": comment\n", 64) + usage, false},
		{"too-many-bytes", "length", ":" + strings.Repeat("x", 64<<10) + "\n" + usage, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			engine := NewEngine(func(string) string { return "fixture" })
			attempts := 0
			engine.client.Transport = roundTrip(func(req *http.Request) (*http.Response, error) {
				defer req.Body.Close()
				attempts++
				body := strings.Replace(truncatedStream, "length", tc.reason, 1) + tc.tail
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
			})
			var text strings.Builder
			result, err := engine.Run(t.Context(), prompt("deepseek"), func(p Progress) {
				if p.Action != "" || p.Document != nil {
					t.Fatal("tool executed after terminal failure")
				}
				text.WriteString(p.Delta)
			})
			if err == nil || tc.reason != "safety" && !errors.Is(err, errTooLong) || attempts != 1 || text.String() != "部分" {
				t.Fatalf("terminal failure changed: attempts=%d text=%q err=%v", attempts, text.String(), err)
			}
			metrics := result.Metrics
			if metrics.Requests != 1 || metrics.InputKnown != tc.billed || metrics.OutputKnown != tc.billed || (metrics.CostUSD != nil) != tc.billed {
				t.Fatalf("incorrect usage after failure: %+v", result)
			}
			if tc.billed && (result.Model != "actual" || result.InputTokens != 100 || result.OutputTokens != 21 || *metrics.CostUSD != 0.041 || metrics.CacheRead == nil || *metrics.CacheRead != 60) {
				t.Fatalf("usage lost or misattributed: %+v", result)
			}
		})
	}
}

func TestTerminalFailureBoundsUsageWait(t *testing.T) {
	for _, mode := range []string{"context", "body-close"} {
		t.Run(mode, func(t *testing.T) {
			engine := NewEngine(func(string) string { return "fixture" })
			engine.client.Transport = roundTrip(func(req *http.Request) (*http.Response, error) {
				defer req.Body.Close()
				reader, writer := io.Pipe()
				t.Cleanup(func() { writer.Close() })
				go func() {
					if _, err := fmt.Fprint(writer, truncatedStream); err == nil && mode == "context" {
						<-req.Context().Done()
						writer.Close()
					}
				}()
				return &http.Response{StatusCode: 200, Body: reader}, nil
			})
			done := make(chan error, 1)
			go func() {
				result, err := engine.Run(t.Context(), prompt("glm"), nil)
				if result.Metrics.Requests != 1 {
					t.Error("unexpected request count")
				}
				done <- err
			}()
			select {
			case err := <-done:
				if !errors.Is(err, errTooLong) {
					t.Fatalf("masked terminal failure: %v", err)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("usage wait did not terminate")
			}
		})
	}
}

func TestUsageAtLocalLimit(t *testing.T) {
	for _, reason := range []string{"length", "max_tokens", "safety", "content_filter", "stop", "tool_calls"} {
		t.Run(reason, func(t *testing.T) {
			engine := NewEngine(func(string) string { return "fixture" })
			const tail = "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":100,\"completion_tokens\":110000,\"cost_usd\":0.041}}\n\ndata: [DONE]\n\n"
			open := "data: {\"choices\":[{\"delta\":{\"content\":\"" + strings.Repeat("字", 80000) + "\"}}]}\n\n"
			last := fmt.Sprintf("data: {\"choices\":[{\"delta\":{\"content\":\"尾\"},\"finish_reason\":%q}]}\n\n", reason)
			if reason == "tool_calls" {
				last = strings.Replace(last, `"content":"尾"`, `"content":"尾","tool_calls":[{"id":"x","type":"function","function":{"name":"calculate","arguments":"{}"}}]`, 1)
			}
			attempts := 0
			engine.client.Transport = roundTrip(func(req *http.Request) (*http.Response, error) {
				defer req.Body.Close()
				attempts++
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(open + last + tail))}, nil
			})
			var bytes int
			got, err := engine.Run(t.Context(), prompt("deepseek"), func(p Progress) { bytes += len(p.Delta) })
			if bytes != 240000 || got.InputTokens != 100 || got.OutputTokens != 110000 || got.Metrics.CostUSD == nil || *got.Metrics.CostUSD != 0.041 || !errors.Is(err, errTooLong) || attempts != 1 {
				t.Fatalf("textBytes=%d, inputs=%d, outputs=%d, cost=%v, calls=%d, err=%v", bytes, got.InputTokens, got.OutputTokens, got.Metrics.CostUSD, attempts, err)
			}
		})
	}
}

func TestUsageWithRejectedImage(t *testing.T) {
	const remote = `"content":[{"type":"image_url","image_url":{"url":"https://example.invalid/p.png"}}]`
	const corrupt = `"content":[{"type":"image_url","image_url":{"url":"data:image/png;base64,AAAA"}}]`
	const tool = `"tool_calls":[{"id":"x","type":"function","function":{"name":"calculate","arguments":"{}"}}]`
	const usage = `"model":"actual","usage":{"prompt_tokens":100,"completion_tokens":21,"cost_usd":0.041}`
	const tail = "data: " + `{"choices":[],` + usage + `}` + "\n\ndata: [DONE]\n\n"
	const stop = `{"delta":{` + remote + `},"finish_reason":"stop"}`
	const prefix = "data: " + `{"choices":[{"delta":{"content":"部分"}}]}` + "\n\n"
	for _, tc := range []struct {
		name, frame, suffix string
		stream, billed      bool
	}{
		{"same-frame", `{"choices":[` + stop + `],` + usage + `}`, "", true, true},
		{"later-frame", `{"choices":[{"delta":{` + corrupt + `},"finish_reason":"stop"}]}`, tail, true, true},
		{"non-stream", `{` + usage + `,"choices":[{"message":{` + corrupt + `},"finish_reason":"stop"}]}`, "", false, true},
		{"with-tool", `{"choices":[{"delta":{` + remote + `,` + tool + `},"finish_reason":"tool_calls"}]}`, tail, true, true},
		{"mixed-messages", `{"choices":[{"delta":{` + tool + `},"message":{` + corrupt + `},"finish_reason":"tool_calls"}]}`, tail, true, true},
		{"non-terminal", `{"choices":[{"delta":{` + remote + `}}]}`, tail, true, false},
		{"ambiguous-finish", `{"choices":[{"delta":{` + remote + `},"finish_reason":null,"finish_reason":"stop"}]}`, tail, true, false},
		{"ambiguous-usage", `{"choices":[` + stop + `],"usage":{"prompt_tokens":9},` + usage + `}`, "", true, false},
		{"late-choice", `{"choices":[` + stop + `]}`, prefix + tail, true, false},
		{"after-stop", `{"choices":[{"delta":{},"finish_reason":"stop"}],` + usage + `}`, "data: " + `{"choices":[` + stop + `],"usage":{"prompt_tokens":999}}` + "\n\n", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body, kind, wantText := tc.frame, "application/json", ""
			if tc.stream {
				body, kind, wantText = prefix+"data: "+tc.frame+"\n\n"+tc.suffix, "text/event-stream", "部分"
			}
			engine := NewEngine(func(string) string { return "fixture" })
			attempts := 0
			engine.client.Transport = roundTrip(func(req *http.Request) (*http.Response, error) {
				defer req.Body.Close()
				attempts++
				return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {kind}}, Body: io.NopCloser(strings.NewReader(body))}, nil
			})
			var text strings.Builder
			got, err := engine.Run(t.Context(), prompt("gemini"), func(p Progress) {
				if p.Action != "" || p.Document != nil {
					t.Fatal("rejected image triggered a tool or document")
				}
				text.WriteString(p.Delta)
			})
			if !errors.Is(err, errMalformed) || attempts != 1 || text.String() != wantText || got.Metrics.Requests != 1 {
				t.Fatalf("attempts=%d text=%q err=%v result=%+v", attempts, text.String(), err, got)
			}
			m := got.Metrics
			if m.InputKnown != tc.billed || m.OutputKnown != tc.billed || (m.CostUSD != nil) != tc.billed ||
				tc.billed && (got.Model != "actual" || got.InputTokens != 100 || got.OutputTokens != 21 || *m.CostUSD != 0.041) {
				t.Fatalf("unexpected metering after image rejection: %+v", got)
			}
		})
	}
}
