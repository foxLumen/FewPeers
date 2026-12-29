package workbench

import (
	"context"
	"errors"
	"strings"
	"testing"

	"fewpeers/internal/agent"
)

func TestRetryRetainsPartialAcrossDeniedLoginAndRestart(t *testing.T) {
	for _, judge := range []bool{false, true} {
		dir := t.TempDir()
		store := mustOpen(t, dir)
		ctx := context.Background()
		login := agent.Target{Route: "codex", AccountID: strings.Repeat("a", 32)}
		if err := store.SaveAccount(login, "工作", false); err != nil {
			t.Fatal(err)
		}
		first := true
		svc := NewService(store, runFunc(func(ctx context.Context, req agent.Request, emit func(agent.Progress)) (agent.Result, error) {
			if req.Target == ds || req.Target == google {
				emit(agent.Progress{Delta: "已完成"})
				return agent.Result{}, nil
			}
			emit(agent.Progress{Action: "连接本机助手"})
			if first {
				emit(agent.Progress{Delta: "保留这一段", Document: &agent.Material{Name: "草稿.md", Text: "内容"}})
				return agent.Result{}, errors.New("中断")
			}
			return agent.Result{}, errors.New("账号已切换")
		}), nil)
		in := question(store, login)
		if judge {
			in = question(store, ds, google)
		}
		chatID, err := svc.Start(ctx, in)
		if err != nil {
			t.Fatal(err)
		}
		svc.Wait()
		turn := store.State().Chats[0].Turns[0]
		if judge {
			review := Review{ChatID: chatID, TurnID: turn.ID, Target: login, Criteria: "原标准",
				ExpectedReplies: []string{turn.Replies[0].ID, turn.Replies[1].ID}}
			if err = svc.Judge(ctx, review); err != nil {
				t.Fatal(err)
			}
			svc.Wait()
		}
		first = false
		if judge {
			turn = store.State().Chats[0].Turns[0]
			err = svc.Judge(ctx, Review{ChatID: chatID, TurnID: turn.ID, RetryReplyID: turn.Judge.ID,
				ExpectedReplies: []string{turn.Replies[0].ID, turn.Replies[1].ID},
				Target:          agent.Target{Route: "grok", LoginID: historyLogin}, Criteria: "新标准"})
		} else {
			err = svc.Retry(ctx, chatID, turn.Replies[0].ID)
		}
		if err != nil {
			t.Fatal(err)
		}
		svc.Wait()
		store.Close()
		reopened := mustOpen(t, dir)
		turn = reopened.State().Chats[0].Turns[0]
		result := turn.Replies[0]
		if judge {
			result = *turn.Judge
			if turn.Criteria != "原标准" {
				t.Fatal("lost earlier review criteria")
			}
		}
		if result.Status != "failed" || !strings.Contains(result.Error, "账号已切换") || result.Text != "保留这一段" || len(result.Documents) != 1 || result.Target != login {
			t.Fatalf("lost partial on rejected retry: %+v", result)
		}
	}
}

func TestExternalAccountsCannotShareOneLogin(t *testing.T) {
	first, second := agent.Target{Route: "codex"}, agent.Target{Route: "codex"}
	first.AccountID = strings.Repeat("a", 32)
	second.AccountID = strings.Repeat("b", 32)
	second.Model = "other"
	if checkSend(Send{Prompt: "校验", Targets: []agent.Target{first, second}}) == nil {
		t.Fatal("two conflicting system logins in one batch")
	}
	if checkSend(Send{Prompt: "校验", Targets: []agent.Target{first, ds}, Review: &ReviewPlan{Target: second}}) == nil {
		t.Fatal("judge requires different login")
	}
	second.AccountID = first.AccountID
	if err := checkSend(Send{Prompt: "校验", Targets: []agent.Target{first, second}}); err != nil {
		t.Fatal(err)
	}
}

func TestProcessExitDuringRetryRetainsDocument(t *testing.T) {
	dir := t.TempDir()
	store := mustOpen(t, dir)
	err := store.change(func(state *State) error {
		old := Reply{Target: ds, Text: "上次正文", Documents: []agent.Material{{Name: "plan.txt", Text: "草稿"}}}
		state.Chats = []Chat{{ID: newID(), Title: "接续", ProjectID: state.Projects[0].ID, Turns: []Turn{{
			ID: newID(), Prompt: "问题", Replies: []Reply{{ID: newID(), Target: ds, Status: "running", Backup: backupOf(&old, "")}},
		}}}}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	store.Close()
	got := mustOpen(t, dir).State().Chats[0].Turns[0].Replies[0]
	if got.Backup != nil || got.Status != "stopped" || got.Text != "上次正文" || len(got.Documents) != 1 {
		t.Fatal(got)
	}
}

func TestInterruptedReplacementKeepsAttributionExactlyOnce(t *testing.T) {

	dir := t.TempDir()
	store := mustOpen(t, dir)
	if err := store.change(func(st *State) error {
		previous := Reply{Target: google, Status: "failed", ModelUsed: "old", At: 10, Text: "原文", InputTokens: 17}
		turn := Turn{ID: newID(), At: 10, Prompt: "问题", Replies: []Reply{{ID: newID(), Target: ds, Status: "done", Text: "回答"}}}
		backup := backupOf(&previous, "原要求")
		turn.rememberUsage(&previous, true)
		turn.Judge = &Reply{ID: newID(), Target: zai, Status: "running", At: 20, Backup: backup}
		st.Chats = []Chat{{ID: newID(), Title: "中断", ProjectID: st.Projects[0].ID, Turns: []Turn{turn}}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	store.Close()
	for i := 0; i < 2; i++ {
		store = mustOpen(t, dir)
		turn := store.State().Chats[0].Turns[0]
		if !turn.Judge.DisplayOnly || turn.Judge.Target != google || turn.Judge.Text != "原文" || turn.Criteria != "原要求" || turn.Judge.InputTokens != 0 || len(turn.PriorUsage) != 2 {
			t.Fatalf("recovery %v: %+v %+v", i, turn.Judge, turn.PriorUsage)
		}
		first, second := turn.PriorUsage[0], turn.PriorUsage[1]
		if first.At != 10 || first.InputTokens != 17 || first.Target != google || second.At != 20 || second.Target != zai || second.Status != "stopped" || second.Metrics.Requests != 0 {
			t.Fatal(turn.PriorUsage)
		}
		turn.beforeRetry(turn.Judge, true)
		if len(turn.PriorUsage) != 2 {
			t.Fatal("another retry copied the display record")
		}
		store.Close()
	}

}
