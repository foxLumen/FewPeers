package workbench

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"fewpeers/internal/agent"
)

func TestFinalWriteCanBeSavedWithoutResending(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "workspace")
	moved := filepath.Join(root, "unmounted")
	store := mustOpen(t, dir)
	var calls atomic.Int32
	var last Event
	var active atomic.Bool
	svc := NewService(store, runFunc(func(ctx context.Context, r agent.Request, emit func(agent.Progress)) (agent.Result, error) {
		calls.Add(1)
		emit(agent.Progress{Delta: "已生成的成品"})
		if !active.Swap(true) {
			if err := os.Rename(dir, moved); err != nil {
				t.Error(err)
			}
		}
		return agent.Result{InputTokens: 21}, nil
	}), func(ev Event) {
		if ev.Kind == "reply" {
			last = ev
		}
	})
	ctx := context.Background()
	in := question(store, ds)
	id, err := svc.Start(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	svc.Wait()
	if last.Reply == nil || last.Reply.Status != "unsaved" || !strings.Contains(last.Reply.Error, "未保存") {
		t.Fatalf("failed terminal write was surfaced as success: %+v", last.Reply)
	}
	state := svc.State()
	item := state.Chats[0].Turns[0].Replies[0]
	if item.Status != "unsaved" || item.Text != "已生成的成品" {
		t.Fatal("pending reply disappeared")
	}
	if store.State().Chats[0].Turns[0].Replies[0].Status != "running" {
		t.Fatal("partial write")
	}
	in.ChatID = id
	if _, err = svc.Start(ctx, in); err == nil {
		t.Fatal("continued with unsaved state")
	}
	if err = svc.SavePending(id, item.ID); err == nil {
		t.Fatal("false success before disk became writable")
	}
	if err = os.Rename(moved, dir); err != nil {
		t.Fatal(err)
	}
	if err = svc.SavePending("other", item.ID); err == nil {
		t.Fatal("foreign save")
	}
	if err = svc.SavePending(id, item.ID); err != nil {
		t.Fatal(err)
	}
	if err = svc.SavePending(id, item.ID); err == nil {
		t.Fatal("double save")
	}
	if calls.Load() != 1 {
		t.Fatal("manual save repeated a model request")
	}
	store.Close()
	restored := mustOpen(t, dir).State().Chats[0].Turns[0].Replies[0]
	if restored.Status != "done" || restored.Text != item.Text || restored.InputTokens != 21 {
		t.Fatal(restored)
	}
}

func TestFirstVisibleChunkPersistsBeforeAStall(t *testing.T) {
	store := mustOpen(t, t.TempDir())
	var calls int
	svc := NewService(store, runFunc(func(ctx context.Context, req agent.Request, emit func(agent.Progress)) (agent.Result, error) {
		calls++
		emit(agent.Progress{Action: "搜索资料"})
		emit(agent.Progress{Delta: "首段"})
		// No further progress for the checkpoint cadence to observe.
		next := store.State()
		if !next.recover() {
			t.Error("interruption not recovered")
		}
		r := next.Chats[0].Turns[0].Replies[0]
		if r.Text != "首段" || r.Status != "stopped" || !strings.Contains(r.Error, "未自动重发") {
			t.Errorf("unexpected recoverable checkpoint %q %q %q", r.Status, r.Text, r.Error)
		}
		return agent.Result{}, context.Canceled
	}), nil)
	if _, err := svc.Start(t.Context(), question(store, ds)); err != nil {
		t.Fatal(err)
	}
	svc.Wait()
	if calls != 1 {
		t.Fatal("replayed request")
	}
}
