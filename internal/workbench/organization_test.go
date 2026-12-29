package workbench

import (
	"fewpeers/internal/agent"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestProjectWorkspaceLifecycle(t *testing.T) {
	dir := t.TempDir()
	s, err := OpenDesktop(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	root, linked, branch := actualDir(t), actualDir(t), actualDir(t)
	p, err := s.SaveProject(Project{Name: "计划", Folder: root, Related: []string{linked}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.SaveProject(Project{Name: "伪装", Workspaces: []Workspace{{ID: "abc", Name: "添加", Folder: branch}}}); err == nil {
		t.Fatal("nested root bypass")
	}
	if _, err = s.SaveProject(Project{Name: "伪装", Related: []string{linked}}); err == nil {
		t.Fatal("missing primary")
	}
	if _, err = s.SaveProject(Project{Name: "皮肤", Folder: branch, Related: []string{branch}}); err == nil {
		t.Fatal("duplicate accepted")
	}
	w, err := s.SaveWorkspace(p.ID, Workspace{Name: "调整", Folder: branch})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.SaveWorkspace(p.ID, Workspace{Name: "重复", Folder: branch}); err == nil {
		t.Fatal("duplicate workspace accepted")
	}
	w.Name = "休息日"
	if _, err = s.SaveWorkspace(p.ID, w); err != nil {
		t.Fatal(err)
	}
	p.Name = "实地调研"
	if _, err = s.SaveProject(p); err != nil {
		t.Fatal(err)
	}
	if err = s.SelectProject(p.ID); err != nil {
		t.Fatal(err)
	}
	st := s.State()
	if f, more, err := st.resolveWorkspace(p.ID, w.ID); err != nil || f != branch || !slices.Equal(more, []string{linked}) {
		t.Fatal(f, more, err)
	}
	if err = s.EditWorkspace(p.ID, w.ID, "archive"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.SaveCard(Card{ProjectID: p.ID, WorkspaceID: w.ID, Title: "暂停", Stage: "doing"}); err == nil {
		t.Fatal("archived card accepted")
	}
	if err = s.EditWorkspace(p.ID, w.ID, "restore"); err != nil {
		t.Fatal(err)
	}
	if err = s.EditProject(p.ID, "archive"); err != nil {
		t.Fatal(err)
	}
	if s.State().ActiveProject == p.ID || s.SelectProject(p.ID) == nil {
		t.Fatal("active archived project")
	}
	if err = s.EditProject(p.ID, "restore"); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s, err = OpenDesktop(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	st = s.State()
	if st.project(p.ID).workspace(w.ID).Name != "休息日" {
		t.Fatal("lost rename")
	}
	if err = s.EditWorkspace(p.ID, w.ID, "delete"); err != nil {
		t.Fatal(err)
	}
	if err = s.EditProject(p.ID, "delete"); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{root, branch, linked} {
		if _, err = os.Stat(path); err != nil {
			t.Fatal("user folder removed")
		}
	}
}
func TestMoveAndUnlinkPreserveCardAndDetachNative(t *testing.T) {
	s := mustOpen(t, t.TempDir())
	p := s.State().Projects[0]
	p2, _ := s.SaveProject(Project{Name: "客户", Folder: actualDir(t)})
	w, _ := s.SaveWorkspace(p2.ID, Workspace{Name: "版本", Folder: actualDir(t)})
	item := agent.Session{Target: historyCodex, Title: "计划书", NativeID: "test-native", Version: historyCheckpoint("codex", "v1"), Preview: "背景"}
	c, err := s.Import(p.ID, item)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.change(func(st *State) error {
		st.chat(c.ID).Turns = []Turn{{ID: "turn", Prompt: "补充", Replies: []Reply{{ID: "r", Text: "答复", Target: item.Target, NativeID: item.NativeID, NativeVersion: historyCheckpoint("codex", "v2"), Status: "done"}}}}
		st.Chats = append(st.Chats, Chat{ID: "child", ProjectID: p.ID, SourceID: c.ID, Title: "移交", Turns: []Turn{}})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	card, err := s.SaveCard(Card{Title: "进度", Stage: "doing", ProjectID: p.ID, ChatID: c.ID})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.MoveChat(c.ID, p2.ID, w.ID, false); err == nil {
		t.Fatal("silently detached")
	}
	if err = s.MoveChat(c.ID, p2.ID, w.ID, true); err != nil {
		t.Fatal(err)
	}
	st := s.State()
	moved := st.chat(c.ID)
	if moved.Origin != nil || moved.Reference == nil || moved.Reference.Preview != "背景" || moved.Turns[0].Replies[0].NativeID != "" || moved.ProjectID != p2.ID || moved.WorkspaceID != w.ID || st.chat("child").SourceID != "" {
		t.Fatal("native binding or origin not isolated")
	}
	card = st.Cards[0]
	if card.ProjectID != p2.ID || card.WorkspaceID != w.ID || card.ChatID != c.ID {
		t.Fatal("card left behind")
	}
	card.WorkspaceID = ""
	if _, err = s.SaveCard(card); err == nil {
		t.Fatal("accepted mismatched card workspace")
	}
	card.WorkspaceID = w.ID
	card.ChatID = ""
	if _, err = s.SaveCard(card); err != nil {
		t.Fatal(err)
	}
	if err = s.EditChat(c.ID, "archive", ""); err != nil {
		t.Fatal(err)
	}
	if st = s.State(); !st.chat(c.ID).Archived {
		t.Fatal("not archived")
	}
	if err = s.EditChat(c.ID, "restore", ""); err != nil {
		t.Fatal(err)
	}
	if err = s.EditChat(c.ID, "delete", ""); err != nil {
		t.Fatal(err)
	}
	if len(s.State().Cards) != 1 {
		t.Fatal("lost independent card")
	}
	if err = s.EditWorkspace(p2.ID, w.ID, "delete"); err != nil {
		t.Fatal(err)
	}
	if len(s.State().Cards) != 0 {
		t.Fatal("orphaned card")
	}
}
func TestActiveProjectsBlockDestructiveChanges(t *testing.T) {
	s := mustOpen(t, t.TempDir())
	p := s.State().Projects[0]
	other, _ := s.SaveProject(Project{Name: "其他"})
	w, _ := s.SaveWorkspace(p.ID, Workspace{Name: "分支", Folder: actualDir(t)})
	if err := s.change(func(st *State) error {
		st.Chats = []Chat{{ID: "c", Title: "工作", WorkspaceID: w.ID, ProjectID: p.ID, Turns: []Turn{{ID: "t", Prompt: "问", Replies: []Reply{{ID: "r", Target: ds, Status: "running"}}}}}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, err := range []error{s.EditProject(p.ID, "delete"), s.EditProject(p.ID, "archive"), s.EditChat("c", "archive", ""), s.MoveChat("c", other.ID, "", true), s.EditWorkspace(p.ID, w.ID, "delete")} {
		if err == nil {
			t.Fatal("changed active directory")
		}
	}
	if _, err := s.SaveProject(Project{ID: p.ID, Name: p.Name, Folder: actualDir(t)}); err == nil {
		t.Fatal("moved active project")
	}
}
func TestNoScopeThroughMovedLink(t *testing.T) {
	s := mustOpen(t, t.TempDir())
	root, other := actualDir(t), actualDir(t)
	p, err := s.SaveProject(Project{Name: "资料", Folder: root})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(root, filepath.Join(other, "old")); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(other, root); err != nil {
		t.Skip(err)
	}
	st := s.State()
	if _, _, err := st.ResolveWorkspace(p.ID, ""); err == nil {
		t.Fatal("moved link inherited trust")
	}
}
