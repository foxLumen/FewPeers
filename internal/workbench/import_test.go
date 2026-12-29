package workbench

import (
	"context"
	"testing"

	"fewpeers/internal/agent"
)

func TestImportNative(t *testing.T) {
	s := mustOpen(t, t.TempDir())
	id := s.State().Projects[0].ID
	origin := agent.Session{NativeID: "external-test", Title: "历史方案", Target: historyCodex, Preview: "原有上下文", Version: historyCheckpoint("codex", "old")}
	c, err := s.Import(id, origin)
	if err != nil || c.Origin.Preview != "原有上下文" || c.Turns == nil {
		t.Fatal(c, err)
	}
	duplicate, err := s.Import(id, origin)
	if err != nil || duplicate.ID != c.ID || len(s.State().Chats) != 1 {
		t.Fatal(duplicate, err)
	}
	other, err := s.SaveProject(Project{Name: "另一项目"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Import(other.ID, origin); err == nil {
		t.Error("native id shared between projects")
	}
	invalid := origin
	invalid.Target = ds
	if _, err = s.Import(id, invalid); err == nil {
		t.Error("external id on API route")
	}
	svc := NewService(s, runFunc(func(ctx context.Context, q agent.Request, emit func(agent.Progress)) (agent.Result, error) {
		if q.NativeID != "external-test" || q.NativeVersion != origin.Version || len(q.Messages) != 1 || q.ProjectID != id {
			t.Errorf("resume mismatch %+v", q)
		}
		emit(agent.Progress{Delta: "继续"})
		return agent.Result{NativeID: q.NativeID, NativeVersion: historyCheckpoint("codex", "new")}, nil
	}), nil)
	follow := Send{ProjectID: id, ChatID: c.ID, Prompt: "补齐", Targets: []agent.Target{ds}}
	if _, err = svc.Start(context.Background(), follow); err == nil {
		t.Fatal("switched executor")
	}
	follow.Targets = []agent.Target{origin.Target}
	if _, err = svc.Start(context.Background(), follow); err != nil {
		t.Fatal(err)
	}
	svc.Wait()
	if got := s.State().Chats[0].Turns[0].Replies[0]; got.NativeVersion != historyCheckpoint("codex", "new") {
		t.Error("version missing")
	}
	if _, err = s.Import(id, origin); err == nil {
		t.Error("stale preview reused")
	}
	origin.Version = historyCheckpoint("codex", "new")
	again, err := s.Import(id, origin)
	if err != nil || again.ID != c.ID || len(again.Turns) != 1 {
		t.Error("history overwritten", err)
	}
}

func TestNeverResumeIntoAPanelOrJudge(t *testing.T) {
	for _, judge := range []bool{false, true} {
		s := mustOpen(t, t.TempDir())
		in := question(s, historyCodex, zai)
		if judge {
			in.Targets = []agent.Target{ds, zai}
		}
		svc := NewService(s, runFunc(func(_ context.Context, q agent.Request, emit func(agent.Progress)) (agent.Result, error) {
			emit(agent.Progress{Delta: "回答"})
			if q.Target == historyCodex {
				return agent.Result{NativeID: "session-part", NativeVersion: historyCheckpoint("codex", "step-1")}, nil
			}
			return agent.Result{}, nil
		}), nil)
		ctx := context.Background()
		id, err := svc.Start(ctx, in)
		if err != nil {
			t.Fatal(err)
		}
		svc.Wait()
		if judge {
			turn := s.State().Chats[0].Turns[0]
			review := Review{ChatID: id, TurnID: turn.ID, Target: historyCodex,
				ExpectedReplies: []string{turn.Replies[0].ID, turn.Replies[1].ID}}
			if err := svc.Judge(ctx, review); err != nil {
				t.Fatal(err)
			}
			svc.Wait()
		}
		origin := agent.Session{Target: historyCodex, NativeID: "session-part", Version: historyCheckpoint("codex", "step-1"), Title: "独立历史"}
		if c, err := s.Import(in.ProjectID, origin); err == nil {
			t.Fatalf("bound one native chat to a group or judge (judge=%v, result=%s)", judge, c.ID)
		}
		if len(s.State().Chats) != 1 {
			t.Errorf("duplicated existing session")
		}
	}
}

func TestRefuseUnversionedOrChangedOrigin(t *testing.T) {
	s := mustOpen(t, t.TempDir())
	id := s.State().Projects[0].ID
	item := agent.Session{Target: historyCodex, NativeID: "id", Title: "标题"}
	if _, err := s.Import(id, item); err == nil {
		t.Error("accepted unversioned origin")
	}
	item.Version = historyCheckpoint("codex", "one")
	if _, err := s.Import(id, item); err != nil {
		t.Fatal(err)
	}
	item.Version = historyCheckpoint("codex", "other")
	if _, err := s.Import(id, item); err == nil {
		t.Error("reused stale preview")
	}
}

func TestCannotInstallStaleHistoryAtMovedFolder(t *testing.T) {
	store := mustOpen(t, t.TempDir())
	p := store.State().Projects[0]
	p.Folder = actualDir(t)
	if _, err := store.SaveProject(p); err != nil {
		t.Fatal(err)
	}
	original := p.Folder
	p.Folder = actualDir(t)
	if _, err := store.SaveProject(p); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ImportFromFolder(p.ID, "", original, agent.Session{Target: historyCodex, NativeID: "session", Version: historyCheckpoint("codex", "one"), Title: "test"}, nil); err == nil || len(store.State().Chats) != 0 {
		t.Fatal("stale folder accepted")
	}
}
