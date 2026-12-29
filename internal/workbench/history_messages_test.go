package workbench

import (
	"reflect"
	"testing"

	"fewpeers/internal/agent"
)

func TestHistoryMessagesRemainReadOnly(t *testing.T) {
	dir := t.TempDir()
	store := mustOpen(t, dir)
	project := store.State().Projects[0].ID
	native := agent.Session{NativeID: "test-history", Title: "方案", Target: historyCodex, Version: historyCheckpoint("codex", "first"), Preview: "我\n问题\n\nCodex\n答复"}
	initial, err := store.Import(project, native)
	if err != nil || len(initial.Turns) != 0 {
		t.Fatal("initial snapshot", err)
	}
	native.Messages = []agent.Message{{Role: "user", Content: "问题"}, {Role: "assistant", Content: "答复"}}
	native.Truncated = true
	opened, err := store.Import(project, native)
	if err != nil || opened.ID != initial.ID || !reflect.DeepEqual(opened.Origin.Messages, native.Messages) {
		t.Fatal("reopening the same untouched origin did not restore the roles", err)
	}
	store.Close()
	store = mustOpen(t, dir)
	chat := store.State().Chats[0]
	if len(chat.Turns) != 0 || !chat.Origin.Truncated || !reflect.DeepEqual(chat.Origin.Messages, native.Messages) {
		t.Fatal("reopening from disk lost history or invented usage")
	}
	chat.Turns = append(chat.Turns, Turn{Prompt: "追问", Replies: []Reply{{Target: native.Target}}})
	call, err := buildRequest(&chat, 0, chat.Turns[0].Replies[0], "")
	if err != nil || call.NativeID != native.NativeID || !reflect.DeepEqual(call.Messages, []agent.Message{{Role: "user", Content: "追问"}}) {
		t.Fatal("resume repeated the history", err)
	}
	chat.Turns[0].Replies[0] = Reply{Target: native.Target, Text: "新回复", NativeID: native.NativeID, NativeVersion: historyCheckpoint("codex", "second"), Status: "done", ID: newID()}
	chat.Turns[0].ID = newID()
	chat.Turns[0].At = timestamp()
	if err := store.change(func(st *State) error { st.Chats[0] = chat; return nil }); err != nil {
		t.Fatal(err)
	}
	next := native
	next.Version = historyCheckpoint("codex", "second")
	next.Messages = append(next.Messages, agent.Message{Role: "user", Content: "追问"}, agent.Message{Role: "assistant", Content: "新回复"})
	again, err := store.Import(project, next)
	if err != nil || len(again.Turns) != 1 || len(again.Origin.Messages) != 2 {
		t.Fatal("reopening duplicated local replies", err)
	}
	target, err := store.SaveProject(Project{Name: "其他项目"})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.MoveChat(again.ID, target.ID, "", true); err != nil {
		t.Fatal(err)
	}
	moved := store.State().Chats[0]
	if moved.Origin != nil || moved.Reference == nil || !reflect.DeepEqual(moved.Reference.Messages, native.Messages) || !moved.Reference.Truncated {
		t.Fatal("detached conversation lost the visible transcript")
	}
}

func TestHistoryMessagesRejectInvalidRoles(t *testing.T) {
	store := mustOpen(t, t.TempDir())
	project := store.State().Projects[0].ID
	for _, role := range []string{"system", "tool", "developer", ""} {
		native := agent.Session{NativeID: "test-history", Title: "方案", Target: historyCodex, Version: historyCheckpoint("codex", "first"), Messages: []agent.Message{{Role: role, Content: "不可见"}}}
		if _, err := store.Import(project, native); err == nil {
			t.Fatal("unexpected role persisted", role)
		}
	}
}
