package agent

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestEngineNeverContinuesWithChangedKey(t *testing.T) {
	for _, mode := range []string{"during-response", "during-tool"} {
		t.Run(mode, func(t *testing.T) {
			key := "first"
			engine := NewEngine(func(string) string { return key })
			attempts := 0
			engine.client.Transport = roundTrip(func(req *http.Request) (*http.Response, error) {
				defer req.Body.Close()
				attempts++
				if attempts > 1 {
					return nil, io.ErrUnexpectedEOF
				}
				if mode == "during-response" {
					key = "replacement"
				}
				body := `{"choices":[{"message":{"tool_calls":[{"id":"c","type":"function","function":{"name":"create_document","arguments":"{\"name\":\"report.md\",\"text\":\"snapshot\"}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":14}}`
				return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
			})
			result, err := engine.Run(t.Context(), prompt("deepseek"), func(p Progress) {
				if p.Document != nil {
					t.Error("tool executed after credential withdrawal")
				}
				if p.Action != "" {
					if mode == "during-response" {
						t.Error("tool started after credential replacement")
					}
					key = ""
				}
			})
			if !errors.Is(err, ErrAuthorizationChanged) || attempts != 1 || result.Metrics.Requests != 1 || result.InputTokens != 14 {
				t.Fatalf("unexpected continuation: calls=%d err=%v result=%+v", attempts, err, result)
			}
		})
	}
}
