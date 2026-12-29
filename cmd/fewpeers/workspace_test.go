package main

import (
	"context"
	"encoding/json"
	"fewpeers/internal/agent"
	"fewpeers/internal/workbench"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type modelRecorder struct {
	recorder
	got agent.Request
}

func (m *modelRecorder) Catalog(ctx context.Context, t agent.Target, folder string) (agent.Catalog, error) {
	return agent.Catalog{Models: []agent.ModelInfo{{ID: "real-name", Name: "实际型号", FastTier: "priority", Efforts: []string{"high"}}}}, nil
}
func (m *modelRecorder) FilterCatalog(ctx context.Context, t agent.Target, c agent.Catalog) (agent.Catalog, error) {
	c.Models[0].Name = "已限定"
	return c, nil
}
func (m *modelRecorder) Run(_ context.Context, q agent.Request, _ func(agent.Progress)) (agent.Result, error) {
	m.got = q
	return agent.Result{}, nil
}
func TestBridgeWorkspaceManagementAndTerms(t *testing.T) {
	b, _, _ := newTestBridge(t)
	root, _ := filepath.EvalSymlinks(t.TempDir())
	extra, _ := filepath.EvalSymlinks(t.TempDir())
	p := invoke(t, b, "project.save", data{"name": "拜访", "folder": root, "related": []string{extra}})["id"].(string)
	folder, _ := filepath.EvalSymlinks(t.TempDir())
	w := invoke(t, b, "workspace.save", data{"projectID": p, "name": "版本", "folder": folder})["id"].(string)
	invoke(t, b, "preferences.save", data{"permission": "auto", "answerLimit": 4, "reviewLimit": 1, "historyDays": 1})
	invoke(t, b, "models.save", data{"target": agent.Target{Route: "codex", Model: "ordinary"}, "projectID": p, "workspaceID": w, "visible": []string{"ordinary"}})
	if st := b.store.State(); len(st.ModelRules) != 1 || st.Preferences.Permission != "auto" {
		t.Fatal("preferences missing")
	}
	item := invoke(t, b, "chat.send", workbench.Send{ProjectID: p, WorkspaceID: w, Targets: []agent.Target{{Route: "codex"}}, Prompt: "核对"})
	b.service.Wait()
	invoke(t, b, "chat.move", data{"id": item["id"], "projectID": p})
	if b.store.State().Chats[0].WorkspaceID != "" {
		t.Fatal("move failed")
	}
	invoke(t, b, "workspace.edit", data{"projectID": p, "id": w, "action": "archive"})
	invoke(t, b, "project.edit", data{"projectID": p, "action": "archive"})
}
func TestFileBrowserRespectsScopes(t *testing.T) {
	b, _, _ := newTestBridge(t)
	dir := t.TempDir()
	for _, name := range []string{"欢迎.md", ".env", "auth.json", "do-not-open.key"} {
		os.WriteFile(filepath.Join(dir, name), []byte("内容"), 0600)
	}
	if err := os.Symlink("欢迎.md", filepath.Join(dir, "trick.md")); err != nil {
		t.Fatal(err)
	}
	p := invoke(t, b, "project.save", data{"name": "新目录", "folder": dir})["id"]
	items := invoke(t, b, "files.list", data{"projectID": p})["items"].([]any)
	if len(items) != 1 || items[0].(data)["path"] != "欢迎.md" {
		t.Fatal(items)
	}
	f := invoke(t, b, "files.read", data{"projectID": p, "path": "欢迎.md", "root": 1})
	if f["text"] != "内容" || f["name"] != "欢迎.md" {
		t.Fatal(f)
	}
	for _, invalid := range []string{"auth.json", ".env", "trick.md", "../欢迎.md", "/etc/passwd"} {
		rejectAccount(t, b, "files.read", data{"projectID": p, "root": 1, "path": invalid})
	}
}

type listingHTTP struct{ calls int }

func (l *listingHTTP) RoundTrip(req *http.Request) (*http.Response, error) {
	l.calls++
	if req.Method != "GET" || !strings.HasSuffix(req.URL.Path, "/models") || req.Header.Get("Authorization") != "Bearer ephemeral" {
		return nil, io.ErrUnexpectedEOF
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"data":[{"id":"deepseek-v4-pro"}]}`))}, nil
}
func TestPlatformAndBillingAreIndependent(t *testing.T) {
	wire := &listingHTTP{}
	prev := http.DefaultTransport
	http.DefaultTransport = wire
	defer func() { http.DefaultTransport = prev }()
	b, _, _ := newTestBridge(t)
	m := &modelRecorder{}
	b.local = m
	p := b.store.State().Projects[0].ID
	kind := agent.Target{Route: "codex", Model: "real-name"}
	got := invoke(t, b, "models.list", data{"projectID": p, "target": kind})
	if got["models"].([]any)[0].(data)["fastTier"] != "priority" {
		t.Fatal("fast tier lost")
	}
	target := agent.Target{Route: "deepseek", Executor: "codex", Model: "deepseek-v4-pro"}
	rejectAccount(t, b, "models.list", data{"projectID": p, "target": target})
	invoke(t, b, "key.set", data{"route": "deepseek", "key": "ephemeral"})
	got = invoke(t, b, "models.list", data{"projectID": p, "target": target})
	if wire.calls != 1 || got["models"].([]any)[0].(data)["name"] != "已限定" {
		t.Fatal("did not filter by executor")
	}
	if _, err := b.Run(context.Background(), agent.Request{ProjectID: p, Target: target}, nil); err != nil || m.got.APIKey != "ephemeral" || m.got.Target != target {
		t.Fatal("external API route lost", err)
	}
	if _, err := b.Run(context.Background(), agent.Request{ProjectID: p, Target: kind}, nil); err != nil || m.got.APIKey != "" {
		t.Fatal("subscription received key", err)
	}
	invoke(t, b, "key.set", data{"route": "deepseek", "key": ""})
	if _, err := b.Run(context.Background(), agent.Request{ProjectID: p, Target: target}, nil); err == nil || m.got.Target != kind {
		t.Fatal("silently changed route")
	}
}
func TestExtensionScopeAndMemoryCredentials(t *testing.T) {
	b, _, dir := newTestBridge(t)
	item := invoke(t, b, "extension.save", data{"name": "工具", "kind": "http", "url": "https://example.invalid/mcp"})
	rejectAccount(t, b, "extension.probe", data{"id": item["id"]})
	invoke(t, b, "extension.key", data{"id": item["id"], "key": "only-in-process"})
	state := invoke(t, b, "snapshot", data{})
	raw, _ := json.Marshal(state)
	disk, _ := os.ReadFile(filepath.Join(dir, "workspace.json"))
	if strings.Contains(string(raw)+string(disk), "only-in-process") || state["extensionKeys"].(data)[item["id"].(string)] != true {
		t.Fatal("credential missing or leaked")
	}
	invoke(t, b, "extension.remove", data{"id": item["id"]})
	rejectAccount(t, b, "extension.key", data{"id": item["id"], "key": "only-in-process"})
}

type pipeEvents struct {
	ch chan []byte
	mu sync.Mutex
}

func (out *pipeEvents) Write(data []byte) (int, error) {
	out.mu.Lock()
	defer out.mu.Unlock()
	out.ch <- append([]byte(nil), data...)
	return len(data), nil
}
func (out *pipeEvents) event(t *testing.T) data {
	select {
	case line := <-out.ch:
		var msg data
		if err := json.Unmarshal(line, &msg); err != nil {
			t.Fatal(err)
		}
		return msg["event"].(data)
	case <-time.After(time.Second):
		t.Fatal("missing approval event")
	}
	return nil
}
func TestApprovalDoesNotOutliveOperation(t *testing.T) {
	s, err := workbench.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	out := &pipeEvents{ch: make(chan []byte, 8)}
	b := newBridge(s, &recorder{}, out)
	defer b.close()
	for _, mode := range []string{"allow", "refuse", "cancel"} {
		ctx, cancel := context.WithCancel(b.ctx)
		done := make(chan bool, 1)
		go func() {
			done <- b.approver("chat", "reply")(ctx, agent.Approval{Title: "允许覆盖？", Detail: "清单"})
		}()
		event := out.event(t)
		id := event["approvalID"]
		if event["kind"] != "approval" || event["replyID"] != "reply" || id == nil {
			t.Fatal(event)
		}
		rejectAccount(t, b, "approval.answer", data{"id": "guess", "allow": true})
		if mode == "cancel" {
			cancel()
		} else {
			invoke(t, b, "approval.answer", data{"id": id, "allow": mode == "allow"})
		}
		select {
		case ok := <-done:
			if ok != (mode == "allow") {
				t.Fatal("wrong decision")
			}
		case <-time.After(time.Second):
			t.Fatal("approval never resolved")
		}
		cancel()
		if out.event(t)["kind"] != "approval.closed" {
			t.Fatal("stale UI request")
		}
		rejectAccount(t, b, "approval.answer", data{"id": id, "allow": true})
	}
}

func TestValidateWithoutReplacingAnExistingKey(t *testing.T) {
	wire := &listingHTTP{}
	prev := http.DefaultTransport
	http.DefaultTransport = wire
	defer func() { http.DefaultTransport = prev }()
	b, out, dir := newTestBridge(t)
	invoke(t, b, "key.set", data{"route": "deepseek", "key": "previous"})
	value := invoke(t, b, "account.validate", data{"route": "deepseek", "key": "ephemeral"})
	if len(value["models"].([]any)) != 1 || b.keys.get("deepseek") != "previous" {
		t.Fatal("validation mutated current key")
	}
	rejectAccount(t, b, "account.validate", data{"route": "codex", "key": "ephemeral"})
	rejectAccount(t, b, "account.validate", data{"route": "deepseek", "key": "bad value"})
	if wire.calls != 1 {
		t.Fatal("unsupported credential operation")
	}
	disk, _ := os.ReadFile(filepath.Join(dir, "workspace.json"))
	if strings.Contains(string(disk)+out.String(), "ephemeral") {
		t.Fatal("validation logged credentials")
	}
}

func TestPreferenceChangeDoesNotRevertOtherFields(t *testing.T) {
	b, _, _ := newTestBridge(t)
	invoke(t, b, "preferences.save", data{"permission": "readonly", "discoveryDisabled": true})
	invoke(t, b, "preferences.save", data{"answerLimit": 2})
	invoke(t, b, "preferences.save", data{"reviewLimit": 1, "historyDays": 7})
	pref := b.store.State().Preferences
	if pref.Permission != "readonly" || !pref.DiscoveryDisabled || pref.AnswerLimit != 2 || pref.ReviewLimit != 1 || pref.HistoryDays != 7 {
		t.Fatal("preference lost", pref)
	}
	if _, err := b.dispatch("preferences.save", []byte(`{"permission":"full","reviewLimit":2}`)); err == nil || b.store.State().Preferences != pref {
		t.Fatal("invalid preference changed state")
	}
	invoke(t, b, "preferences.save", data{"discoveryDisabled": false})
	pref.DiscoveryDisabled = false
	if got := b.store.State().Preferences; got != pref {
		t.Fatal("explicit false ignored", got)
	}
}

func TestBoardEditMergesOnlyUncontestedChanges(t *testing.T) {
	b, _, _ := newTestBridge(t)
	project := b.store.State().Projects[0].ID
	original := invoke(t, b, "card.save", data{"title": "初稿", "projectID": project, "stage": "todo", "detail": "材料"})
	id := original["id"]
	update := func(title, stage string) data {
		return data{"id": id, "projectID": project, "title": title, "stage": stage, "detail": "材料", "previous": original}
	}
	invoke(t, b, "card.save", update("初稿", "done"))
	changed := invoke(t, b, "card.save", update("定稿", "todo"))
	if changed["title"] != "定稿" || changed["stage"] != "done" {
		t.Fatal("stale write restored progress", changed)
	}
	for _, conflict := range []data{update("删除标题", "todo"), update("初稿", "review")} {
		raw, _ := json.Marshal(conflict)
		if _, err := b.dispatch("card.save", raw); err == nil {
			t.Fatal("overlapping change accepted")
		}
	}
	moved := invoke(t, b, "card.move", data{"id": id, "stage": "doing", "title": "不能覆盖", "projectID": "outside"})
	if moved["title"] != "定稿" || moved["projectID"] != project || moved["stage"] != "doing" {
		t.Fatal("move changed unrelated fields", moved)
	}
	for _, bad := range []data{{"id": id, "stage": "bad"}, {"id": "missing", "stage": "done"}} {
		raw, _ := json.Marshal(bad)
		if _, err := b.dispatch("card.move", raw); err == nil {
			t.Fatal("invalid move")
		}
	}
}
