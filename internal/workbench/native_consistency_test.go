package workbench

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"fewpeers/internal/agent"
)

// Include an interrupted reply in every sample so a premature recovery would
// rewrite a well-formed but semantically corrupt file.
func TestRejectAmbiguousNativeChainsBeforeRecovery(t *testing.T) {
	for _, mode := range []string{"import", "later-turn", "other-chat", "other-model", "judge", "unfinished", "lost-id"} {
		t.Run(mode, func(t *testing.T) {
			st := freshState()
			project := st.Projects[0].ID
			makeReply := func(target agent.Target) Reply {
				return Reply{ID: newID(), Target: target, Status: "done", Text: "已完成", NativeID: "chain-a", NativeVersion: "version"}
			}
			makeChat := func() Chat {
				return Chat{ID: newID(), ProjectID: project, Title: "测试对话", Turns: []Turn{{ID: newID(), Prompt: "问题一", Replies: []Reply{makeReply(chatGPT)}}}}
			}
			first := makeChat()
			turn := &first.Turns[0]
			switch mode {
			case "import":
				first.Origin = &agent.Session{NativeID: "chain-b", Version: "origin", Target: chatGPT, Title: "导入对话"}
			case "later-turn", "lost-id":
				later := makeReply(chatGPT)
				later.NativeID = "chain-b"
				if mode == "lost-id" {
					later.NativeID = ""
					later.NativeVersion = ""
				}
				first.Turns = append(first.Turns, Turn{ID: newID(), Prompt: "问题二", Replies: []Reply{later}})
			case "other-chat":
				st.Chats = append(st.Chats, makeChat())
			case "other-model":
				turn.Replies = append(turn.Replies, makeReply(agent.Target{Route: "codex", Model: "different"}))
			case "judge":
				turn.Replies = append(turn.Replies, Reply{ID: newID(), Target: ds, Status: "done", Text: "另一份"})
				judge := makeReply(chatGPT)
				turn.Judge = &judge
			case "unfinished":
				turn.Replies[0].Status = "running"
			}
			other := makeChat()
			other.Turns[0].Replies = []Reply{{ID: newID(), Status: "running", Target: ds}}
			st.Chats = append(st.Chats, first, other)
			data, err := json.Marshal(st)
			if err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			path := filepath.Join(dir, "workspace.json")
			if err = os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			if db, err := Open(dir); err == nil {
				db.Close()
				t.Error("accepted ambiguous chain")
			}
			raw, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(raw, data) {
				t.Error("rewrote ambiguous chain")
			}
		})
	}
}

func TestConflictingNewNativeResultIsFailedNotUnsaved(t *testing.T) {
	s := mustOpen(t, t.TempDir())
	svc := NewService(s, runFunc(func(_ context.Context, req agent.Request, emit func(agent.Progress)) (agent.Result, error) {
		if req.Target == google {
			t.Error("unexpected review after session conflict")
		}
		emit(agent.Progress{Delta: "reply"})
		return agent.Result{NativeID: "already-used", NativeVersion: "v1"}, nil
	}), nil)
	for _, q := range []Send{question(s, chatGPT), question(s, chatGPT, ds)} {
		if len(q.Targets) > 1 {
			q.Review = &ReviewPlan{Target: google}
		}
		if _, err := svc.Start(context.Background(), q); err != nil {
			t.Fatal(err)
		}
		svc.Wait()
	}
	snap := svc.State()
	second := snap.Chats[1].Turns[0].Replies[0]
	if snap.Chats[0].Turns[0].Replies[0].Status != "done" || second.Status != "failed" || second.NativeID != "" || second.Error == "" || second.Text != "reply" || snap.Chats[1].Turns[0].Judge != nil {
		t.Errorf("foreign session was reused or treated as an I/O failure: %#v", second)
	}
}

func TestNativeBindingIsScopedToRoute(t *testing.T) {
	s := mustOpen(t, t.TempDir())
	svc := NewService(s, runFunc(func(_ context.Context, req agent.Request, emit func(agent.Progress)) (agent.Result, error) {
		emit(agent.Progress{Delta: "reply"})
		if req.NativeID == "" {
			return agent.Result{NativeID: "same", NativeVersion: historyCheckpoint(req.Target.Route, "v1")}, nil
		}
		if req.NativeID != "same" || req.NativeVersion != historyCheckpoint(req.Target.Route, "v1") {
			t.Error("unexpected resume")
		}
		return agent.Result{NativeID: req.NativeID, NativeVersion: historyCheckpoint(req.Target.Route, "v2")}, nil
	}), nil)
	q := question(s, historyCodex, agent.Target{Route: "antigravity", LoginID: historyLogin})
	for range 2 {
		id, err := svc.Start(context.Background(), q)
		if err != nil {
			t.Fatal(err)
		}
		svc.Wait()
		q.ChatID = id
	}
	for _, reply := range s.State().Chats[0].Turns[1].Replies {
		if reply.Status != "done" || reply.NativeVersion != historyCheckpoint(reply.Target.Route, "v2") {
			t.Errorf("lost independent chain: %#v", reply)
		}
	}
}

func TestLegacyNativeTeamsUseOriginalProvider(t *testing.T) {
	for _, tc := range []struct {
		saved, actual string
		valid         bool
	}{
		{"model", "vendor/model", true}, {"", "vendor/model", true}, {"vendor/model", "vendor/model", true},
		{"model", "vendor/another", false}, {"vendor/model", "other/model", false},
	} {
		t.Run(tc.saved+"-"+tc.actual, func(t *testing.T) {
			dir := t.TempDir()
			seed, err := OpenDesktop(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer seed.Close()
			p := seed.State().Projects[0].ID
			pi := agent.Target{Route: "pi", Model: tc.saved}
			id := newID()
			if err := seed.change(func(st *State) error {
				st.Chats = []Chat{{ID: id, ProjectID: p, Title: "旧会话", Turns: []Turn{{ID: newID(), Prompt: "历史", Replies: []Reply{
					{ID: newID(), Status: "done", Text: "甲", Target: historyCodex, NativeID: "thread", NativeVersion: historyCheckpoint("codex", "turn-1")},
					{ID: newID(), Status: "done", Text: "乙", Target: pi, NativeID: "session", NativeVersion: historyCheckpoint("pi", "leaf-1"), ModelUsed: tc.actual},
				}}}}}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			seed.Close()
			store, err := OpenDesktop(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			calls := make(chan agent.Request, 2)
			svc := NewService(store, runFunc(func(_ context.Context, q agent.Request, emit func(agent.Progress)) (agent.Result, error) {
				calls <- q
				emit(agent.Progress{Delta: "完成"})
				return agent.Result{NativeID: q.NativeID, NativeVersion: historyCheckpoint(q.Target.Route, "second"), Model: q.Target.Model}, nil
			}), nil)
			_, err = svc.Start(t.Context(), Send{ChatID: id, ProjectID: p, Prompt: "继续", Targets: []agent.Target{historyCodex, pi}})
			svc.Wait()
			close(calls)
			if !tc.valid {
				if err == nil || len(calls) != 0 || len(store.State().Chats[0].Turns) != 1 {
					t.Fatal("inconsistent participant dispatched", err, len(calls))
				}
				return
			}
			if err != nil || len(calls) != 2 {
				t.Fatal(err, len(calls))
			}
			for q := range calls {
				if !q.Parallel || q.Permission != "readonly" || len(q.Messages) != 1 || q.Messages[0].Content != "继续" {
					t.Fatal("parallel history crossed")
				}
				switch q.Target.Route {
				case "pi":
					if q.Target.Model != tc.actual || q.NativeID != "session" || q.NativeVersion != historyCheckpoint("pi", "leaf-1") {
						t.Fatal("Pi identity not bound", q.Target)
					}
				case "codex":
					if q.NativeID != "thread" || q.NativeVersion != historyCheckpoint("codex", "turn-1") {
						t.Fatal("Codex identity not bound")
					}
				default:
					t.Fatal("wrong recipient")
				}
			}
			continued := store.State().Chats[0].Turns[1].Replies[1]
			if continued.Status != "done" || continued.Target != pi || continued.ModelUsed != tc.actual {
				t.Fatal("original identity changed")
			}
		})
	}
}

func TestPiAliasBillsResponseModelButResumesOriginalSession(t *testing.T) {
	dir := t.TempDir()
	selected := agent.Target{Route: "pi", Model: "vendor/alias"}
	actual := agent.Target{Route: "pi", Model: "vendor/actual"}
	var id string
	for _, leaf := range []string{"one", "two"} {
		store, err := OpenDesktop(dir)
		if err != nil {
			t.Fatal(err)
		}
		svc := NewService(store, runFunc(func(_ context.Context, q agent.Request, emit func(agent.Progress)) (agent.Result, error) {
			if q.Target != selected || (leaf == "two" && (q.NativeID != "session" || q.NativeVersion != historyCheckpoint("pi", "one"))) {
				t.Errorf("lost native selector: %+v", q)
			}
			emit(agent.Progress{Delta: "回答"})
			return agent.Result{NativeID: "session", NativeVersion: historyCheckpoint("pi", leaf), NativeModel: selected.Model, Model: actual.Model}, nil
		}), nil)
		q := question(store, selected)
		q.ChatID = id
		id, err = svc.Start(t.Context(), q)
		if err != nil {
			t.Fatal(err)
		}
		svc.Wait()
		st := store.State()
		turns := st.Chats[0].Turns
		last := turns[len(turns)-1]
		got := last.Replies[0]
		if got.Status != "done" || got.ModelUsed != actual.Model || got.NativeModel != selected.Model || !last.selfReview(actual) || !last.selfReview(selected) {
			t.Fatalf("actual model and routing selector were conflated: %+v", got)
		}
		session := agent.Session{Target: selected, Title: "历史", NativeID: "session", Version: got.NativeVersion, Messages: []agent.Message{{Role: "user", Content: "问题"}}}
		if _, err := st.checkImport(st.Chats[0].ProjectID, "", session); err != nil {
			t.Fatal("cannot reopen the same Pi session", err)
		}
		store.Close()
	}
}
