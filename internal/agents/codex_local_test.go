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
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"fewpeers/internal/agent"
)

// Test only the app-server wire protocol, below the login gate. The real app
// requires a ChatGPT login (separately exercised by TestInstalled). This client
// is confined to a synthetic HOME, a local API fixture and no remote network.
func TestCodexLocal(t *testing.T) {
	if os.Getenv("FEWPEERS_CHECK_INSTALLED") != "1" {
		t.Skip("local app-server integration")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cli := New(dir).paths["codex"]
	if cli == "" {
		t.Skip("not installed")
	}
	profile, cwd := filepath.Join(dir, ".codex"), filepath.Join(dir, "work")
	for _, p := range []string{profile, cwd} {
		if err := os.Mkdir(p, 0700); err != nil {
			t.Fatal(err)
		}
	}
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Upgrade") != "" {
			w.WriteHeader(http.StatusUpgradeRequired)
			return
		}
		if r.Method != "POST" || r.URL.Path != "/v1/responses" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		raw, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
		if err != nil || r.Header.Get("Authorization") != "Bearer local-fixture-only" {
			t.Error("unexpected local request")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		n := calls.Add(1)
		if !strings.Contains(string(raw), fmt.Sprintf("fixture-question-%d", n)) || (n == 2 && !strings.Contains(string(raw), "fixture-answer-1")) {
			t.Error("wrong question or missing history")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		send := func(event object) {
			encoded, _ := json.Marshal(event)
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event["type"], encoded)
		}
		id := fmt.Sprintf("resp_fixture_%d", n)
		send(object{"type": "response.created", "response": object{"id": id, "status": "in_progress", "output": []object{}}})
		var output []object
		for index, phase := range []string{"commentary", "final_answer"} {
			item := fmt.Sprintf("msg_fixture_%d_%d", n, index)
			reply := fmt.Sprintf("fixture-answer-%d", n)
			if phase == "commentary" {
				reply = "fixture-progress"
			}
			message := object{"id": item, "type": "message", "role": "assistant", "phase": phase, "status": "in_progress", "content": []object{}}
			send(object{"type": "response.output_item.added", "output_index": index, "item": message})
			send(object{"type": "response.output_text.delta", "item_id": item, "output_index": index, "content_index": 0, "delta": reply})
			message["status"] = "completed"
			message["content"] = []object{{"type": "output_text", "text": reply, "annotations": []object{}}}
			send(object{"type": "response.output_item.done", "output_index": index, "item": message})
			output = append(output, message)
		}
		send(object{"type": "response.completed", "response": object{"id": id, "status": "completed", "output": output, "usage": object{"input_tokens": 10, "output_tokens": 4, "total_tokens": 14}}})
	}))
	defer server.Close()
	config := fmt.Sprintf("openai_base_url = %q\ncli_auth_credentials_store = \"file\"\ncheck_for_update_on_startup = false\n", server.URL+"/v1")
	if err = os.WriteFile(filepath.Join(profile, "config.toml"), []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(profile, "auth.json"), []byte(`{"OPENAI_API_KEY":"local-fixture-only"}`), 0600); err != nil {
		t.Fatal(err)
	}

	var prior, first agent.Result
	for n := 1; n <= 2; n++ {
		q := agent.Request{Target: agent.Target{Route: "codex"}, Folder: cwd, NativeID: prior.NativeID, NativeVersion: prior.NativeVersion,
			Messages: []agent.Message{{Role: "user", Content: fmt.Sprintf("fixture-question-%d", n)}}}
		if n == 1 {
			q.Files = []agent.Material{{Name: "sample.png", Kind: "image", Image: "data:image/png;base64," + samplePNG}}
		}
		p := localCodexProcess(t, cli, dir, profile, cwd)
		var output, actions strings.Builder
		got, err := p.runCodex(q, func(progress agent.Progress) {
			output.WriteString(progress.Delta)
			actions.WriteString(progress.Action)
		})
		p.close()
		if err != nil {
			t.Fatalf("turn %d (%d fixture calls): %v", n, calls.Load(), err)
		}
		if strings.Count(actions.String(), "fixture-progress") != 1 {
			t.Fatalf("turn %d: progress not separated", n)
		}
		if got.NativeID == "" || got.NativeVersion == "" || got.NativeVersion == prior.NativeVersion || (n == 2 && got.NativeID != prior.NativeID) || output.String() != fmt.Sprintf("fixture-answer-%d", n) {
			t.Fatalf("turn %d: missing continuation or incorrect visible reply", n)
		}
		if n == 1 {
			first = got
		}
		prior = got
	}

	// Reopen history from a fresh process and detect another client's newer turn.
	p := localCodexProcess(t, cli, dir, profile, cwd)
	defer p.close()
	list, _, err := p.listCodex(cwd)
	if err != nil || len(list) != 1 || list[0].NativeID != prior.NativeID {
		t.Fatalf("expected one thread in isolated folder, got %d (%v)", len(list), err)
	}
	item, err := p.readCodex(list[0], cwd)
	if err != nil || item.Version != prior.NativeVersion || !strings.Contains(item.Preview, "fixture-question-1") || !strings.Contains(item.Preview, "fixture-answer-2") {
		t.Fatalf("unexpected history (%v)", err)
	}
	if len(item.Messages) != 4 || len(item.Details) != 3 || strings.Contains(item.Preview, "fixture-progress") ||
		!strings.Contains(strings.Join(item.Details[1].Steps, ""), "fixture-progress") {
		t.Fatalf("wrong phase or image grouping after reopening: %d messages %d details", len(item.Messages), len(item.Details))
	}
	if len(item.Details[0].Pictures) != 1 || item.Details[0].Pictures[0].Image != "data:image/png;base64,"+samplePNG || strings.Contains(item.Preview, samplePNG) {
		t.Fatal("lost or quoted the original image")
	}
	stale := agent.Request{Target: list[0].Target, Folder: cwd, NativeID: first.NativeID, NativeVersion: first.NativeVersion,
		Messages: []agent.Message{{Role: "user", Content: "must never be sent"}}}
	if _, err = p.runCodex(stale, func(agent.Progress) {}); err != errConflict {
		t.Fatalf("expected version conflict (%v)", err)
	}
	if calls.Load() != 2 {
		t.Fatal("duplicate or missing local inference")
	}
	t.Log("three app-server processes, two loopback replies with public progress, reloaded photo history and blocked stale version")
}

func localCodexProcess(t *testing.T, cli, dir, profile, cwd string) *peerProcess {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	t.Cleanup(cancel)
	// If this system lacks sandbox-exec, fail the opt-in test before any prompt.
	policy := `(version 1) (allow default) (deny network-outbound) (allow network-outbound (remote ip "localhost:*"))`
	cmd := exec.CommandContext(ctx, "/usr/bin/sandbox-exec", "-p", policy, cli, "app-server")
	cmd.Dir = cwd
	configureProcess(cmd)
	cmd.Env = []string{"PATH=/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin", "HOME=" + dir, "CODEX_HOME=" + profile, "TMPDIR=" + dir, "LANG=en_US.UTF-8", "NO_COLOR=1"}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	// This isolated protocol fixture has a synthetic identity. Use the
	// same pre-send identity check as subscriptions without a real login.
	login := identify("codex", "loopback", "", "")
	p := &peerProcess{cmd: cmd, ctx: ctx, in: stdin, login: login,
		recheck: func() (loginIdentity, error) { return login, nil }}
	p.setOutput(stdout)
	if _, err = p.call("initialize", object{"clientInfo": nativeClientInfo(), "capabilities": object{"experimentalApi": true}}, nil); err != nil {
		p.close()
		t.Fatal("local handshake", err)
	}
	if err = p.send(object{"jsonrpc": "2.0", "method": "initialized"}); err != nil {
		p.close()
		t.Fatal(err)
	}
	return p
}

// Exercise the same server build used by the desktop, below the login gate.
// There is no inherited account or remote network in this local integration.
func TestCodexIsolatedToolsLocal(t *testing.T) {
	if os.Getenv("FEWPEERS_CHECK_INSTALLED") != "1" {
		t.Skip("optional app-server tool integration")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cli := New(dir).paths["codex"]
	if cli == "" {
		t.Skip("not installed")
	}
	profile, cwd := filepath.Join(dir, ".codex"), filepath.Join(dir, "work")
	for _, folder := range []string{profile, cwd} {
		if err := os.Mkdir(folder, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(cwd, "AGENTS.md"), []byte("fixture-unselected-instructions"), 0600); err != nil {
		t.Fatal(err)
	}
	var count atomic.Int32
	var selected atomic.Pointer[agent.Target]
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/v1/responses" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
		if err != nil || r.Header.Get("Authorization") != "Bearer local-fixture-only" || !strings.Contains(string(body), "fixture-write") {
			t.Error("invalid local request")
			w.WriteHeader(400)
			return
		}
		var request object
		target := selected.Load()
		if target == nil || json.Unmarshal(body, &request) != nil || request["model"] != target.Model ||
			str(obj(request["reasoning"])["effort"]) != target.Effort ||
			target.ServiceTier != "" && request["service_tier"] != target.ServiceTier {
			if target == nil {
				t.Error("unexpected model request")
			} else {
				t.Errorf("unexpected options: same model=%t, effort requested=%q actual=%q, tier requested=%q actual=%q", request["model"] == target.Model,
					target.Effort, str(obj(request["reasoning"])["effort"]), target.ServiceTier, str(request["service_tier"]))
			}
		}
		if strings.Contains(string(body), "fixture-unselected-instructions") {
			t.Error("read instructions outside FewPeers' tool boundary")
		}
		n := count.Add(1)
		if n == 1 && (!strings.Contains(string(body), "fewpeers_write_file") || strings.Contains(string(body), "shell_command")) {
			t.Error("unexpected tool set")
		}
		if n == 2 && !strings.Contains(string(body), "文件已写入") {
			t.Error("missing write receipt")
		}
		if n > 2 {
			t.Error("unexpected request")
			w.WriteHeader(400)
			return
		}
		sendCodexFixture(w, n, n == 1)
	}))
	defer server.Close()
	config := fmt.Sprintf("openai_base_url = %q\ncli_auth_credentials_store = \"file\"\ncheck_for_update_on_startup = false\n", server.URL+"/v1")
	if err = os.WriteFile(filepath.Join(profile, "config.toml"), []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(profile, "auth.json"), []byte(`{"OPENAI_API_KEY":"local-fixture-only"}`), 0600); err != nil {
		t.Fatal(err)
	}
	peer := localCodexProcess(t, cli, dir, profile, cwd)
	defer peer.close()
	models, err := peer.codexModels()
	if err != nil {
		t.Fatal("local model catalog", err)
	}
	target := agent.Target{Route: "codex"}
	for _, model := range models {
		if !slices.Contains(model.Efforts, "high") {
			continue
		}
		target.Model, target.Effort, target.ServiceTier = model.ID, "high", model.FastTier
		if target.ServiceTier != "" {
			break
		}
	}
	if target.Model == "" {
		t.Fatal("no high reasoning effort in synthetic account catalog")
	}
	selected.Store(&target)
	t.Log("checking installed model and reasoning, with fast mode:", target.ServiceTier != "")
	approvals := 0
	req := agent.Request{Target: target, Folder: cwd, Permission: "ask", Messages: []agent.Message{{Role: "user", Content: "fixture-write"}}}
	req.Approve = func(_ context.Context, approval agent.Approval) bool {
		approvals++
		return strings.Contains(approval.Detail, "work.md") && strings.Contains(approval.Detail, "fixture-contents")
	}
	var output strings.Builder
	result, err := peer.runCodex(req, func(update agent.Progress) { output.WriteString(update.Delta) })
	if err != nil || result.NativeID != "" || result.NativeVersion != "" || approvals != 1 || count.Load() != 2 || output.String() != "fixture-answer" {
		t.Fatalf("tool flow: error=%v, approvals=%d requests=%d output=%d", err, approvals, count.Load(), output.Len())
	}
	if raw, err := os.ReadFile(filepath.Join(cwd, "work.md")); err != nil || string(raw) != "fixture-contents" {
		t.Fatal("workspace write missing")
	}
	if result.Metrics.Requests != 2 || result.InputTokens != 20 || result.OutputTokens != 8 || result.Metrics.CacheRead == nil || *result.Metrics.CacheRead != 6 {
		t.Fatalf("usage: requests=%d in=%d out=%d cacheReported=%v", result.Metrics.Requests, result.InputTokens, result.OutputTokens, result.Metrics.CacheRead != nil)
	}
	t.Log("isolated Codex, approved one workspace write and reconciled two local responses")
}

func sendCodexFixture(w http.ResponseWriter, n int32, tool bool) {
	w.Header().Set("Content-Type", "text/event-stream")
	send := func(event object) {
		encoded, _ := json.Marshal(event)
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event["type"], encoded)
	}
	id := fmt.Sprintf("resp_local_%d", n)
	send(object{"type": "response.created", "response": object{"id": id, "status": "in_progress", "output": []object{}}})
	var item object
	if tool {
		item = object{"type": "function_call", "id": "fc_local", "call_id": "call_local", "name": "fewpeers_write_file", "arguments": "", "status": "in_progress"}
		send(object{"type": "response.output_item.added", "output_index": 0, "item": item})
		item["arguments"] = `{"root":1,"path":"work.md","text":"fixture-contents"}`
		send(object{"type": "response.function_call_arguments.delta", "item_id": "fc_local", "output_index": 0, "delta": item["arguments"]})
	} else {
		item = object{"type": "message", "id": "msg_local", "role": "assistant", "status": "in_progress", "content": []object{}}
		send(object{"type": "response.output_item.added", "output_index": 0, "item": item})
		send(object{"type": "response.output_text.delta", "item_id": "msg_local", "output_index": 0, "content_index": 0, "delta": "fixture-answer"})
		item["content"] = []object{{"type": "output_text", "text": "fixture-answer", "annotations": []object{}}}
	}
	item["status"] = "completed"
	send(object{"type": "response.output_item.done", "output_index": 0, "item": item})
	send(object{"type": "response.completed", "response": object{"id": id, "status": "completed", "output": []object{item},
		"usage": object{"input_tokens": 10, "input_tokens_details": object{"cached_tokens": 3}, "output_tokens": 4, "total_tokens": 14}}})
}
