package workbench

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"fewpeers/internal/agent"
)

func TestPermissionBoundToOneDispatchAndRetryUsage(t *testing.T) {
	dir := t.TempDir()
	store := mustOpen(t, dir)
	ctx := context.Background()
	var requests []agent.Request
	service := NewService(store, runFunc(func(_ context.Context, req agent.Request, emit func(agent.Progress)) (agent.Result, error) {
		requests = append(requests, req)
		if len(requests) == 1 {
			emit(agent.Progress{Action: "准备", Delta: "  "})
			time.Sleep(8 * time.Millisecond)
			emit(agent.Progress{Document: &agent.Material{Name: "草稿.md", Text: "部分内容"}})
			read, write, cost := 5, 0, 0.03
			return agent.Result{Model: "actual", InputTokens: 8, Metrics: agent.Metrics{
				Requests: 2, CacheRead: &read, CacheWrite: &write, PairedInput: 8, PairedRead: 5, CostUSD: &cost, ModelMS: 3,
				InputKnown: true, OutputKnown: true,
			}}, errors.New("临时中断")
		}
		emit(agent.Progress{Delta: "已完成"})
		return agent.Result{InputTokens: 7, OutputTokens: 2, Metrics: agent.Metrics{Requests: 1}}, nil
	}), nil)
	in := question(store, ds)
	reject := func() {
		t.Helper()
		before := store.State().Revision
		if _, err := service.Start(ctx, in); err == nil {
			t.Fatal("unauthorized dispatch")
		}
		service.Wait()
		if store.State().Revision != before {
			t.Fatal("rejected request changed state")
		}
	}
	in.Permission = "unexpected"
	reject()
	in.Permission = "full"
	reject()
	in.FullConfirmed = true
	id, err := service.Start(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	service.Wait()
	first := store.State().Chats[0].Turns[0].Replies[0]
	if len(requests) != 1 || requests[0].Permission != "full" || first.Status != "failed" || first.At == 0 || first.Metrics.FirstTokenMS < 7 ||
		first.Metrics.DurationMS < first.Metrics.FirstTokenMS || first.Metrics.ModelMS != 3 {
		t.Errorf("incorrect permission or latency %+v", first)
	}
	in.ChatID, in.FullConfirmed = id, false
	reject()
	if err := service.Retry(ctx, id, first.ID); err != nil {
		t.Fatal(err)
	}
	service.Wait()
	if len(requests) != 2 || requests[1].Permission != "readonly" || requests[1].ReplyID == first.ID {
		t.Fatal("retry reused full access")
	}
	in.Permission = ""
	if _, err := service.Start(ctx, in); err != nil {
		t.Fatal(err)
	}
	service.Wait()
	if requests[2].Permission != "readonly" || len(requests[2].Messages) != 3 || requests[2].Messages[1].Content != "已完成" {
		t.Fatal("follow-up inherited permission or partial answer")
	}
	handoff := Send{ProjectID: in.ProjectID, SourceID: id, Context: "只交接选段", Prompt: "接着做", Permission: "smart", Targets: []agent.Target{google}}
	if _, err := service.Start(ctx, handoff); err != nil {
		t.Fatal(err)
	}
	service.Wait()
	last := requests[3]
	if last.Permission != "smart" || last.ChatID == id || len(last.Messages) != 1 || !strings.Contains(last.Messages[0].Content, "只交接选段") ||
		strings.Contains(last.Messages[0].Content, "已完成") || len(last.Files) != 0 {
		t.Fatal("incorrect handoff scope")
	}
	store.Close()
	turn := mustOpen(t, dir).State().Chats[0].Turns[0]
	if len(turn.PriorUsage) != 1 {
		t.Fatalf("old usage lost or duplicated: %+v", turn.PriorUsage)
	}
	prior, current := turn.PriorUsage[0], turn.Replies[0]
	if prior.Review || prior.At != first.At || prior.Target != ds || prior.InputTokens != 8 || prior.ModelUsed != "actual" ||
		prior.Metrics.Requests != 2 || !prior.Metrics.OutputKnown || prior.Metrics.CostUSD == nil || *prior.Metrics.CostUSD != 0.03 ||
		prior.Metrics.CacheRead == nil || *prior.Metrics.CacheRead != 5 || prior.Metrics.CacheWrite == nil || *prior.Metrics.CacheWrite != 0 ||
		current.Metrics.Requests != 1 || current.Metrics.CostUSD != nil || current.Metrics.CacheRead != nil || current.InputTokens != 7 || current.OutputTokens != 2 {
		t.Fatal("usage was merged incorrectly")
	}
}

func TestNoNewReviewContentPreservesUsageUnderOriginalAccounts(t *testing.T) {
	dir := t.TempDir()
	store := mustOpen(t, dir)
	old, replacement := google, google
	old.AccountID, replacement.AccountID = strings.Repeat("a", 32), strings.Repeat("b", 32)
	for _, target := range []agent.Target{old, replacement} {
		if err := store.SaveAccount(target, target.AccountID[:1], false); err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	service := NewService(store, runFunc(func(_ context.Context, req agent.Request, emit func(agent.Progress)) (agent.Result, error) {
		switch req.Target {
		case old:
			emit(agent.Progress{Delta: "原意见"})
			return agent.Result{Model: "old", InputTokens: 11, Metrics: agent.Metrics{Requests: 1}}, errors.New("中断")
		case replacement:
			emit(agent.Progress{Action: "开始"})
			return agent.Result{Model: "new", InputTokens: 17, Metrics: agent.Metrics{Requests: 2}}, errors.New("拒绝")
		}
		emit(agent.Progress{Delta: "完整回答"})
		return agent.Result{}, nil
	}), nil)
	in := question(store, ds)
	in.Review = &ReviewPlan{Target: old, Criteria: "初始"}
	id, err := service.Start(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	service.Wait()
	if err := store.change(func(st *State) error {
		turn := &st.Chats[0].Turns[0]
		turn.At -= 24 * 60 * 60 * 1000
		turn.Replies[0].At = turn.At
		turn.Judge.At = turn.At
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	turn := store.State().Chats[0].Turns[0]
	review := Review{ChatID: id, TurnID: turn.ID, RetryReplyID: turn.Judge.ID,
		ExpectedReplies: []string{turn.Replies[0].ID}, Target: replacement, Criteria: "替换"}
	if err := service.Judge(ctx, review); err != nil {
		t.Fatal(err)
	}
	service.Wait()
	store.Close()
	turn = mustOpen(t, dir).State().Chats[0].Turns[0]
	if turn.Judge.Target != old || turn.Judge.Text != "原意见" || turn.Criteria != "初始" || turn.Judge.ModelUsed != "old" || turn.Judge.InputTokens != 0 ||
		turn.Judge.Metrics.Requests != 0 || len(turn.PriorUsage) != 2 {
		t.Fatalf("failed replacement lost attribution %+v %+v", turn.Judge, turn.PriorUsage)
	}
	first, second := turn.PriorUsage[0], turn.PriorUsage[1]
	if !turn.Judge.DisplayOnly || first.At != turn.At || second.At <= turn.At || first.Status != "failed" || second.Status != "failed" {
		t.Fatalf("display copy attributed as a third attempt: %+v %+v", turn.Judge, turn.PriorUsage)
	}
	if first.Target != old || !first.Review || first.InputTokens != 11 || first.Metrics.Requests != 1 || second.Target != replacement ||
		!second.Review || second.InputTokens != 17 || second.Metrics.Requests != 2 || second.ModelUsed != "new" || second.Metrics.FirstTokenMS != 0 {
		t.Fatal("charged a different account")
	}
}

func TestRetryOneExtraReviewerNeverRepeatsOtherWork(t *testing.T) {
	store := mustOpen(t, t.TempDir())
	ctx := context.Background()
	var calls, attempts atomic.Int32
	service := NewService(store, runFunc(func(_ context.Context, req agent.Request, emit func(agent.Progress)) (agent.Result, error) {
		calls.Add(1)
		if req.Target == zai {
			if !req.Review || req.Permission != "readonly" || req.NativeID != "" || !strings.Contains(req.Messages[0].Content, "查证") || strings.Contains(req.Messages[0].Content, "原评审") {
				t.Error("bad additional review request")
			}
			if attempts.Add(1) == 1 {
				emit(agent.Progress{Delta: "未完成"})
				return agent.Result{InputTokens: 9, Metrics: agent.Metrics{Requests: 1}}, errors.New("临时中断")
			}
			emit(agent.Progress{Delta: "新意见"})
		} else if req.Target == google {
			emit(agent.Progress{Delta: "原评审"})
		} else {
			emit(agent.Progress{Delta: "全部完成"})
		}
		return agent.Result{}, nil
	}), nil)
	in := question(store, ds)
	in.Review = &ReviewPlan{Target: google, More: []agent.Target{zai}, Criteria: "查证"}
	id, err := service.Start(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	service.Wait()
	turn := store.State().Chats[0].Turns[0]
	original, failed := turn.Judge.ID, turn.ExtraJudges[0].ID
	if err := service.Retry(ctx, id, original); err == nil {
		t.Fatal("repeated a completed review")
	}
	retry := Review{ChatID: id, TurnID: turn.ID, RetryReplyID: failed,
		ExpectedReplies: []string{turn.Replies[0].ID}, Target: zai}
	if err := service.Judge(ctx, retry); err != nil {
		t.Fatal(err)
	}
	service.Wait()
	turn = store.State().Chats[0].Turns[0]
	if turn.Judge.ID != original || turn.ExtraJudges[0].ID == failed || turn.ExtraJudges[0].Text != "新意见" || turn.Criteria != "查证" ||
		calls.Load() != 4 || len(turn.PriorUsage) != 1 || !turn.PriorUsage[0].Review || turn.PriorUsage[0].Target != zai || turn.PriorUsage[0].InputTokens != 9 {
		t.Fatal("retry failed to isolate one reviewer and its usage")
	}
}

func TestUnwrittenMetricsAreNotMutableThroughNotificationsOrState(t *testing.T) {
	cost, cache := 0.25, 4
	terminal := Reply{ID: "pending", Status: "done", Metrics: agent.Metrics{CostUSD: &cost, CacheRead: &cache}}
	unsaved := notSaved(terminal)
	*unsaved.Metrics.CostUSD = 0
	*unsaved.Metrics.CacheRead = 0
	if *terminal.Metrics.CostUSD != 0.25 || *terminal.Metrics.CacheRead != 4 {
		t.Fatal("an unsaved snapshot mutated pending usage")
	}
}

func TestSameAccountRetryKeepsActualModelsSeparate(t *testing.T) {
	store := mustOpen(t, t.TempDir())
	ctx := context.Background()
	var attempt int
	service := NewService(store, runFunc(func(_ context.Context, _ agent.Request, emit func(agent.Progress)) (agent.Result, error) {
		attempt++
		if attempt == 1 {
			emit(agent.Progress{Delta: "原文"})
			return agent.Result{Model: "first-model", InputTokens: 12}, errors.New("中断")
		}
		return agent.Result{Model: "second-model", InputTokens: 7}, errors.New("未返回正文")
	}), nil)
	id, err := service.Start(ctx, question(store, chatGPT))
	if err != nil {
		t.Fatal(err)
	}
	service.Wait()
	original := store.State().Chats[0].Turns[0].Replies[0]
	if err := service.Retry(ctx, id, original.ID); err != nil {
		t.Fatal(err)
	}
	service.Wait()
	turn := store.State().Chats[0].Turns[0]
	if !turn.Replies[0].DisplayOnly || turn.Replies[0].Text != "原文" || turn.Replies[0].ModelUsed != "first-model" || turn.Replies[0].InputTokens != 0 ||
		len(turn.PriorUsage) != 2 || turn.PriorUsage[0].InputTokens != 12 || turn.PriorUsage[1].InputTokens != 7 ||
		turn.PriorUsage[0].ModelUsed != "first-model" || turn.PriorUsage[1].ModelUsed != "second-model" {
		t.Fatal("attributed the failed retry to the previous model")
	}
}
