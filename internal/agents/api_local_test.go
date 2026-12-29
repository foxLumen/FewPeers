//go:build darwin

package agents

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"fewpeers/internal/agent"
)

// Both installed CLIs run with a synthetic HOME and no outbound network
// outside loopback. The Go side substitutes an in-memory provider transport.
func TestExternalAPILocal(t *testing.T) {
	if os.Getenv("FEWPEERS_CHECK_INSTALLED") != "1" {
		t.Skip("optional API integrations")
	}
	for _, test := range []struct{ route, effort string }{
		{"deepseek", ""}, {"glm", ""}, {"gemini", ""}, {"deepseek", "low"}, {"deepseek", "medium"}, {"deepseek", "high"}, {"deepseek", "xhigh"}, {"deepseek", "max"},
		{"glm", "low"}, {"glm", "high"}, {"glm", "max"}, {"gemini", "low"},
	} {
		route := test.route
		t.Run(route+"-"+test.effort, func(t *testing.T) {
			folder, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			manager := New(folder)
			target := agent.Target{Effort: test.effort, Route: route, Executor: "codex", Model: "fixture-model", AccountID: strings.Repeat("c", 32)}
			if route == "gemini" {
				target.Executor = "antigravity"
				target.Model = localGeminiModel(t, manager, folder)
			}
			if !manager.Available(target.Executor) {
				t.Skip("not installed")
			}
			var calls atomic.Int32
			manager.apiTransport = fixtureTransport(func(req *http.Request) (*http.Response, error) {
				count := calls.Add(1)
				response := httptest.NewRecorder()
				raw, err := io.ReadAll(req.Body)
				if err != nil || !strings.Contains(string(raw), "fixture-question") || strings.Contains(string(raw), "secret-fixture-key") {
					t.Error("unexpected API body")
				}
				if test.effort != "" {
					var fields object
					if json.Unmarshal(raw, &fields) != nil {
						t.Error("invalid request")
					}
					level := str(obj(fields["reasoning"])["effort"])
					if route == "gemini" {
						level = str(obj(obj(fields["generationConfig"])["thinkingConfig"])["thinkingLevel"])
					}
					if !strings.EqualFold(level, test.effort) {
						t.Error("effort changed before issue")
					}
				}
				if route == "gemini" {
					if req.Header.Get("x-goog-api-key") != "secret-fixture-key" || !strings.Contains(req.URL.Path, target.Model) || strings.Contains(string(raw), "\"tools\"") {
						t.Error("unexpected Gemini relay")
					}
					response.Header().Set("Content-Type", "text/event-stream")
					fmt.Fprintf(response, `data: {"candidates":[{"content":{"parts":[{"text":"fixture-answer"}],"role":"model"},"finishReason":"STOP","index":0}],"usageMetadata":{"promptTokenCount":10,"cachedContentTokenCount":3,"candidatesTokenCount":4,"totalTokenCount":14},"modelVersion":%q}`+"\n\n", target.Model)
				} else {
					var body struct{ Model string }
					if json.Unmarshal(raw, &body) != nil || body.Model != target.Model || req.Header.Get("Authorization") != "Bearer secret-fixture-key" {
						t.Error("unexpected Responses relay")
					}
					sendCodexFixture(response, count, false)
				}
				return response.Result(), nil
			})
			ctx, cancel := context.WithTimeout(t.Context(), 35*time.Second)
			defer cancel()
			var text strings.Builder
			req := agent.Request{Target: target, APIKey: "secret-fixture-key", Permission: "readonly", Folder: folder, Messages: []agent.Message{{Role: "user", Content: "fixture-question"}}}
			result, err := manager.Run(ctx, req, func(update agent.Progress) { text.WriteString(update.Delta) })
			if err != nil || calls.Load() != 1 || text.String() != "fixture-answer" || result.Model != target.Model ||
				result.NativeID != "" || result.NativeVersion != "" || result.Metrics.Requests != 1 || result.InputTokens != 10 ||
				result.Metrics.CacheRead == nil || *result.Metrics.CacheRead != 3 || result.OutputTokens != 4 {
				t.Fatalf("error=%v calls=%d response bytes=%d input=%d output=%d", err, calls.Load(), text.Len(), result.InputTokens, result.OutputTokens)
			}
			t.Log("one selected model request, cache reconciled, no persistent native identity")
		})
	}
}

// Discover a model from a fresh, local fake API session. No real catalog or
// account is consulted and no prompt is sent during discovery.
func localGeminiModel(t *testing.T, manager *Manager, folder string) string {
	t.Helper()
	if !manager.Available("antigravity") {
		t.Skip("not installed")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	target := agent.Target{Route: "gemini", Executor: "antigravity", Model: "placeholder"}
	relay, err := openRelay(ctx, target, "fixture", fixtureTransport(func(*http.Request) (*http.Response, error) {
		t.Error("unexpected discovery request")
		return nil, errProtocol
	}))
	if err != nil {
		t.Fatal(err)
	}
	defer relay.close()
	peer, err := manager.apiPeer(ctx, relay, folder)
	if err != nil {
		t.Fatal("discovery", err)
	}
	defer peer.close()
	_, opened, err := peer.openACP("", folder, nil)
	if err != nil || acpModel(opened) == "" {
		t.Fatal("missing model in local session", err)
	}
	return acpModel(opened)
}

func TestFilterGeminiLocal(t *testing.T) {
	if os.Getenv("FEWPEERS_CHECK_INSTALLED") != "1" {
		t.Skip("optional API catalog")
	}
	folder, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	manager := New(folder)
	id := localGeminiModel(t, manager, folder)
	models := []agent.ModelInfo{
		{ID: "not-listed", Name: "invalid"},
		{ID: id, Name: "Test", Efforts: []string{"low", "high", "invented"}},
	}
	catalog, err := manager.FilterCatalog(t.Context(), agent.Target{Route: "gemini", Executor: "antigravity"}, agent.Catalog{Models: models})
	if err != nil || len(catalog.Models) != 1 || catalog.Models[0].ID != id || len(catalog.Models[0].Efforts) != 2 {
		t.Fatal("Gemini catalog did not match installed CLI", err)
	}
}

// One prompt authorizes one upstream request. Only a completed, approved
// operation may trigger a follow-up, with no reuse of a subscription profile.
func TestExternalAPIWriteLocal(t *testing.T) {
	if os.Getenv("FEWPEERS_CHECK_INSTALLED") != "1" {
		t.Skip("optional API tools")
	}
	for _, accepted := range []bool{false, true} {
		t.Run(fmt.Sprintf("approved=%t", accepted), func(t *testing.T) {
			folder, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			manager := New(folder)
			if !manager.Available("codex") {
				t.Skip("not installed")
			}
			var calls atomic.Int32
			manager.apiTransport = fixtureTransport(func(req *http.Request) (*http.Response, error) {
				count := calls.Add(1)
				raw, err := io.ReadAll(req.Body)
				if err != nil || !strings.Contains(string(raw), "fixture-question") || !strings.Contains(string(raw), "fewpeers_write_file") ||
					strings.Contains(string(raw), folder) || strings.Contains(string(raw), "secret-fixture-key") || req.Header.Get("Authorization") != "Bearer secret-fixture-key" ||
					count > 2 || count > 1 && (!accepted || !strings.Contains(string(raw), "文件已写入")) {
					t.Error("unexpected relay request or tool receipt")
				}
				response := httptest.NewRecorder()
				sendCodexFixture(response, count, count == 1)
				return response.Result(), nil
			})
			req := agent.Request{Target: agent.Target{Route: "glm", Executor: "codex", Model: "fixture-model"}, APIKey: "secret-fixture-key", Permission: "ask", Folder: folder, Messages: []agent.Message{{Role: "user", Content: "fixture-question"}}}
			approvals := 0
			req.Approve = func(context.Context, agent.Approval) bool { approvals++; return accepted }
			ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
			defer cancel()
			res, err := manager.Run(ctx, req, func(agent.Progress) {})
			written, readErr := os.ReadFile(filepath.Join(folder, "work.md"))
			if approvals != 1 || res.NativeID != "" || res.NativeVersion != "" {
				t.Fatalf("approval count or session binding: %d, %v", approvals, err)
			}
			if !accepted {
				if err == nil || calls.Load() != 1 || res.Metrics.Requests != 1 || !os.IsNotExist(readErr) {
					t.Fatalf("denied op did not stop, %d calls, err=%v", calls.Load(), err)
				}
			} else if err != nil || calls.Load() != 2 || res.Metrics.Requests != 2 || readErr != nil || string(written) != "fixture-contents" || res.InputTokens != 20 || res.OutputTokens != 8 || res.Metrics.CacheRead == nil || *res.Metrics.CacheRead != 6 {
				t.Fatalf("approved op, %d calls, err=%v, in=%d out=%d", calls.Load(), err, res.InputTokens, res.OutputTokens)
			}
		})
	}
}
