package workbench

import (
	"fewpeers/internal/agent"
	"os"
	"path/filepath"
	"testing"
)

func actualDir(t *testing.T) string {
	t.Helper()
	path, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return path
}
func TestResolveWorkspaceAndJudgeDefaults(t *testing.T) {
	st := freshState()
	folder, related, branch := actualDir(t), actualDir(t), actualDir(t)
	st.Projects[0] = Project{ID: "p", Name: "策划", Folder: folder, Related: []string{related}, Workspaces: []Workspace{{ID: "branch", Name: "另一版", Folder: branch}}}
	primary, extras, err := st.resolveWorkspace("p", "")
	if err != nil || primary != folder || len(extras) != 1 || extras[0] != related {
		t.Fatal(primary, extras, err)
	}
	actual, extras, err := st.resolveWorkspace("p", "branch")
	if err != nil || actual != branch || len(extras) != 1 || extras[0] != related {
		t.Fatal(actual, extras, err)
	}
	if _, _, err = st.resolveWorkspace("p", "other"); err == nil {
		t.Fatal("foreign workspace permitted")
	}
	a, b := st.limits()
	if a != 3 || b != 2 {
		t.Fatal(a, b)
	}
	st.Preferences.AnswerLimit, st.Preferences.ReviewLimit = 4, 3
	if a, b = st.limits(); a != 4 || b != 3 {
		t.Fatal(a, b)
	}
	st.Projects[0].Workspaces[0].Archived = true
	if _, _, err = st.resolveWorkspace("p", "branch"); err == nil {
		t.Fatal("archived workspace permitted")
	}
	st.Projects[0].Workspaces[0].Archived = false
	if err = os.Remove(branch); err != nil {
		t.Fatal(err)
	}
	if _, _, err = st.resolveWorkspace("p", "branch"); err == nil {
		t.Fatal("missing folder permitted")
	}
}
func TestStateReviewerRecoveryAndValidation(t *testing.T) {
	st := freshState()
	answer := Reply{ID: "a", Target: ds, Status: "done", Text: "A"}
	first := Reply{ID: "j1", Target: chatGPT, Status: "done", Text: "1"}
	next := Reply{ID: "j2", Target: google, Status: "running"}
	st.Chats = []Chat{{ID: "c", Title: "检查", ProjectID: st.Projects[0].ID, Turns: []Turn{{ID: "t", Prompt: "hi", Replies: []Reply{answer}, Judge: &first, ExtraJudges: []Reply{next}}}}}
	if err := st.validate(); err != nil {
		t.Fatal(err)
	}
	if !st.recover() || st.Chats[0].Turns[0].ExtraJudges[0].Status != "stopped" {
		t.Fatal("missed pending reviewer")
	}
	st.Chats[0].Turns[0].ExtraJudges[0].Target = chatGPT
	if st.validate() == nil {
		t.Fatal("duplicate reviewer")
	}
	st.Chats[0].Turns[0].ExtraJudges = nil
	st.Chats[0].Turns[0].ExtraRequested = []agent.Target{google}
	if st.validate() == nil {
		t.Fatal("orphan invitation")
	}
}

func TestUntrustedHistoricalUsage(t *testing.T) {
	neg := -1
	st := freshState()
	st.Chats = []Chat{{ID: "c", Title: "估算", ProjectID: st.Projects[0].ID, Turns: []Turn{{
		ID: "t", Prompt: "hi", Replies: []Reply{{ID: "a", Target: ds, Status: "done", Text: "A"}},
		PriorUsage: []Attempt{{Target: google, Metrics: agent.Metrics{CacheRead: &neg}}},
	}}}}
	if st.validate() == nil {
		t.Fatal("negative historical usage")
	}
}
