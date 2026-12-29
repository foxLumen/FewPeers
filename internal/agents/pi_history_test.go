package agents

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"fewpeers/internal/agent"
)

func fixturePiPath(home, folder, id string) string {
	dir := "--" + strings.NewReplacer("/", "-", "\\", "-", ":", "-").Replace(strings.TrimPrefix(folder, "/")) + "--"
	return filepath.Join(home, ".pi", "agent", "sessions", dir, "2026-01-01T01-02-03-000Z_"+id+".jsonl")
}

func writePiSession(path, folder, id, leaf string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	file, err := os.Create(path)
	if err != nil {
		return err
	}
	defer file.Close()
	rows := []object{
		{"type": "session", "version": 3, "id": id, "cwd": folder},
		{"type": "model_change", "id": "model", "parentId": nil, "provider": "a", "modelId": "test-model"},
		{"type": "message", "id": "user", "parentId": "model", "message": object{"role": "user", "content": "visible question"}},
		{"type": "message", "id": "other", "parentId": "user", "message": object{"role": "assistant", "content": []object{{"type": "text", "text": "abandoned answer"}}}},
		{"type": "message", "id": "tool", "parentId": "user", "message": object{"role": "toolResult", "content": "tool data"}},
		{"type": "message", "id": leaf, "parentId": "tool", "message": object{"role": "assistant", "provider": "a", "model": "test-model", "stopReason": "stop",
			"content": []object{{"type": "thinking", "thinking": "invisible"}, {"type": "text", "text": "visible answer"}}}},
	}
	enc := json.NewEncoder(file)
	for _, row := range rows {
		if err := enc.Encode(row); err != nil {
			return err
		}
	}
	return file.Sync()
}

func appendPiFixtureTurn(path string) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return err
	}
	defer file.Close()
	rows := []object{
		{"type": "message", "id": "followup", "parentId": "step-1", "message": object{"role": "user", "content": "新问题"}},
		{"type": "message", "id": "step-2", "parentId": "followup", "message": object{
			"role": "assistant", "provider": "a", "model": "test-model", "stopReason": "stop", "content": "流式回答",
		}},
	}
	enc := json.NewEncoder(file)
	for _, row := range rows {
		if err := enc.Encode(row); err != nil {
			return err
		}
	}
	return file.Sync()
}

func piFixtureVersion(t *testing.T, manager *Manager, req agent.Request) string {
	t.Helper()
	item, err := manager.Read(t.Context(), agent.Session{Target: agent.Target{Route: "pi"}, NativeID: req.NativeID}, req.Folder)
	if err != nil || !agent.ValidNativeCheckpoint("pi", item.Version) {
		t.Fatalf("fixture has no current Pi checkpoint: %v", err)
	}
	return item.Version
}

func TestPiScopedHistory(t *testing.T) {
	manager, req := fixture(t, "pi", "")
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	list, _, err := manager.List(ctx, "pi", req.Folder)
	if err != nil || len(list) != 0 {
		t.Fatalf("empty session folder: %v", err)
	}
	path := fixturePiPath(manager.home, req.Folder, "session-test")
	if err := writePiSession(path, req.Folder, "session-test", "step-1"); err != nil {
		t.Fatal(err)
	}
	// Directory keys can collide. The actual header cwd must also match.
	if err := writePiSession(fixturePiPath(manager.home, req.Folder, "wrong"), manager.home, "wrong", "step"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path, fixturePiPath(manager.home, req.Folder, "link")); err != nil {
		t.Fatal(err)
	}
	unrelated := fixturePiPath(manager.home, req.Folder, "foreign-format")
	if err := os.WriteFile(unrelated, []byte("{\"type\":\"notes\"}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	list, limited, err := manager.List(ctx, "pi", req.Folder)
	if err != nil || limited || len(list) != 1 || list[0].NativeID != "session-test" || list[0].Target.Model != "a/test-model" || list[0].Updated == 0 || list[0].Preview != "" {
		t.Fatalf("wrong Pi listing: %+v, limited=%v, err=%v", list, limited, err)
	}
	item, err := manager.Read(ctx, list[0], req.Folder)
	if err != nil || item.Version == "step-1" || agent.NativeCheckpointID(item.Version) != "step-1" ||
		!strings.Contains(item.Preview, "visible answer") || !strings.Contains(item.Preview, "visible question") ||
		strings.Contains(item.Preview, "abandoned") || strings.Contains(item.Preview, "invisible") || strings.Contains(item.Preview, "tool data") {
		t.Fatalf("wrong preview: %+v %v", item, err)
	}
	if err := writePiSession(path, req.Folder, "session-test", "step-2"); err != nil {
		t.Fatal(err)
	}
	req.Target, req.NativeID, req.NativeVersion = item.Target, item.NativeID, item.Version
	if _, err := manager.Run(ctx, req, func(agent.Progress) {}); err != errConflict {
		t.Fatal("wanted stale writer conflict", err)
	}
	assertNoPrompt(t, req)
}

func TestPiHistoryReportsSessionEntryLimit(t *testing.T) {
	manager, req := fixture(t, "pi", "")
	const id = "long-session"
	path := fixturePiPath(manager.home, req.Folder, id)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	var rows bytes.Buffer
	encoder := json.NewEncoder(&rows)
	if err := encoder.Encode(object{"type": "session", "version": 3, "id": id, "cwd": req.Folder}); err != nil {
		t.Fatal(err)
	}
	if err := encoder.Encode(object{"type": "message", "id": "question", "message": object{"role": "user", "content": "searchable title"}}); err != nil {
		t.Fatal(err)
	}
	for i := 1; i < 50000; i++ {
		if err := encoder.Encode(object{"type": "session_info", "id": strconv.Itoa(i), "parentId": "question"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(path, rows.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	items, limited, err := manager.List(t.Context(), "pi", req.Folder)
	if err != nil || limited || len(items) != 1 || items[0].Title != "searchable title" {
		t.Fatalf("valid session at the entry limit: count=%d, limited=%v, err=%v", len(items), limited, err)
	}
	if err := encoder.Encode(object{"type": "session_info", "id": "over-limit", "parentId": "question", "name": "new searchable title"}); err != nil {
		t.Fatal(err)
	}
	if rows.Len() >= maxPiSessionBytes {
		t.Fatal("fixture would exceed the byte limit")
	}
	if err := os.WriteFile(path, rows.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	items, limited, err = manager.List(t.Context(), "pi", req.Folder)
	if err != nil || !limited || len(items) != 0 {
		t.Fatalf("expected partial coverage above the entry limit: count=%d, limited=%v, err=%v", len(items), limited, err)
	}
}

func TestPiHistoryReportsUnreadableSession(t *testing.T) {
	manager, req := fixture(t, "pi", "")
	path := fixturePiPath(manager.home, req.Folder, "unreadable")
	if err := writePiSession(path, req.Folder, "unreadable", "step"); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	if file, err := os.Open(path); err == nil {
		file.Close()
		t.Skip("the test process can read a session without read permissions")
	} else if !errors.Is(err, os.ErrPermission) {
		t.Fatalf("fixture did not deny access: %v", err)
	}
	if err := writePiSession(fixturePiPath(manager.home, req.Folder, "available"), req.Folder, "available", "step"); err != nil {
		t.Fatal(err)
	}
	items, limited, err := manager.List(t.Context(), "pi", req.Folder)
	if err != nil || !limited || len(items) != 1 || items[0].NativeID != "available" {
		t.Fatalf("expected partial coverage and the available title: count=%d, limited=%v, err=%v", len(items), limited, err)
	}
}

func TestPiHistoryDecodePreservesReadError(t *testing.T) {
	folder := t.TempDir()
	header, err := json.Marshal(object{"type": "session", "version": 3, "id": "fixture", "cwd": folder})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, prefix string }{
		{"header", `{"type":"session"`},
		{"entry", string(header) + "\n" + `{"type":"message"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reader := io.MultiReader(strings.NewReader(tc.prefix), iotest.ErrReader(io.ErrUnexpectedEOF))
			_, err := decodePiSession(t.Context(), reader, folder, "time_fixture.jsonl", "", false)
			if !errors.Is(err, io.ErrUnexpectedEOF) {
				t.Fatalf("expected the underlying read error, got %v", err)
			}
		})
	}
}

func TestPiHistoryDoesNotFollowLinksOrPartialIDs(t *testing.T) {
	manager, req := fixture(t, "pi", "")
	path := fixturePiPath(manager.home, req.Folder, "session-test")
	if err := writePiSession(path, req.Folder, "session-test", "step-1"); err != nil {
		t.Fatal(err)
	}
	req.NativeID = "session-test"
	req.NativeVersion = piFixtureVersion(t, manager, req)
	req.NativeID = "session"
	if _, err := manager.Run(t.Context(), req, func(agent.Progress) {}); err == nil {
		t.Error("session prefix matched")
	}
	req.NativeID = "session-test"
	if err := os.Rename(path, path+".backup"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path+".backup", path); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Run(t.Context(), req, func(agent.Progress) {}); err == nil {
		t.Error("followed a session symlink")
	}
	assertNoPrompt(t, req)
}
