package agent

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

func TestMalformedCompletionCannotTriggerMoreRequests(t *testing.T) {
	for _, tc := range []struct{ name, kind, payload string }{
		{"missing-tools", "text/event-stream", `data: {"choices":[{"delta":{"content":"部分"},"finish_reason":"tool_calls"}]}` + "\n\ndata: [DONE]\n\n"},
		{"unsupported-legacy", "text/event-stream", `data: {"choices":[{"delta":{"content":"部分","function_call":{"name":"calculate","arguments":"{}"}},"finish_reason":"function_call"}]}` + "\n\ndata: [DONE]\n\n"},
		{"legacy-on-stop", "application/json", `{"choices":[{"message":{"content":"部分","function_call":{"name":"calculate","arguments":"{}"}},"finish_reason":"stop"}]}`},
		{"mixed-ids", "text/event-stream", `data: {"choices":[{"delta":{"content":"部分","tool_calls":[{"id":"a","index":0,"function":{"name":"calculate"}}]}}]}` + "\n\n" + `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"b","function":{"arguments":"{}"}}]},"finish_reason":"tool_calls"}]}` + "\n\n"},
		{"duplicate-ids", "application/json", `{"choices":[{"message":{"content":"部分","tool_calls":[{"id":"a","type":"function","function":{"name":"calculate","arguments":"{}"}},{"id":"a","type":"function","function":{"name":"calculate","arguments":"{}"}}]},"finish_reason":"tool_calls"}]}`},
		{"after-stop", "text/event-stream", `data: {"choices":[{"delta":{"content":"部分"},"finish_reason":"stop"}]}` + "\n\n" + `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"a","function":{"name":"calculate","arguments":"{}"}}]},"finish_reason":"tool_calls"}]}` + "\n\n"},
		{"missing-status", "application/json", `{"choices":[{"message":{"content":"部分"}}]}`},
		{"invalid-arguments", "application/json", `{"choices":[{"message":{"content":"部分","tool_calls":[{"id":"a","type":"function","function":{"name":"calculate","arguments":"{"}}]},"finish_reason":"tool_calls"}]}`},
		{"unsupported-type", "application/json", `{"choices":[{"message":{"content":"部分","tool_calls":[{"id":"a","type":"other","function":{"name":"calculate","arguments":"{}"}}]},"finish_reason":"tool_calls"}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var hits atomic.Int32
			e := injectServer(t, func(w http.ResponseWriter, r *http.Request) {
				if hits.Add(1) > 1 {
					w.WriteHeader(500)
					return
				}
				w.Header().Set("Content-Type", tc.kind)
				fmt.Fprint(w, tc.payload)
			})
			var text strings.Builder
			_, err := e.Run(context.Background(), prompt("deepseek"), func(progress Progress) {
				if progress.Action != "" || progress.Document != nil {
					t.Error("executed malformed call")
				}
				text.WriteString(progress.Delta)
			})
			if err == nil || hits.Load() != 1 || text.String() != "部分" {
				t.Fatalf("should stop once with partial text: calls=%d err=%v", hits.Load(), err)
			}
		})
	}
}
