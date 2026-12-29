package main

import (
	"context"
	"encoding/json"
	"fewpeers/internal/agent"
	"fewpeers/internal/workbench"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type localHistory struct {
	recorder
	version string
}

func (h *localHistory) List(_ context.Context, route, folder string) ([]agent.Session, bool, error) {
	return []agent.Session{
		{Title: "最近", Target: agent.Target{Route: route}, NativeID: "synthetic-external-live", Updated: time.Now().Add(-2 * 24 * time.Hour).UnixMilli()},
		{Title: "上周", Target: agent.Target{Route: route}, NativeID: "synthetic-external-older", Updated: time.Now().Add(-8 * 24 * time.Hour).UnixMilli()},
		{Title: "未知", Target: agent.Target{Route: route}, NativeID: "synthetic-external-no-time"},
	}, false, nil
}
func (h *localHistory) Read(ctx context.Context, item agent.Session, folder string) (agent.Session, error) {
	if item.Target.Route == "codex" {
		item.Target.LoginID = workID
	}
	item.Version = fixtureNativeVersion(item.Target.Route, h.version)
	item.Preview = "用户可见内容"
	return item, nil
}
func TestHistoryPerWorkspaceAndVersion(t *testing.T) {
	b, _, _ := newTestBridge(t)
	fixture := &localHistory{version: "one"}
	b.local = fixture
	p := b.store.State().Projects[0]
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	w, err := b.store.SaveWorkspace(p.ID, workbench.Workspace{Name: "另一分支", Folder: root})
	if err != nil {
		t.Fatal(err)
	}
	listing := func(ws, route string, days int) []any {
		return invoke(t, b, "history.list", data{"projectID": p.ID, "workspaceID": ws, "route": route, "days": days})["items"].([]any)
	}
	selected := listing(w.ID, "codex", 3)
	if len(selected) != 1 {
		t.Fatalf("wrong recent range: %d", len(selected))
	}
	if len(listing("", "codex", 1)) != 0 || len(listing("", "codex", 0)) != 3 {
		t.Fatal("history period")
	}
	listing(w.ID, "pi", 7)
	key := selected[0].(data)["key"]
	p1 := data{"key": key, "projectID": p.ID, "workspaceID": w.ID}
	other, _ := json.Marshal(data{"key": key, "projectID": p.ID})
	if _, err = b.dispatch("history.preview", other); err == nil {
		t.Fatal("accepted different scope")
	}
	invoke(t, b, "history.preview", p1)
	fixture.version = "two"
	payload, _ := json.Marshal(p1)
	if _, err = b.dispatch("history.open", payload); err == nil || len(b.store.State().Chats) != 0 {
		t.Fatal("stale version")
	}
	invoke(t, b, "history.preview", p1)
	opened := invoke(t, b, "history.open", p1)
	st := b.store.State()
	if len(st.Chats) != 1 || st.Chats[0].WorkspaceID != w.ID || st.Chats[0].ID != opened["id"] {
		t.Fatal("history scope")
	}
	recent := listing(w.ID, "codex", 3)
	if recent[0].(data)["chatID"] != opened["id"] {
		t.Fatal("already imported session not identified")
	}
	surf, _ := json.Marshal(invoke(t, b, "snapshot", data{}))
	if strings.Contains(string(surf), "synthetic-external-") {
		t.Fatal("leaked thread")
	}
}
func TestHistoryChecksOriginalFolder(t *testing.T) {
	b, _, _ := newTestBridge(t)
	p := b.store.State().Projects[0]
	p.Folder = t.TempDir()
	p, err := b.store.SaveProject(p)
	if err != nil {
		t.Fatal(err)
	}
	item := invoke(t, b, "history.list", data{"projectID": p.ID, "route": "codex"})["items"].([]any)[0].(data)
	p.Folder = t.TempDir()
	if _, err = b.store.SaveProject(p); err != nil {
		t.Fatal(err)
	}
	args, _ := json.Marshal(data{"projectID": p.ID, "key": item["key"]})
	if _, err = b.dispatch("history.preview", args); err == nil {
		t.Fatal("moved folder was trusted")
	}
}

func TestGlobalHistoryKeepsActivePreviewUnderPressure(t *testing.T) {
	now := time.Now()
	p := picker{items: map[string]choice{
		"preview": {created: now.Add(-time.Minute), previewed: true},
		"newer":   {created: now},
		"expired": {created: now.Add(-time.Hour), previewed: true},
	}}
	p.prune(maxChoices - 1)
	if !p.items["preview"].previewed || len(p.items) != 1 {
		t.Fatalf("wrong handles retained: %v", p.items)
	}
}

type shortHistory struct{ recorder }

func (*shortHistory) List(context.Context, string, string) ([]agent.Session, bool, error) {
	return nil, true, nil
}
func TestHistoryEvenEmptyPageReportsLimit(t *testing.T) {
	b, _, _ := newTestBridge(t)
	b.local = &shortHistory{}
	result := invoke(t, b, "history.list", data{"projectID": b.store.State().Projects[0].ID, "route": "codex"})
	if result["limited"] != true || len(result["items"].([]any)) != 0 {
		t.Fatal("lost partial coverage on empty page")
	}
}
