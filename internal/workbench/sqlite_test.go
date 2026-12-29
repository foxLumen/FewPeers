package workbench

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fewpeers/internal/agent"
)

func TestDesktopInitializationAndRevision(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "private-workspace")
	store, err := OpenDesktop(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if st := store.State(); st.Revision != 1 || len(st.Projects) != 1 || len(st.Chats) != 0 || len(st.Cards) != 0 {
		t.Fatalf("unexpected initial state: %+v", st)
	}
	if info, err := os.Stat(dir); err != nil || info.Mode().Perm() != 0700 {
		t.Fatalf("workspace directory is not private: %v", err)
	}
	path := filepath.Join(dir, "workspace.sqlite")
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("workspace database is not private: %v", err)
	}
	var format, extraColumns int
	if err := store.db.QueryRow("SELECT format FROM workspace").Scan(&format); err != nil || format != schemaVersion {
		t.Fatalf("initial format=%d: %v", format, err)
	}
	if err := store.db.QueryRow("SELECT count(*) FROM pragma_table_info('workspace') WHERE name='legacy'").Scan(&extraColumns); err != nil || extraColumns != 0 {
		t.Fatalf("unexpected source column in a new workspace: %v", err)
	}
	for _, open := range []func(string) (*Store, error){OpenDesktop, Open} {
		if other, err := open(dir); err == nil {
			other.Close()
			t.Fatal("duplicate store bypassed the lock")
		}
	}
	p, err := store.SaveProject(Project{Name: "当前工作区"})
	if err != nil {
		t.Fatal(err)
	}
	c, err := store.SaveCard(Card{Title: "任务", Stage: "todo", ProjectID: p.ID})
	if err != nil {
		t.Fatal(err)
	}
	before := store.State().Revision
	if _, err := store.db.Exec("CREATE TRIGGER refuse BEFORE UPDATE ON workspace BEGIN SELECT RAISE(ABORT, 'test'); END"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SaveProject(Project{Name: "无法提交"}); err == nil || store.State().Revision != before {
		t.Fatal("published failed write")
	}
	store.Close()
	reopened, err := OpenDesktop(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	st := reopened.State()
	if st.Revision != before || len(st.Projects) != 2 || st.Projects[1].ID != p.ID || len(st.Cards) != 1 || st.Cards[0].ID != c.ID || st.Cards[0].ProjectID != p.ID {
		t.Fatal("reopened database did not match committed state")
	}
	assertCleanWorkspaceDirectory(t, dir)
}

func TestDesktopInitializationDoesNotReplaceExistingFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "workspace.sqlite")
	before := []byte("another writer created the file")
	if err := os.WriteFile(path, before, 0600); err != nil {
		t.Fatal(err)
	}
	if err := initializeDatabase(path); !os.IsExist(err) {
		t.Fatalf("initialization did not report an existing database: %v", err)
	}
	if after, err := os.ReadFile(path); err != nil || !bytes.Equal(before, after) {
		t.Fatalf("initialization replaced the existing file: %v", err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Fatalf("initialization left staging files: %v, %v", entries, err)
	}
}

func TestDesktopIgnoresJSONOnlyWorkspace(t *testing.T) {
	dir := t.TempDir()
	other, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if _, err := other.SaveProject(Project{Name: "仅在 JSON 中的项目"}); err != nil {
		t.Fatal(err)
	}
	other.Close()
	path := filepath.Join(dir, "workspace.json")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	current, err := OpenDesktop(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer current.Close()
	if st := current.State(); len(st.Projects) != 1 || st.Revision != 1 {
		t.Errorf("desktop imported JSON: projects=%d revision=%d", len(st.Projects), st.Revision)
	}
	if after, err := os.ReadFile(path); err != nil || !bytes.Equal(before, after) {
		t.Fatalf("JSON changed: %v", err)
	}
}

func TestDesktopRejectsOtherSQLiteFormats(t *testing.T) {
	for _, format := range []int{0, 1, schemaVersion + 1} {
		t.Run(fmt.Sprint(format), func(t *testing.T) {
			dir := t.TempDir()
			store, err := OpenDesktop(dir)
			if err != nil {
				t.Fatal(err)
			}
			addRedundantColumn(t, store)
			if _, err := store.db.Exec("UPDATE workspace SET format=?", format); err != nil {
				t.Fatal(err)
			}
			store.Close()
			assertDesktopRefusalUnchanged(t, dir)
		})
	}
}

func TestDesktopCurrentFormatIgnoresRedundantColumn(t *testing.T) {
	dir := t.TempDir()
	store, err := OpenDesktop(dir)
	if err != nil {
		t.Fatal(err)
	}
	addRedundantColumn(t, store)
	store.Close()
	store, err = OpenDesktop(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SaveProject(Project{Name: "现有数据库仍可写"}); err != nil {
		t.Fatal(err)
	}
	store.Close()
	store, err = OpenDesktop(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	st := store.State()
	if st.Revision != 2 || len(st.Projects) != 2 || st.Projects[1].Name != "现有数据库仍可写" {
		t.Fatal("current database did not retain its changes")
	}
	var redundant string
	if err := store.db.QueryRow("SELECT legacy FROM workspace").Scan(&redundant); err != nil || redundant != "fixture-marker" {
		t.Fatalf("unrelated column was changed: %v", err)
	}
	assertCleanWorkspaceDirectory(t, dir)
}

func addRedundantColumn(t *testing.T, store *Store) {
	t.Helper()
	if _, err := store.db.Exec("ALTER TABLE workspace ADD COLUMN legacy TEXT NOT NULL DEFAULT 'fixture-marker'"); err != nil {
		t.Fatal(err)
	}
}

func TestDesktopCorruptionNeverReset(t *testing.T) {
	for _, content := range []string{"", "broken{", strings.Repeat("x", 512), `{"version":2}`} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "workspace.sqlite"), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		assertDesktopRefusalUnchanged(t, dir)
	}
	for _, cause := range []string{"digest", "revision", "graph"} {
		t.Run(cause, func(t *testing.T) {
			dir := t.TempDir()
			store, err := OpenDesktop(dir)
			if err != nil {
				t.Fatal(err)
			}
			switch cause {
			case "digest":
				_, err = store.db.Exec("UPDATE workspace SET data=?", []byte("{}"))
			case "revision":
				_, err = store.db.Exec("UPDATE workspace SET revision=revision+1")
			case "graph":
				raw := []byte(`{"version":1,"revision":1,"projects":[],"chats":[],"cards":[]}`)
				digest := sha256.Sum256(raw)
				_, err = store.db.Exec("UPDATE workspace SET data=?, digest=?", raw, digest[:])
			}
			if err != nil {
				t.Fatal(err)
			}
			store.Close()
			assertDesktopRefusalUnchanged(t, dir)
		})
	}
}

func assertDesktopRefusalUnchanged(t *testing.T, dir string) {
	t.Helper()
	path := filepath.Join(dir, "workspace.sqlite")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if store, err := OpenDesktop(dir); err == nil {
		store.Close()
		t.Error("desktop opened a rejected workspace")
	}
	if after, err := os.ReadFile(path); err != nil || !bytes.Equal(before, after) {
		t.Fatalf("rejected workspace was modified: %v", err)
	}
	assertCleanWorkspaceDirectory(t, dir)
}

func assertCleanWorkspaceDirectory(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || entries[0].Name() != "workspace.lock" || entries[1].Name() != "workspace.sqlite" {
		t.Fatalf("unexpected workspace files: %v", entries)
	}
}

func TestDesktopRecoversPausedTurn(t *testing.T) {
	dir := t.TempDir()
	store, err := OpenDesktop(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.change(func(st *State) error {
		st.Chats = append(st.Chats, Chat{ID: "history", Title: "当前记录", ProjectID: st.Projects[0].ID, Turns: []Turn{{
			ID: "question", Prompt: "做一下", Files: []agent.Material{{Name: "notes.txt", Text: "资料"}},
			Replies: []Reply{{ID: "answer", Target: agent.Target{Route: "glm", Model: "example"}, Text: "一半", Status: "running"}},
		}}})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	store.Close()
	store, err = OpenDesktop(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	st := store.State()
	if st.Revision != 3 || len(st.Chats) != 1 || len(st.Chats[0].Turns) != 1 {
		t.Fatal("interrupted conversation was not recovered")
	}
	turn := st.Chats[0].Turns[0]
	if len(turn.Replies) != 1 || len(turn.Files) != 1 || turn.Replies[0].Status != "stopped" || turn.Replies[0].Text != "一半" || turn.Files[0].Text != "资料" {
		t.Fatal("interrupted response or its materials were not recovered")
	}
}
