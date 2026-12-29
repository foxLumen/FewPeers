package agents

import (
	"context"
	"encoding/json"
	"errors"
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

// Exercise the installed Pi process, including its own session persistence.
// It gets a temporary HOME and a single synthetic provider bound to loopback.
func TestPiLocalRoundTrip(t *testing.T) {
	if os.Getenv("FEWPEERS_CHECK_INSTALLED") != "1" {
		t.Skip("optional local Pi integration")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m := New(dir)
	if !m.Available("pi") {
		t.Skip("not installed")
	}
	m.home = dir
	var count atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		payload, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err != nil || r.URL.Path != "/v1/chat/completions" || !strings.Contains(string(payload), "fixture-model") {
			t.Errorf("wrong transport")
			w.WriteHeader(400)
			return
		}
		turn := count.Add(1)
		if turn == 2 && (!strings.Contains(string(payload), "hello-one") || !strings.Contains(string(payload), "first-reply")) {
			t.Error("Pi lost its native conversation on restart")
		}
		answer := "first-reply"
		if turn == 2 {
			answer = "second-reply"
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, `data: {"id":"fixture","model":"fixture-model","created":1,"object":"chat.completion.chunk","choices":[{"index":0,"delta":{"role":"assistant","content":%q},"finish_reason":null}]}

data: {"id":"fixture","model":"fixture-model","created":1,"object":"chat.completion.chunk","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}

data: [DONE]

`, answer)
	}))
	defer server.Close()
	settings := filepath.Join(dir, ".pi", "agent")
	if err = os.MkdirAll(settings, 0700); err != nil {
		t.Fatal(err)
	}
	config, err := json.Marshal(object{"providers": object{"fewpeers-test": object{"api": "openai-completions", "baseUrl": server.URL + "/v1", "apiKey": "local-only", "models": []object{{"id": "fixture-model"}}}}})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(settings, "models.json"), config, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(settings, "settings.json"), []byte(`{"defaultProvider":"fewpeers-test","defaultModel":"fixture-model","retry":{"enabled":false}}`), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 22*time.Second)
	defer cancel()
	q := agent.Request{Target: agent.Target{Route: "pi", Model: "fewpeers-test/fixture-model"}, Folder: dir}
	var first agent.Session
	for index, question := range []string{"hello-one", "hello-two"} {
		var output strings.Builder
		q.Messages = []agent.Message{{Role: "user", Content: question}}
		result, err := m.Run(ctx, q, func(ev agent.Progress) { output.WriteString(ev.Delta) })
		if err != nil || result.NativeID == "" || q.NativeID != "" && result.NativeID != q.NativeID || output.String() != []string{"first-reply", "second-reply"}[index] {
			t.Fatalf("turn %d, loopback calls %d, %d bytes of reply, error %v", index+1, count.Load(), output.Len(), err)
		}
		q.NativeID = result.NativeID
		if result.NativeVersion == "" {
			t.Error("Pi checkpoint missing")
		}
		q.NativeVersion = result.NativeVersion
		items, _, err := m.List(ctx, "pi", dir)
		if err != nil || len(items) != 1 || items[0].NativeID != result.NativeID || items[0].Version != result.NativeVersion || items[0].Target.Model != q.Target.Model {
			t.Fatalf("Pi history list, turn %d, %d items, error %v", index+1, len(items), err)
		}
		view, err := m.Read(ctx, items[0], dir)
		if err != nil || !strings.Contains(view.Preview, question) || !strings.Contains(view.Preview, output.String()) {
			t.Fatalf("Pi preview, turn %d, error %v", index+1, err)
		}
		if index == 0 {
			first = items[0]
		}
	}
	q.NativeVersion = first.Version
	if _, err := m.Run(ctx, q, func(agent.Progress) {}); !errors.Is(err, errConflict) {
		t.Fatalf("stale Pi write was not rejected: %v", err)
	}
	if count.Load() != 2 {
		t.Fatal("unexpected retry", count.Load())
	}
}
