package workbench

import (
	"encoding/json"
	"errors"
	"fewpeers/internal/agent"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func mustOpen(t *testing.T, dir string) *Store {
	t.Helper()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestWorkspaceAndCardsSurviveRestart(t *testing.T) {
	dir := t.TempDir()
	folder := t.TempDir()
	store := mustOpen(t, dir)
	if _, err := Open(dir); err == nil {
		t.Fatal("second writer obtained lock")
	}
	initial := store.State()
	if len(initial.Projects) != 1 || len(initial.Chats) != 0 {
		t.Fatal("new account must be usable, without fake messages")
	}
	p, err := store.SaveProject(Project{Name: "  调研  ", Folder: folder})
	if err != nil || p.Name != "调研" {
		t.Fatal(p, err)
	}
	if _, err := store.SaveProject(Project{Name: "重复目录", Folder: folder + "/."}); err == nil {
		t.Fatal("duplicate workspace")
	}
	if _, err := store.SaveProject(Project{Name: "  "}); err == nil {
		t.Fatal("empty project")
	}
	if _, err := store.SaveProject(Project{Name: "失效", Folder: folder + "/missing"}); err == nil {
		t.Fatal("missing directory")
	}
	err = store.change(func(s *State) error {
		s.Chats = append(s.Chats, Chat{ID: "chat", ProjectID: p.ID, Title: "用户访谈", Turns: []Turn{}})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	task, err := store.SaveCard(Card{Title: "联系客户", ProjectID: p.ID, ChatID: "chat", Stage: "todo"})
	if err != nil || task.ID == "" {
		t.Fatal(task, err)
	}
	other := initial.Projects[0].ID
	if _, err := store.SaveCard(Card{Title: "跨项目", ProjectID: other, ChatID: "chat", Stage: "todo"}); err == nil {
		t.Fatal("cross project link")
	}
	task.Stage = "done"
	task.Detail = "纪要已发"
	if _, err := store.SaveCard(task); err != nil {
		t.Fatal(err)
	}
	task.Stage = "unknown"
	if _, err := store.SaveCard(task); err == nil {
		t.Fatal("invalid stage")
	}
	task.Stage = "todo"
	task.ProjectID = other
	task.ChatID = ""
	if _, err := store.SaveCard(task); err == nil {
		t.Fatal("changing ownership")
	}
	if err := store.EditChat("chat", "rename", " 用户访谈 2 "); err != nil {
		t.Fatal(err)
	}
	if err := store.EditChat("chat", "pin", ""); err != nil {
		t.Fatal(err)
	}
	store.Close()
	loaded := mustOpen(t, dir)
	snap := loaded.State()
	if len(snap.Cards) != 1 || snap.Cards[0].Stage != "done" || snap.Cards[0].Detail != "纪要已发" || !snap.Chats[0].Pinned || snap.Chats[0].Title != "用户访谈 2" {
		t.Fatalf("bad restart %#v", snap)
	}
	snap.Cards[0].Stage = "bad"
	if loaded.State().Cards[0].Stage == "bad" {
		t.Fatal("mutable state leaked")
	}
	if err := loaded.EditChat("chat", "delete", ""); err != nil {
		t.Fatal(err)
	}
	if len(loaded.State().Chats) > 0 || loaded.State().Cards[0].ChatID != "" {
		t.Fatal("link should have been cleared")
	}
	if err := loaded.DeleteCard(task.ID); err != nil || len(loaded.State().Cards) != 0 {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(dir, "workspace.json"))
	if err != nil || info.Mode().Perm()&0077 != 0 {
		t.Fatal("unsafe state permissions", err)
	}
}

func TestCorruptOrNewerStateNeverOverwritten(t *testing.T) {
	for _, v := range []string{"", "broken", `{"version":40}`, `{"version":1,"projects":[]}`} {
		dir := t.TempDir()
		path := filepath.Join(dir, "workspace.json")
		if err := os.WriteFile(path, []byte(v), 0600); err != nil {
			t.Fatal(err)
		}
		if s, err := Open(dir); err == nil {
			s.Close()
			t.Errorf("should refuse %q", v)
		}
		raw, _ := os.ReadFile(path)
		if string(raw) != v {
			t.Fatal("clobbered existing store")
		}
	}
}

func TestInterruptedTurnIsRetainedAndNotReplayed(t *testing.T) {
	dir := t.TempDir()
	s := mustOpen(t, dir)
	err := s.change(func(s *State) error {
		s.Chats = []Chat{{ID: "active", Title: "报告", ProjectID: s.Projects[0].ID, Turns: []Turn{{ID: "t", Prompt: "问题", Replies: []Reply{
			{ID: "r", Target: ds, Status: "running", Text: "部分结果"},
			{ID: "r2", Target: zai, Status: "done", Text: "完整结果"},
		}}}}}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.EditChat("active", "delete", ""); err == nil {
		t.Fatal("deleted active chat")
	}
	s.Close()
	s = mustOpen(t, dir)
	r := s.State().Chats[0].Turns[0].Replies
	if r[0].Status != "stopped" || r[0].Text != "部分结果" || r[1].Status != "done" {
		t.Fatal(r)
	}
	before := s.State().Revision
	err = s.change(func(s *State) error { s.Projects[0].Name = "corrupt"; return errors.New("cancel") })
	if err == nil || s.State().Revision != before || s.State().Projects[0].Name == "corrupt" {
		t.Fatal("dirty rollback")
	}
	if err := s.EditChat("active", "rename", strings.Repeat("人", 200)); err == nil {
		t.Fatal("unbounded title")
	}
}

func TestInvalidStateIsRejectedBeforeRecovery(t *testing.T) {
	for _, mutate := range []func(*State){
		func(s *State) { s.Default = &agent.Target{Route: "unknown"} },
		func(s *State) { s.Models = map[string]string{"deepseek": "--unsafe"} },
		func(s *State) {
			s.Chats[0].Origin = &agent.Session{Target: ds, NativeID: "wrong", Version: "v1", Title: "名称"}
		},
		func(s *State) { s.Chats[0].Turns[0].Replies[0].Target = agent.Target{Route: "unknown"} },
		func(s *State) { s.Chats[0].Turns[0].Replies[1].Text = "" },
		func(s *State) { s.Chats[0].Turns[0].Replies[1].NativeID = "api-should-not-own-native" },
		func(s *State) { s.Chats[0].SourceID = "missing" },
		func(s *State) { s.Projects[0].Folder = "../other-project" },
		func(s *State) { s.Chats[0].Turns[0].Prompt = "" },
	} {
		dir := t.TempDir()
		s := freshState()
		s.Chats = []Chat{{ID: "test", ProjectID: s.Projects[0].ID, Title: "调研", Turns: []Turn{{ID: "turn", Prompt: "一起讨论", Replies: []Reply{{ID: "first", Target: chatGPT, Status: "running"}, {ID: "second", Target: ds, Text: "方案", Status: "done"}}}}}}
		mutate(&s)
		raw, _ := json.Marshal(&s)
		file := filepath.Join(dir, "workspace.json")
		if err := os.WriteFile(file, raw, 0600); err != nil {
			t.Fatal(err)
		}
		if db, err := Open(dir); err == nil {
			db.Close()
			t.Error("accepted bad state")
		}
		after, err := os.ReadFile(file)
		if err != nil || string(after) != string(raw) {
			t.Fatal("damaged state was overwritten by recovery")
		}
	}
}

func TestActiveProjectIsAnExplicitChoiceAcrossRestarts(t *testing.T) {
	dir := t.TempDir()
	s := mustOpen(t, dir)
	initial := s.State().Projects[0]
	second, err := s.SaveProject(Project{Name: "筹备会议"})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.SelectProject(second.ID); err != nil {
		t.Fatal(err)
	}
	before := s.State().Revision
	if err = s.SelectProject("does-not-exist"); err == nil || s.State().Revision != before {
		t.Fatal("invalid project change")
	}
	if _, err = s.SaveCard(Card{ProjectID: initial.ID, Title: "后台变更", Stage: "doing"}); err != nil {
		t.Fatal(err)
	}
	s.Close()
	reopened := mustOpen(t, dir)
	if reopened.State().ActiveProject != second.ID {
		t.Fatal("background work changed the visible project")
	}
	if err = reopened.SelectProject(initial.ID); err != nil {
		t.Fatal(err)
	}
	reopened.Close()
	if mustOpen(t, dir).State().ActiveProject != initial.ID {
		t.Fatal("cannot return to default project")
	}
}
