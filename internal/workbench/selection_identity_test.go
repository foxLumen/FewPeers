package workbench

import (
	"context"
	"slices"
	"strings"
	"testing"

	"fewpeers/internal/agent"
)

func TestCompareVerifiedSelections(t *testing.T) {
	id := strings.Repeat("a", 32)
	current := agent.Target{Route: "cursor", Model: "draft", LoginID: id, Effort: "low"}
	named := current.NativeLogin()
	other := named
	other.AccountID = strings.Repeat("b", 32)
	high := named
	high.Effort = "high"
	fast := named
	fast.ServiceTier = "fast"
	auto := agent.Target{Route: "cursor", Model: "auto"}
	if auto.WireChoice().Model != "auto" {
		t.Fatal("legacy Cursor CLI must still receive its original model ID")
	}
	for _, tc := range []struct {
		name string
		a, b agent.Target
		ok   bool
	}{
		{"same login", current, named, false},
		{"same ChatGPT subscription", agent.Target{Route: "codex", Model: "draft", Executor: "fewpeers", LoginID: id}, agent.Target{Route: "codex", Model: "draft", AccountID: id}, false},
		{"same Google subscription", agent.Target{Route: "antigravity", Model: "draft", Executor: "fewpeers", AccountID: id}, agent.Target{Route: "antigravity", Model: "draft", LoginID: id}, false},
		{"different effort through subscription", agent.Target{Route: "codex", Model: "draft", Executor: "fewpeers", LoginID: id, Effort: "low"}, agent.Target{Route: "codex", Model: "draft", AccountID: id, Effort: "high"}, true},
		{"same API different runner", agent.Target{Route: "glm", Model: "draft", Executor: "codex", AccountID: id}, agent.Target{Route: "glm", Model: "draft", AccountID: id}, true},
		{"different login", current, other, false},
		{"different effort", current, high, true},
		{"different speed", current, fast, true},
		{"auto alias", auto, agent.Target{Route: "cursor", Model: "default"}, false},
		{"unverified auto alias", auto, agent.Target{Route: "cursor", Model: "default", AccountID: id}, false},
		{"other provider", agent.Target{Route: "pi", Model: "auto"}, agent.Target{Route: "pi", Model: "default"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, in := range []Send{
				{Prompt: "比较", Targets: []agent.Target{tc.a, tc.b}},
				{Prompt: "预先评审", Targets: []agent.Target{tc.b}, Review: &ReviewPlan{Target: tc.a}},
			} {
				if err := checkSend(in); (err == nil) != tc.ok {
					t.Errorf("expected allowed=%v, got %v", tc.ok, err)
				}
			}
		})
	}
}

func TestAppendReviewOncePerVerifiedSelection(t *testing.T) {
	id := strings.Repeat("a", 32)
	current := agent.Target{Route: "codex", Model: "draft", LoginID: id, Effort: "low"}
	named := current.NativeLogin()
	cursor := agent.Target{Route: "cursor", Model: "draft", LoginID: id, ServiceTier: "fast"}
	for _, tc := range []struct {
		name         string
		first, alias agent.Target
	}{
		{"current then named", current, named},
		{"named then current", named, current},
		{"cursor auto", agent.Target{Route: "cursor", Model: "auto", LoginID: id}, agent.Target{Route: "cursor", Model: "default", LoginID: id}},
		{"cursor speed", cursor, agent.Target{Route: "cursor", Model: "draft-fast", AccountID: id}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := mustOpen(t, t.TempDir())
			for _, target := range []agent.Target{tc.first, tc.alias} {
				if target.AccountID != "" {
					if err := store.SaveAccount(target, "本人", false); err != nil {
						t.Fatal(err)
					}
				}
			}
			var ran []agent.Target
			service := NewService(store, runFunc(func(_ context.Context, req agent.Request, emit func(agent.Progress)) (agent.Result, error) {
				ran = append(ran, req.Target)
				emit(agent.Progress{Delta: "完成"})
				return agent.Result{}, nil
			}), nil)
			ctx := context.Background()
			chat, err := service.Start(ctx, question(store, ds))
			if err != nil {
				t.Fatal(err)
			}
			service.Wait()
			answered := store.State().Chats[0].Turns[0]
			review := Review{ChatID: chat, TurnID: answered.ID, Target: tc.first,
				ExpectedReplies: []string{answered.Replies[0].ID}}
			if err := service.Judge(ctx, review); err != nil {
				t.Fatal(err)
			}
			service.Wait()
			before := store.State().Revision
			review.Target = tc.alias
			err = service.Judge(ctx, review)
			service.Wait()
			if err == nil || !strings.Contains(err.Error(), "已有这位评审者") || store.State().Revision != before ||
				!slices.Equal(ran, []agent.Target{ds, tc.first}) {
				t.Fatalf("duplicate review should stop before persistence or dispatch: err=%v, calls=%v", err, ran)
			}
			// Identical login does not grant the other slot access.
			if err := store.SaveAgentLinks(tc.first.Platform(), []string{tc.first.CredentialSlot()}, false); err != nil {
				t.Fatal(err)
			}
			review.Target.Effort = "high"
			if tc.first.CredentialSlot() != tc.alias.CredentialSlot() {
				err = service.Judge(ctx, review)
				service.Wait()
				if err == nil || !strings.Contains(err.Error(), "未启用") || len(ran) != 2 {
					t.Fatalf("unlinked alias borrowed access: err=%v, calls=%v", err, ran)
				}
				if err := store.SaveAgentLinks(tc.first.Platform(), []string{tc.alias.CredentialSlot()}, false); err != nil {
					t.Fatal(err)
				}
			}
			if err := service.Judge(ctx, review); err != nil {
				t.Fatal(err)
			}
			service.Wait()
			turn := store.State().Chats[0].Turns[0]
			if !slices.Equal(ran, []agent.Target{ds, tc.first, review.Target}) ||
				turn.Judge.Target != tc.first || len(turn.ExtraJudges) != 1 || turn.ExtraJudges[0].Target != review.Target {
				t.Fatalf("lost original slot, model or effort: %v", ran)
			}
		})
	}
}
