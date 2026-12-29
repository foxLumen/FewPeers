package workbench

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"fewpeers/internal/agent"
)

const historyLogin = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

var historyCodex = agent.Target{Route: "codex", LoginID: historyLogin}

func historyCheckpoint(route, leaf string) string {
	digest := sha256.Sum256([]byte(route + "/" + leaf))
	if route == "codex" || route == "pi" {
		return agent.NativeCheckpoint(leaf, digest)
	}
	return "acp1/" + hex.EncodeToString(digest[:])
}

func TestReopenUnboundOriginKeepsVerifiedCheckpoint(t *testing.T) {
	for _, route := range []string{"codex", "pi", "antigravity"} {
		t.Run(route, func(t *testing.T) {
			dir := t.TempDir()
			model := ""
			if route == "pi" {
				model = "source/model"
			}
			seed, err := OpenDesktop(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer seed.Close()
			project := seed.State().Projects[0].ID
			origin := agent.Session{Title: "旧标题", Target: agent.Target{Route: route, Model: model}, NativeID: "thread", Version: historyCheckpoint(route, "last"), Preview: "旧预览"}
			if err := seed.change(func(st *State) error {
				st.Chats = []Chat{{ID: "chat", ProjectID: project, Title: "本地改名", Pinned: true, Updated: 27, Origin: &origin, Turns: []Turn{}}}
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
			before := store.State()
			item := agent.Session{
				Title: "原应用标题", Updated: 31, NativeID: "thread", Target: agent.Target{Route: route, Model: model},
				Preview: "完整预览", Truncated: true, Messages: []agent.Message{{Role: "user", Content: "原问题"}, {Role: "assistant", Content: "原回答"}},
				Version: origin.Version,
			}
			if route != "pi" {
				item.Target.LoginID = historyLogin
			}
			if err := store.CheckImport(project, item); err != nil || !reflect.DeepEqual(before, store.State()) {
				t.Fatal("preview changed the workspace or rejected a matching checkpoint", err)
			}
			if _, err := store.db.Exec("PRAGMA query_only=ON"); err != nil {
				t.Fatal(err)
			}
			if _, err := store.Import(project, item); err == nil || !reflect.DeepEqual(before, store.State()) {
				t.Fatal("failed save left a partially updated session", err)
			}
			if _, err := store.db.Exec("PRAGMA query_only=OFF"); err != nil {
				t.Fatal(err)
			}
			opened, err := store.Import(project, item)
			if err != nil || opened.ID != "chat" || opened.Title != "本地改名" || !opened.Pinned || opened.Updated != 27 ||
				len(opened.Turns) != 0 || !reflect.DeepEqual(opened.Origin, &item) {
				t.Fatal("open lost the verified checkpoint or local metadata", err)
			}
			store.Close()
			reopened, err := OpenDesktop(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer reopened.Close()
			if state := reopened.State(); state.Revision != before.Revision+1 || !reflect.DeepEqual(state.Chats, []Chat{opened}) {
				t.Fatal("verified origin was not saved atomically")
			}
			changed := item
			changed.Version = agent.NativeCheckpoint("last", sha256.Sum256([]byte("edited")))
			if route == "antigravity" {
				changed.Version = historyCheckpoint(route, "edited")
			}
			assertRefusedReopen(t, reopened, changed)
			changed = item
			if route == "pi" {
				changed.Target.Model = "other/model"
			} else {
				changed.Target.LoginID = strings.Repeat("b", 32)
			}
			assertRefusedReopen(t, reopened, changed)
			checkFollowup(t, reopened, item)
		})
	}
}

func TestReopenKeepsNamedAccountAndExistingPreview(t *testing.T) {
	store := mustOpen(t, t.TempDir())
	project := store.State().Projects[0].ID
	origin := agent.Session{Target: agent.Target{Route: "codex"}, Title: "旧标题", Preview: "仅存的可见正文", NativeID: "thread", Version: historyCheckpoint("codex", "first")}
	if err := store.change(func(st *State) error {
		st.Chats = []Chat{{ID: "chat", ProjectID: project, Title: "本地标题", Origin: &origin, Turns: []Turn{}}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	named := agent.Target{Route: "codex", AccountID: historyLogin}
	if err := store.SaveAccount(named, "原账号", false); err != nil {
		t.Fatal(err)
	}
	item := agent.Session{Target: named, NativeID: "thread", Version: origin.Version, Title: "标题"}
	for _, target := range []agent.Target{named, historyCodex} {
		item.Target = target
		opened, err := store.Import(project, item)
		if err != nil || opened.Origin.Target != named || opened.Origin.Preview != origin.Preview || opened.Origin.Version != item.Version {
			t.Fatal("reopen changed the named account slot or discarded the only preview", err)
		}
	}
}

func assertRefusedReopen(t *testing.T, store *Store, item agent.Session) {
	t.Helper()
	state := store.State()
	project := state.Projects[0].ID
	if err := store.CheckImport(project, item); err == nil || !strings.Contains(err.Error(), "引用") {
		t.Fatal("unsafe preview did not offer a reference", err)
	}
	if _, err := store.Import(project, item); err == nil || !strings.Contains(err.Error(), "引用") || !reflect.DeepEqual(store.State(), state) {
		t.Fatal("unsafe open altered the local record or failed to explain the reference option", err)
	}
}

func checkFollowup(t *testing.T, store *Store, item agent.Session) {
	t.Helper()
	before := store.State().Chats[0]
	var calls atomic.Int32
	svc := NewService(store, runFunc(func(_ context.Context, req agent.Request, emit func(agent.Progress)) (agent.Result, error) {
		calls.Add(1)
		if req.NativeID != item.NativeID || req.NativeVersion != item.Version || req.Target != item.Target ||
			!reflect.DeepEqual(req.Messages, []agent.Message{{Role: "user", Content: "新问题"}}) {
			t.Error("follow-up replayed the history or lost the verified binding")
		}
		emit(agent.Progress{Delta: "新回答"})
		return agent.Result{NativeID: req.NativeID, NativeVersion: historyCheckpoint(req.Target.Route, "next")}, nil
	}), nil)
	id, err := svc.Start(t.Context(), Send{ChatID: before.ID, ProjectID: before.ProjectID, Prompt: "新问题", Targets: []agent.Target{item.Target}})
	svc.Wait()
	after := store.State().Chats[0]
	if err != nil || id != before.ID || calls.Load() != 1 || len(after.Turns) != len(before.Turns)+1 ||
		after.Turns[len(before.Turns)].Replies[0].Status != "done" || !reflect.DeepEqual(before.Origin, after.Origin) ||
		!reflect.DeepEqual(before.Turns, after.Turns[:len(before.Turns)]) {
		t.Fatal("the original chat did not continue exactly once", err)
	}
}

func TestReopenPreservesLocalAuthorAndMessages(t *testing.T) {
	store := mustOpen(t, t.TempDir())
	project := store.State().Projects[0].ID
	author := agent.Target{Route: "codex", AccountID: historyLogin, Model: "selected"}
	if err := store.SaveAccount(author, "测试账号", false); err != nil {
		t.Fatal(err)
	}
	origin := agent.Session{Target: author, NativeID: "thread", Title: "标题", Version: historyCheckpoint("codex", "first"), Preview: "旧版原文"}
	chat, err := store.Import(project, origin)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.change(func(st *State) error {
		st.chat(chat.ID).Turns = []Turn{{ID: "turn", Prompt: "本地追问", Replies: []Reply{{
			ID: "answer", Status: "done", Text: "本地回答", Target: author, NativeID: "thread", NativeVersion: historyCheckpoint("codex", "last"), InputTokens: 12,
		}}}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	want := store.State().Chats[0]
	item := agent.Session{Target: agent.Target{Route: "codex", LoginID: historyLogin}, Title: "外部标题", NativeID: "thread",
		Version:  historyCheckpoint("codex", "last"),
		Messages: []agent.Message{{Role: "user", Content: "本地追问"}, {Role: "assistant", Content: "本地回答"}}}
	changed := item
	changed.Version = agent.NativeCheckpoint("other", sha256.Sum256(nil))
	assertRefusedReopen(t, store, changed)
	changed = item
	changed.Target.LoginID = ""
	assertRefusedReopen(t, store, changed)
	opened, err := store.Import(project, item)
	if err != nil || !reflect.DeepEqual(opened, want) {
		t.Fatal("reopen changed the saved checkpoint, authors or messages", err)
	}
	changed = item
	changed.Version = agent.NativeCheckpoint("last", sha256.Sum256([]byte("edit")))
	assertRefusedReopen(t, store, changed)
	item.Target = author
	checkFollowup(t, store, item)
}

func TestLegacyLoginCannotResumeFromAnotherEntryPoint(t *testing.T) {
	for _, scenario := range []string{"origin", "origin-and-turn", "turn", "parallel"} {
		t.Run(scenario, func(t *testing.T) {
			store := mustOpen(t, t.TempDir())
			item := agent.Session{Title: "原记录", Target: agent.Target{Route: "codex"}, NativeID: "thread", Version: historyCheckpoint("codex", "last")}
			chat := Chat{ID: "chat", Title: "本地记录", ProjectID: store.State().Projects[0].ID, Turns: []Turn{}}
			if strings.HasPrefix(scenario, "origin") {
				chat.Origin = &item
			}
			targets := []agent.Target{item.Target}
			if scenario != "origin" {
				replies := []Reply{{ID: "answer", Status: "done", Text: "旧回答", Target: item.Target, NativeID: "thread", NativeVersion: historyCheckpoint("codex", "last")}}
				if scenario == "parallel" {
					replies = append([]Reply{{ID: "other", Target: ds, Status: "done", Text: "另一回答"}}, replies...)
					targets = []agent.Target{ds, item.Target}
				}
				chat.Turns = []Turn{{ID: "turn", Prompt: "旧问题", Replies: replies}}
			}
			if err := store.change(func(st *State) error { st.Chats = []Chat{chat}; return nil }); err != nil {
				t.Fatal(err)
			}
			before := store.State()
			if scenario != "origin" {
				current := item
				current.Target.LoginID = historyLogin
				assertRefusedReopen(t, store, current)
			}
			var calls atomic.Int32
			svc := NewService(store, runFunc(func(context.Context, agent.Request, func(agent.Progress)) (agent.Result, error) {
				calls.Add(1)
				return agent.Result{}, nil
			}), nil)
			_, err := svc.Start(t.Context(), Send{ChatID: chat.ID, ProjectID: chat.ProjectID, Prompt: "新问题", Targets: targets})
			svc.Wait()
			if err == nil || !strings.Contains(err.Error(), "引用") || calls.Load() != 0 || !reflect.DeepEqual(store.State(), before) {
				t.Fatal("local resume bypassed the missing login check", err, calls.Load())
			}
		})
	}
}
