//go:build darwin

package agents

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fewpeers/internal/agent"
)

func TestInstalledCacheReceiptShapes(t *testing.T) {
	if os.Getenv("FEWPEERS_CHECK_INSTALLED") != "1" {
		t.Skip("optional, isolated local cache receipts")
	}
	for _, c := range []struct {
		name        string
		read, write *int
	}{
		{"missing", nil, nil},
		{"explicit-zero", countPointer(0), countPointer(0)},
		{"hit-and-write", countPointer(3), countPointer(2)},
	} {
		t.Run("codex/"+c.name, func(t *testing.T) {
			usage := object{"input_tokens": 10, "output_tokens": 4, "total_tokens": 14}
			if c.read != nil {
				usage["input_tokens_details"] = object{"cached_tokens": *c.read, "cache_write_tokens": *c.write}
			}
			got := probeCodexCache(t, usage)
			checkExternalCache(t, got, 10, c.read, c.write)
		})
		t.Run("antigravity/"+c.name, func(t *testing.T) {
			usage := object{"promptTokenCount": 10, "candidatesTokenCount": 4, "totalTokenCount": 14}
			if c.read != nil {
				usage["cachedContentTokenCount"] = *c.read
			}
			got := probeAntigravityCache(t, usage)
			// The GenerateContent test API only reports reads.
			checkExternalCache(t, got, 10, c.read, nil)
		})
		t.Run("pi/"+c.name, func(t *testing.T) {
			usage := object{"prompt_tokens": 10, "completion_tokens": 4, "total_tokens": 14}
			if c.read != nil {
				usage["prompt_tokens_details"] = object{"cached_tokens": *c.read, "cache_write_tokens": *c.write}
			}
			got := probePiCache(t, usage)
			checkExternalCache(t, got, 10, c.read, c.write)
		})
	}
	t.Run("pi/output-only", func(t *testing.T) {
		got := probePiCache(t, object{"completion_tokens": 10})
		m := got.Metrics
		if m.InputKnown || !m.OutputKnown || got.OutputTokens != 10 || !m.Partial || m.Uncached != nil {
			t.Fatalf("missing prompt became a measured input: %+v", got)
		}
	})
	t.Run("pi/input-only", func(t *testing.T) {
		got := probePiCache(t, object{"prompt_tokens": 10})
		m := got.Metrics
		if !m.InputKnown || m.OutputKnown || got.InputTokens != 10 || !m.Partial {
			t.Fatalf("missing completion became a measured output: %+v", got)
		}
	})
	t.Run("pi/omitted-prompt", func(t *testing.T) {
		got := probePiCache(t, object{"completion_tokens": 10,
			"prompt_tokens_details": object{"cached_tokens": 30}})
		m := got.Metrics
		if m.CacheRead == nil || *m.CacheRead != 30 || got.OutputTokens != 10 ||
			m.PairedInput != 0 || m.PairedRead != 0 || !m.Partial {
			t.Fatalf("lost measured tokens or invented hit rate: %+v", got)
		}
	})
}

func countPointer(x int) *int {
	return &x
}

func checkExternalCache(t *testing.T, got agent.Result, input int, read, write *int) {
	t.Helper()
	check := func(actual, upstream *int, unverified bool) bool {
		if upstream == nil {
			return actual != nil && *actual == 0 && unverified
		}
		return actual != nil && *actual == *upstream && unverified == (*upstream == 0)
	}
	raw, _ := json.Marshal(got.Metrics)
	t.Logf("input=%d output=%d metrics=%s", got.InputTokens, got.OutputTokens, raw)
	m := got.Metrics
	wantPaired := 0
	if read != nil && *read > 0 {
		wantPaired = input
	}
	if got.InputTokens != input || got.OutputTokens != 4 ||
		!check(m.CacheRead, read, m.CacheReadUnverified) || !check(m.CacheWrite, write, m.CacheWriteUnverified) ||
		m.PairedInput != wantPaired {
		t.Fatal("verified cache coverage disagrees with the upstream receipt")
	}
}

func probeCodexCache(t *testing.T, usage object) agent.Result {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cli := New(dir).paths["codex"]
	if cli == "" {
		t.Skip("Codex is unavailable")
	}
	profile := filepath.Join(dir, ".codex")
	if err := os.Mkdir(profile, 0700); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Upgrade") != "" {
			w.WriteHeader(http.StatusUpgradeRequired)
			return
		}
		if r.Method != "POST" || r.URL.Path != "/v1/responses" || r.Header.Get("Authorization") != "Bearer local-fixture-only" {
			t.Error("unexpected isolated request")
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		send := func(frame object) {
			raw, _ := json.Marshal(frame)
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", frame["type"], raw)
		}
		item := object{"type": "message", "id": "msg_fixture", "role": "assistant", "status": "completed",
			"content": []object{{"type": "output_text", "text": "fixture", "annotations": []object{}}}}
		send(object{"type": "response.output_item.done", "output_index": 0, "item": item})
		send(object{"type": "response.completed", "response": object{"id": "resp_fixture", "status": "completed",
			"output": []object{item}, "usage": usage}})
	}))
	defer server.Close()
	config := fmt.Sprintf("openai_base_url = %q\ncli_auth_credentials_store = \"file\"\ncheck_for_update_on_startup = false\n", server.URL+"/v1")
	if err := os.WriteFile(filepath.Join(profile, "config.toml"), []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(profile, "auth.json"), []byte(`{"OPENAI_API_KEY":"local-fixture-only"}`), 0600); err != nil {
		t.Fatal(err)
	}
	peer := localCodexProcess(t, cli, dir, profile, dir)
	defer peer.close()
	req := agent.Request{Target: agent.Target{Route: "codex"}, Folder: dir, Messages: []agent.Message{{Role: "user", Content: "fixture"}}}
	got, err := peer.runCodex(req, func(agent.Progress) {})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func probeAntigravityCache(t *testing.T, usage object) agent.Result {
	t.Helper()
	folder, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	manager := New(folder)
	model := localGeminiModel(t, manager, folder)
	var calls int
	manager.apiTransport = fixtureTransport(func(req *http.Request) (*http.Response, error) {
		calls++
		response := httptest.NewRecorder()
		response.Header().Set("Content-Type", "text/event-stream")
		frame := object{
			"candidates": []object{{"content": object{"parts": []object{{"text": "fixture"}}, "role": "model"},
				"finishReason": "STOP", "index": 0}},
			"usageMetadata": usage, "modelVersion": model,
		}
		raw, _ := json.Marshal(frame)
		fmt.Fprintf(response, "data: %s\n\n", raw)
		return response.Result(), nil
	})
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	req := agent.Request{
		Target: agent.Target{Route: "gemini", Executor: "antigravity", Model: model},
		Folder: folder, APIKey: "synthetic", Permission: "readonly", Messages: []agent.Message{{Role: "user", Content: "fixture"}},
	}
	got, err := manager.Run(ctx, req, func(agent.Progress) {})
	if err != nil || calls != 1 {
		t.Fatalf("fixture model requests=%d err=%v", calls, err)
	}
	return got
}

func probePiCache(t *testing.T, usage object) agent.Result {
	t.Helper()
	folder, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	manager := New(folder)
	if !manager.Available("pi") {
		t.Skip("Pi is unavailable")
	}
	manager.home = folder
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer local-only" {
			t.Error("unexpected isolated request")
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		send := func(choices []object, sample object) {
			frame := object{"id": "fixture", "model": "fixture-actual", "object": "chat.completion.chunk",
				"created": 1, "choices": choices, "usage": sample}
			raw, _ := json.Marshal(frame)
			fmt.Fprintf(w, "data: %s\n\n", raw)
		}
		send([]object{{"index": 0, "delta": object{"role": "assistant", "content": "fixture"}, "finish_reason": "stop"}}, nil)
		send([]object{}, usage)
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer server.Close()
	settings := filepath.Join(folder, ".pi", "agent")
	if err := os.MkdirAll(settings, 0700); err != nil {
		t.Fatal(err)
	}
	config := object{"providers": object{"fewpeers-test": object{"api": "openai-completions",
		"baseUrl": server.URL + "/v1", "apiKey": "local-only", "models": []object{{"id": "fixture-model"}}}}}
	raw, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(settings, "models.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(settings, "settings.json"), []byte(`{"retry":{"enabled":false}}`), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	req := agent.Request{Target: agent.Target{Route: "pi", Model: "fewpeers-test/fixture-model"},
		Folder: folder, Messages: []agent.Message{{Role: "user", Content: "fixture"}}}
	var reply strings.Builder
	got, err := manager.Run(ctx, req, func(progress agent.Progress) { reply.WriteString(progress.Delta) })
	if err != nil || reply.String() != "fixture" {
		t.Fatalf("fixture reply bytes=%d err=%v", reply.Len(), err)
	}
	if got.NativeModel != req.Target.Model || got.Model != "fewpeers-test/fixture-actual" {
		t.Fatalf("confused Pi selector and service model: %q / %q", got.NativeModel, got.Model)
	}
	return got
}
