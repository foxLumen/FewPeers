package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func injectServer(t *testing.T, handler http.HandlerFunc) *Engine {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	e := NewEngine(func(route string) string { return "test-" + route })
	e.client.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		rerouted := r.Clone(r.Context())
		rerouted.URL.Scheme = "http"
		rerouted.URL.Host = server.Listener.Addr().String()
		return http.DefaultTransport.RoundTrip(rerouted)
	})
	return e
}

func prompt(route string) Request {
	return Request{Target: Target{Route: route, Model: "model-A"}, Messages: []Message{{Role: "user", Content: "整理重点"}}}
}

func TestProviderIsolation(t *testing.T) {
	for route, url := range map[string]string{"deepseek": "https://api.deepseek.com/chat/completions", "glm": "https://open.bigmodel.cn/api/paas/v4/chat/completions", "gemini": "https://generativelanguage.googleapis.com/v1beta/openai/chat/completions"} {
		t.Run(route, func(t *testing.T) {
			e := NewEngine(func(id string) string { return "key-" + id })
			e.client.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
				if r.Method != "POST" || r.Header.Get("Authorization") != "Bearer key-"+route || r.URL.String() != url || r.Header.Get("Content-Type") != "application/json" {
					t.Fatal("cross-provider request")
				}
				var body struct {
					Model    string
					Tools    []any
					Messages []Message
					Stream   bool
				}
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Fatal(err)
				}
				if body.Model != "model-A" || len(body.Tools) < 2 || !body.Stream || body.Messages[0].Role != "system" || body.Messages[1].Content != "整理重点" {
					t.Fatalf("unexpected body %#v", body)
				}
				payload := ": ping\r\n\r\ndata: " + `{"choices":[{"delta":{"content":"答"}}]}` + "\r\n\r\ndata: " + `{"choices":[{"delta":{"content":"案"},"finish_reason":"stop"}],"model":"actual","usage":{"prompt_tokens":42,"completion_tokens":12}}` + "\n\ndata: [DONE]\n\n"
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(payload)), Header: http.Header{"Content-Type": []string{"text/event-stream; charset=utf-8"}}}, nil
			})
			var text string
			got, err := e.Run(context.Background(), prompt(route), func(p Progress) { text += p.Delta })
			if err != nil || text != "答案" || got.Model != "actual" || got.InputTokens != 42 || got.OutputTokens != 12 {
				t.Fatal(got, text, err)
			}
		})
	}
}

func TestMultiRoundToolsAndMaterialBoundary(t *testing.T) {
	var calls atomic.Int32
	var original []byte
	e := injectServer(t, func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		switch calls.Add(1) {
		case 1:
			original = b
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintln(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"a","type":"function","function":{"name":"read_material","arguments":"{\"index\":"},"extra_content":{"google":{"thought_signature":"opaque"}}}]}}]}`)
			fmt.Fprintln(w)
			fmt.Fprintln(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"1}"}}]},"finish_reason":"tool_calls"}]}`)
			fmt.Fprintln(w)
		case 2:
			if !strings.Contains(string(b), "参与者共二十位") || !strings.Contains(string(b), "opaque") || !strings.Contains(string(b), `"tool_call_id":"a"`) {
				t.Error("missing result or provider signature")
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","tool_calls":[{"id":"b","type":"function","function":{"name":"create_document","arguments":"{\"name\":\"纪要.md\",\"text\":\"# 报名人数\\n20 人\"}"}}]},"finish_reason":"tool_calls"}]}`)
		case 3:
			if !strings.Contains(string(b), `"tool_call_id":"b"`) {
				t.Error("missing document receipt")
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"已汇总"},"finish_reason":"stop"}]}`)
		default:
			t.Error("unexpected additional model request")
		}
	})
	p := prompt("gemini")
	p.Files = []Material{{Name: "报名表.txt", Text: "参与者共二十位"}}
	var docs []Material
	var text string
	_, err := e.Run(context.Background(), p, func(ev Progress) {
		text += ev.Delta
		if ev.Document != nil {
			docs = append(docs, *ev.Document)
		}
	})
	if err != nil || calls.Load() != 3 || len(docs) != 1 || docs[0].Name != "纪要.md" || !strings.Contains(docs[0].Text, "20 人") || text != "已汇总" {
		t.Fatal(err, text, docs)
	}
	if !strings.Contains(string(original), "报名表.txt") {
		t.Fatal("no material inventory")
	}
}

func TestToolScopeAndLength(t *testing.T) {
	files := []Material{{Name: "钱塘.txt", Text: "甲乙丙\n春天到了\n飞鸟"}}
	for _, bad := range [][2]string{
		{"read_material", `{"index":-1}`}, {"read_material", `{"index":2}`}, {"shell", `{"command":"true"}`},
		{"create_document", `{"name":"../报告.md","text":"坏"}`}, {"create_document", `{"name":".env","text":"坏"}`},
		{"create_document", `{"name":"a.command","text":"unsafe"}`}, {"read_material", `{"index":1,"offset":-1}`}, {"search_materials", "malformed"},
	} {
		_, doc, err := executeTool(bad[0], bad[1], files)
		if err == nil || doc != nil {
			t.Errorf("unexpected access %v", bad)
		}
	}
	text, _, err := executeTool("search_materials", `{"query":"春天"}`, files)
	if err != nil || !strings.Contains(text, "春天到了") {
		t.Fatal(err, text)
	}
	text, _, err = executeTool("read_material", `{"index":1,"offset":2}`, files)
	if err != nil || !strings.Contains(text, "丙") || strings.Contains(text, "甲") {
		t.Fatal(err, text)
	}
}

func TestProviderErrorsNeverRetryOrLeakHeaders(t *testing.T) {
	for _, test := range []struct {
		status int
		body   string
	}{
		{401, "test-deepseek"}, {429, "test-deepseek"}, {302, "redirect"}, {500, "test-deepseek"},
		{200, `data: {"error":{"message":"test-deepseek"}}` + "\n\n"},
		{200, `data: {"choices":[{"delta":{"content":"截断"}}]}` + "\n\n"},
		{200, "data: {!\n\n"}, {200, "data: [DONE]\n\n"},
	} {
		var count atomic.Int32
		e := injectServer(t, func(w http.ResponseWriter, r *http.Request) {
			count.Add(1)
			w.Header().Set("Content-Type", "text/event-stream")
			w.Header().Set("Location", "/other")
			w.WriteHeader(test.status)
			fmt.Fprint(w, test.body)
		})
		_, err := e.Run(context.Background(), prompt("deepseek"), func(Progress) {})
		if err == nil || strings.Contains(err.Error(), "test-deepseek") || count.Load() != 1 {
			t.Errorf("code=%d calls=%d err=%v", test.status, count.Load(), err)
		}
	}
	e := NewEngine(func(string) string { return "" })
	for _, id := range []string{"missing", "codex", "glm"} {
		if _, err := e.Run(context.Background(), prompt(id), func(Progress) {}); err == nil {
			t.Error("missing authorization accepted")
		}
	}
}

func TestAgentStopsLoopAndNetwork(t *testing.T) {
	t.Run("repeated tools", func(t *testing.T) {
		calls := atomic.Int32{}
		e := injectServer(t, func(w http.ResponseWriter, r *http.Request) {
			if calls.Add(1) > 8 {
				w.WriteHeader(500)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"choices":[{"message":{"tool_calls":[{"id":"c","type":"function","function":{"name":"unknown","arguments":"{}"}}]},"finish_reason":"tool_calls"}]}`)
		})
		_, err := e.Run(context.Background(), prompt("glm"), func(Progress) {})
		if err == nil || calls.Load() < 2 || calls.Load() > 8 {
			t.Fatal(err, calls.Load())
		}
	})
	t.Run("abort", func(t *testing.T) {
		ready := make(chan struct{})
		e := injectServer(t, func(w http.ResponseWriter, r *http.Request) {
			io.Copy(io.Discard, r.Body)
			close(ready)
			select {
			case <-r.Context().Done():
			case <-time.After(time.Second):
			}
		})
		ctx, stop := context.WithTimeout(context.Background(), time.Second)
		defer stop()
		go func() { <-ready; stop() }()
		_, err := e.Run(ctx, prompt("glm"), func(Progress) {})
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	})
}
