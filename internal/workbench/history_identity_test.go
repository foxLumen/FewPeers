package workbench

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"fewpeers/internal/agent"
)

func TestUnpinnedHistoryRequiresExplicitReference(t *testing.T) {
	for _, operation := range []string{"continue", "parallel", "retry-answer", "retry-review"} {
		t.Run(operation, func(t *testing.T) {
			legacy := agent.Target{Route: "codex"}
			prior := Turn{ID: "turn", Prompt: "旧版敏感问题", Context: "另外一段", Replies: []Reply{
				{ID: "candidate", Target: legacy, Status: "done", Text: "旧版回答"},
			}}
			prior.Files = []agent.Material{{Name: "资料.txt", Text: "旧版资料"}}
			targets := []agent.Target{legacy}
			switch operation {
			case "parallel":
				prior.Replies = append(prior.Replies, Reply{ID: "other", Target: ds, Status: "done", Text: "其他回答"})
				targets = append(targets, ds)
			case "retry-answer":
				prior.Replies[0].Status = "stopped"
			case "retry-review":
				prior.Replies[0].Target = ds
				prior.Judge = &Reply{ID: "judge", Target: legacy, Status: "failed", Text: "已有评审草稿"}
			}
			dir := t.TempDir()
			store, err := OpenDesktop(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			project := store.State().Projects[0].ID
			if err := store.change(func(state *State) error {
				state.Chats = []Chat{{ID: "old-chat", ProjectID: project, Title: "旧对话", Turns: []Turn{prior}}}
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
			before := store.State()
			entered := make(chan agent.Request, 4)
			service := NewService(store, runFunc(func(_ context.Context, q agent.Request, emit func(agent.Progress)) (agent.Result, error) {
				entered <- q
				emit(agent.Progress{Delta: "当前账号的回答"})
				return agent.Result{}, nil
			}), nil)
			switch operation {
			case "retry-answer":
				err = service.Retry(t.Context(), "old-chat", "candidate")
			case "retry-review":
				err = service.Retry(t.Context(), "old-chat", "judge")
			default:
				_, err = service.Start(t.Context(), Send{ProjectID: project, ChatID: "old-chat", Targets: targets, Prompt: "继续"})
			}
			service.Wait()
			if err == nil || !strings.Contains(err.Error(), "引用") || len(entered) != 0 || !reflect.DeepEqual(store.State(), before) {
				t.Fatalf("old history did not stay local, err=%v dispatches=%d", err, len(entered))
			}

			recipient := agent.Target{Route: "codex", LoginID: strings.Repeat("b", 32)}
			id, err := service.Start(t.Context(), Send{ProjectID: project, SourceID: "old-chat", Targets: []agent.Target{recipient},
				Prompt: "请接手", Context: "用户选中的片段"})
			if err != nil {
				t.Fatal(err)
			}
			service.Wait()
			if len(entered) != 1 {
				t.Fatal("explicit reference did not dispatch exactly once")
			}
			req := <-entered
			if id == "old-chat" || req.Target != recipient || req.NativeID != "" || len(req.Messages) != 1 || len(req.Files) != 0 ||
				req.Messages[0].Content != questionText(Turn{Prompt: "请接手", Context: "用户选中的片段"}) {
				t.Fatalf("sent more than the explicit reference: %+v", req)
			}
			if !reflect.DeepEqual(store.State().Chats[0], before.Chats[0]) {
				t.Fatal("explicit reference changed the original history")
			}
			store.Close()
			reopened, err := OpenDesktop(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer reopened.Close()
			if !reflect.DeepEqual(reopened.State().Chats[0], before.Chats[0]) {
				t.Fatal("explicit reference changed the persisted original history")
			}
		})
	}
}

// The desktop "重新评审" dialog submits chat.review, not chat.retry.
// A model listing can pin the current login but cannot consent to reassignment.
func TestManualReviewNeedsConsentForUnboundLegacyRecipient(t *testing.T) {
	for _, mode := range []string{"failed", "pending", "extra-pending"} {
		t.Run(mode, func(t *testing.T) {
			store := mustOpen(t, t.TempDir())
			legacy := agent.Target{Route: "codex"}
			turn := Turn{ID: "turn", Prompt: "旧版问题", Replies: []Reply{
				{ID: "candidate", Target: ds, Text: "已完成的答复", Status: "done"},
			}}
			original := turn.ID
			switch mode {
			case "failed":
				turn.Judge = &Reply{ID: "failed-id", Target: legacy, Status: "failed", Text: "已有评审"}
				original = turn.Judge.ID
			case "pending":
				turn.RequestedJudge = &legacy
			case "extra-pending":
				first := agent.Target{Route: "pi"}
				turn.RequestedJudge, turn.ExtraRequested = &first, []agent.Target{legacy}
			}
			if err := store.change(func(st *State) error {
				st.Chats = []Chat{{ID: "chat", ProjectID: st.Projects[0].ID, Title: "旧对话", Turns: []Turn{turn}}}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			before := store.State()
			var dispatched []agent.Target
			svc := NewService(store, runFunc(func(_ context.Context, req agent.Request, emit func(agent.Progress)) (agent.Result, error) {
				dispatched = append(dispatched, req.Target)
				emit(agent.Progress{Delta: "新评审"})
				return agent.Result{}, nil
			}), nil)
			for _, source := range []string{"", "older-id", original} {
				review := Review{ChatID: "chat", TurnID: turn.ID, Target: historyCodex, ExpectedReplies: []string{"candidate"}}
				raw, _ := json.Marshal(map[string]string{"reassignFrom": source})
				if err := json.Unmarshal(raw, &review); err != nil {
					t.Fatal(err)
				}
				err := svc.Judge(t.Context(), review)
				svc.Wait()
				if source != original {
					if err == nil || len(dispatched) != 0 || !reflect.DeepEqual(store.State(), before) {
						t.Fatalf("implicit reassignment dispatched=%d err=%v", len(dispatched), err)
					}
				} else if err != nil || len(dispatched) != 1 || dispatched[0] != historyCodex {
					t.Fatalf("explicit choice dispatched=%d err=%v", len(dispatched), err)
				}
			}
		})
	}
}

type historyLoginProbe struct {
	runFunc
	current func(context.Context, agent.Target, string, string) (string, error)
}

func (probe historyLoginProbe) CurrentLogin(ctx context.Context, target agent.Target, project, folder string) (string, error) {
	return probe.current(ctx, target, project, folder)
}

// The active account can become identifiable after a catalog was read.
// Never use that new identity to resolve an unpinned history recipient.
func TestUnpinnedHistoryAndReviewRecipientsStayLocal(t *testing.T) {
	for _, mode := range []string{"source", "context", "invitation", "manual", "reassign"} {
		t.Run(mode, func(t *testing.T) {
			store := mustOpen(t, t.TempDir())
			unpinned := agent.Target{Route: "codex", Model: "selected"}
			turn := Turn{ID: "turn", Prompt: "旧问题", Replies: []Reply{
				{ID: "candidate", Target: ds, Status: "done", Text: "原答复"},
			}}
			if mode == "reassign" {
				turn.RequestedJudge = &unpinned
			}
			if err := store.change(func(st *State) error {
				st.Chats = []Chat{{ID: "origin", ProjectID: st.Projects[0].ID, Title: "原对话", Turns: []Turn{turn}}}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			before := store.State()
			probes := 0
			calls := make(chan agent.Request, 4)
			svc := NewService(store, historyLoginProbe{
				current: func(context.Context, agent.Target, string, string) (string, error) {
					probes++
					return strings.Repeat("b", 32), nil
				},
				runFunc: func(_ context.Context, q agent.Request, emit func(agent.Progress)) (agent.Result, error) {
					calls <- q
					emit(agent.Progress{Delta: "意外发送"})
					return agent.Result{}, nil
				},
			}, nil)
			var err error
			switch mode {
			case "manual", "reassign":
				in := Review{ChatID: "origin", TurnID: turn.ID, Target: unpinned, ExpectedReplies: []string{"candidate"}}
				if mode == "reassign" {
					in.ReassignFrom = turn.ID
				}
				err = svc.Judge(t.Context(), in)
			default:
				in := Send{ProjectID: before.Projects[0].ID, Targets: []agent.Target{unpinned}, Prompt: "请接手", Context: "选中的内容"}
				if mode == "source" {
					in.SourceID = "origin"
					in.Context = ""
				}
				if mode == "invitation" {
					in.Targets = []agent.Target{ds}
					in.Review = &ReviewPlan{Target: unpinned}
				}
				_, err = svc.Start(t.Context(), in)
			}
			svc.Wait()
			if !errors.Is(err, errUnverifiedLogin) || probes != 0 || len(calls) != 0 || !reflect.DeepEqual(store.State(), before) {
				t.Fatalf("unpinned %s: probes=%d calls=%d error=%v", mode, probes, len(calls), err)
			}
		})
	}
}

func TestFreshNativeSendPinsVerifiedLogin(t *testing.T) {
	for _, mode := range []string{"verified", "unknown", "changed"} {
		t.Run(mode, func(t *testing.T) {
			store := mustOpen(t, t.TempDir())
			project := store.State().Projects[0]
			probes := 0
			entered := make(chan agent.Request, 2)
			probe := historyLoginProbe{
				current: func(_ context.Context, target agent.Target, id, folder string) (string, error) {
					probes++
					if target != (agent.Target{Route: "codex"}) || id != project.ID || folder != project.Folder {
						t.Fatal("probe did not use the selected project and connector")
					}
					if mode == "unknown" {
						return "", nil
					}
					return historyLogin, nil
				},
				runFunc: func(_ context.Context, q agent.Request, emit func(agent.Progress)) (agent.Result, error) {
					entered <- q
					if mode == "changed" && q.Target != historyCodex {
						t.Error("execution could follow the changed active login")
					}
					if mode == "changed" {
						return agent.Result{}, errors.New("当前登录已变化")
					}
					emit(agent.Progress{Delta: "确认过的回答"})
					return agent.Result{}, nil
				},
			}
			service := NewService(store, probe, nil)
			in := Send{ProjectID: project.ID, Prompt: "本次问题", Targets: []agent.Target{{Route: "codex"}}}
			before := store.State()
			id, err := service.Start(t.Context(), in)
			service.Wait()
			after := store.State()
			if mode == "unknown" {
				if err == nil || probes != 1 || len(entered) != 0 || !reflect.DeepEqual(before, after) {
					t.Fatalf("unknown identity was accepted, err=%v probes=%d dispatches=%d", err, probes, len(entered))
				}
				return
			}
			if err != nil || probes != 1 || len(entered) != 1 {
				t.Fatalf("fresh request did not verify and dispatch once, err=%v probes=%d dispatches=%d", err, probes, len(entered))
			}
			req := <-entered
			reply := after.Chats[0].Turns[0].Replies[0]
			if req.Target != historyCodex || reply.Target != historyCodex || in.Targets[0].LoginID != "" ||
				(reply.Status == "failed") != (mode == "changed") {
				t.Fatalf("verified account was not pinned through dispatch and storage: req=%+v reply=%+v", req.Target, reply)
			}
			if mode == "verified" {
				in.ChatID, in.Targets = id, []agent.Target{historyCodex}
				if _, err := service.Start(t.Context(), in); err != nil {
					t.Fatal(err)
				}
				service.Wait()
				if len(entered) != 1 {
					t.Fatal("follow-up did not dispatch exactly once")
				}
				if req := <-entered; probes != 1 || req.Target != historyCodex || req.NativeID != "" || len(req.Messages) != 3 {
					t.Fatalf("pinned anonymous account cannot continue without a native thread: %+v", req)
				}
			}
		})
	}
}

func TestNativeHistoryUsesEnabledAccountForTheSameLogin(t *testing.T) {
	for _, mode := range []string{"implicit", "named-only", "both", "another-account", "disabled"} {
		t.Run(mode, func(t *testing.T) {
			store := mustOpen(t, t.TempDir())
			project := store.State().Projects[0].ID
			named := agent.Target{Route: "codex", AccountID: historyLogin}
			other := agent.Target{Route: "codex", AccountID: strings.Repeat("b", 32)}
			for i, target := range []agent.Target{named, other} {
				if err := store.SaveAccount(target, []string{"账号甲", "账号乙"}[i], false); err != nil {
					t.Fatal(err)
				}
			}
			var links []string
			switch mode {
			case "named-only":
				links = []string{named.CredentialSlot()}
			case "both":
				links = []string{named.CredentialSlot(), historyCodex.CredentialSlot()}
			case "another-account":
				links = []string{other.CredentialSlot()}
			case "disabled":
				links = []string{}
			}
			if links != nil {
				if err := store.SaveAgentLinks("codex", links, false); err != nil {
					t.Fatal(err)
				}
			}
			item := agent.Session{Title: "原会话", Target: historyCodex, NativeID: "thread", Version: historyCheckpoint("codex", "last"), Preview: "原文"}
			if mode == "another-account" || mode == "disabled" {
				assertRefusedReopen(t, store, item)
				return
			}
			if err := store.CheckImport(project, item); err != nil {
				t.Fatal(err)
			}
			opened, err := store.Import(project, item)
			want := item
			if mode == "named-only" {
				want.Target = named
			}
			if err != nil || opened.Origin == nil || !reflect.DeepEqual(*opened.Origin, want) {
				t.Fatalf("history selected the wrong account: origin=%+v err=%v", opened.Origin, err)
			}
			checkFollowup(t, store, want)
			if mode == "named-only" {
				// Enable another eligible slot and remove the one this chat
				// actually used. The new slot cannot revive an old binding.
				if err := store.SaveAgentLinks("codex", []string{historyCodex.CredentialSlot(), named.CredentialSlot()}, false); err != nil {
					t.Fatal(err)
				}
				if err := store.RemoveAccount(named); err != nil {
					t.Fatal(err)
				}
				item.Version = historyCheckpoint("codex", "next")
				assertRefusedReopen(t, store, item)
				before := store.State()
				service := NewService(store, runFunc(func(context.Context, agent.Request, func(agent.Progress)) (agent.Result, error) {
					t.Error("revoked account allowed a follow-up")
					return agent.Result{}, nil
				}), nil)
				_, err := service.Start(t.Context(), Send{ProjectID: project, ChatID: opened.ID, Targets: []agent.Target{named}, Prompt: "继续"})
				service.Wait()
				if err == nil || !reflect.DeepEqual(store.State(), before) {
					t.Fatal("follow-up restored a removed account or changed history", err)
				}
			}
		})
	}
}

func TestNativeHistoryReopenKeepsLocalAuthors(t *testing.T) {
	for _, existingReply := range []bool{false, true} {
		name := "untouched-origin"
		if existingReply {
			name = "local-answer"
		}
		t.Run(name, func(t *testing.T) {
			store := mustOpen(t, t.TempDir())
			project := store.State().Projects[0].ID
			anonymous := agent.Target{Route: "codex", LoginID: historyLogin, Model: "original-model"}
			named := anonymous.NativeLogin()
			imported := agent.Session{Target: anonymous, NativeID: "thread", Version: historyCheckpoint("codex", "first"), Title: "原会话", Preview: "保留原文",
				Messages: []agent.Message{{Role: "user", Content: "原问题"}, {Role: "assistant", Content: "原文"}}}
			chat, err := store.Import(project, imported)
			if err != nil {
				t.Fatal(err)
			}
			incoming := imported
			if existingReply {
				checkFollowup(t, store, imported)
				incoming.Version = historyCheckpoint("codex", "next")
			}
			if err := store.SaveAccount(named, "原账号", false); err != nil {
				t.Fatal(err)
			}
			if err := store.SaveAgentLinks("codex", []string{named.CredentialSlot()}, false); err != nil {
				t.Fatal(err)
			}
			if existingReply {
				assertRefusedReopen(t, store, incoming)
				return
			}

			before := store.State().Chats[0]
			target, err := store.PreviewImport(project, "", incoming)
			if err != nil || target != named || !reflect.DeepEqual(store.State().Chats[0], before) {
				t.Fatalf("preview did not resolve the enabled account without mutation: %+v, %v", target, err)
			}
			reopened, err := store.Import(project, incoming)
			if err != nil || reopened.ID != chat.ID || reopened.Origin == nil || reopened.Origin.Target != named ||
				reopened.Title != before.Title || reopened.Updated != before.Updated || reopened.Origin.Preview != before.Origin.Preview ||
				!reflect.DeepEqual(reopened.Origin.Messages, before.Origin.Messages) {
				t.Fatalf("reopen lost origin content or the chat ID: %+v, %v", reopened, err)
			}
			incoming.Target = named
			checkFollowup(t, store, incoming)
		})
	}
}
