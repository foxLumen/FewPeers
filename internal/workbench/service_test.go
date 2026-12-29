package workbench

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"fewpeers/internal/agent"
)

type runFunc func(context.Context, agent.Request, func(agent.Progress)) (agent.Result, error)

func (f runFunc) Run(c context.Context, q agent.Request, emit func(agent.Progress)) (agent.Result, error) {
	return f(c, q, emit)
}

var (
	chatGPT = historyCodex
	ds      = agent.Target{Route: "deepseek", Model: "ds"}
	google  = agent.Target{Route: "gemini", Model: "flash"}
	zai     = agent.Target{Route: "glm", Model: "glm"}
)

func question(s *Store, targets ...agent.Target) Send {
	return Send{ProjectID: s.State().Projects[0].ID, Prompt: "给活动制定方案", Targets: targets, Files: []agent.Material{{Name: "预算.txt", Text: "一万元"}}}
}

func TestIndependentCandidatesThenJudge(t *testing.T) {
	store := mustOpen(t, t.TempDir())
	barrier := make(chan agent.Request, 4)
	release := make(chan struct{})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	svc := NewService(store, runFunc(func(ctx context.Context, q agent.Request, emit func(agent.Progress)) (agent.Result, error) {
		barrier <- q
		select {
		case <-ctx.Done():
			return agent.Result{}, ctx.Err()
		case <-release:
		}
		if q.Target == google {
			return agent.Result{}, errors.New("服务维护中")
		}
		emit(agent.Progress{Action: "文档"})
		emit(agent.Progress{Delta: "我的答案 " + q.Target.Route})
		emit(agent.Progress{Document: &agent.Material{Name: "提案.md", Text: "计划-" + q.Target.Route}})
		return agent.Result{NativeID: "unique-" + q.Target.Route, Model: "actual", InputTokens: 32}, nil
	}), nil)
	in := question(store, ds, zai, google)
	id, err := svc.Start(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		select {
		case q := <-barrier:
			if len(q.Messages) != 1 || q.Messages[0].Content != in.Prompt || q.NativeID != "" || q.Files[0].Text != "一万元" {
				t.Fatal(q)
			}
		case <-ctx.Done():
			t.Fatal("tasks did not start concurrently")
		}
	}
	in.ChatID = id
	if _, err := svc.Start(ctx, in); err == nil {
		t.Fatal("double writer")
	}
	openTurn := store.State().Chats[0].Turns[0]
	turnID := openTurn.ID
	if err := svc.Judge(ctx, Review{ChatID: id, TurnID: turnID, Target: chatGPT,
		ExpectedReplies: []string{openTurn.Replies[0].ID}}); !errors.Is(err, errBusy) {
		t.Fatalf("expected a busy conversation: %v", err)
	}
	close(release)
	svc.Wait()
	turn := store.State().Chats[0].Turns[0]
	if len(turn.Replies) != 3 || turn.Replies[0].Status != "done" || turn.Replies[1].Text != "我的答案 glm" || turn.Replies[2].Status != "failed" || turn.Replies[0].InputTokens != 32 {
		t.Fatal(turn)
	}
	review := Review{ChatID: id, TurnID: turnID, Target: chatGPT, Criteria: "核对总预算",
		ExpectedReplies: []string{turn.Replies[0].ID, turn.Replies[1].ID}}
	if err := svc.Judge(ctx, review); err != nil {
		t.Fatal(err)
	}
	svc.Wait()
	q := <-barrier
	if q.Target != chatGPT || q.NativeID != "" || len(q.Messages) != 1 || len(q.Files) != 1 {
		t.Fatal(q)
	}
	prompt := q.Messages[0].Content
	for _, required := range []string{"核对总预算", "给活动制定方案", "计划-deepseek", "我的答案 glm", "A", "B"} {
		if !strings.Contains(prompt, required) {
			t.Errorf("missing %s in %s", required, prompt)
		}
	}
	if strings.Contains(prompt, "服务维护中") || strings.Contains(prompt, "unique-deepseek") {
		t.Fatal("leaking provider metadata", prompt)
	}
	if err := svc.Judge(ctx, review); err == nil {
		t.Fatal("double charge")
	}
	if judged := store.State().Chats[0].Turns[0]; judged.Judge.Status != "done" || judged.Criteria != "核对总预算" {
		t.Fatal("not saved")
	}
}

func TestNativeResumeAndExplicitHandoff(t *testing.T) {
	store := mustOpen(t, t.TempDir())
	calls := make(chan agent.Request, 4)
	svc := NewService(store, runFunc(func(c context.Context, q agent.Request, emit func(agent.Progress)) (agent.Result, error) {
		calls <- q
		emit(agent.Progress{Delta: "只给 A 的回复"})
		return agent.Result{NativeID: "private-id", NativeVersion: historyCheckpoint("codex", "latest")}, nil
	}), nil)
	ctx := context.Background()
	in := question(store, historyCodex)
	id, err := svc.Start(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	svc.Wait()
	<-calls
	follow := Send{ProjectID: in.ProjectID, ChatID: id, Prompt: "继续", Targets: []agent.Target{historyCodex}}
	if _, err := svc.Start(ctx, follow); err != nil {
		t.Fatal(err)
	}
	svc.Wait()
	r := <-calls
	if r.NativeID != "private-id" || len(r.Messages) != 1 || r.Messages[0].Content != "继续" || len(r.Files) != 0 {
		t.Fatalf("repeated context %+v", r)
	}
	follow.Targets = []agent.Target{zai}
	if _, err := svc.Start(ctx, follow); err == nil {
		t.Fatal("switched provider silently")
	}
	handoff := Send{ProjectID: in.ProjectID, SourceID: id, Prompt: "润色第二段", Context: "选定的单段", Targets: []agent.Target{zai}}
	copyID, err := svc.Start(ctx, handoff)
	if err != nil || id == copyID {
		t.Fatal(copyID, err)
	}
	svc.Wait()
	r = <-calls
	if r.NativeID != "" || len(r.Messages) != 1 || !strings.Contains(r.Messages[0].Content, "选定的单段") || strings.Contains(r.Messages[0].Content, "只给 A") || len(r.Files) > 0 {
		t.Fatal("implicit transfer", r)
	}
	snap := store.State()
	if snap.chat(copyID).SourceID != id || len(snap.chat(id).Turns) != 2 {
		t.Fatal("damaged lineage")
	}
	other, err := store.SaveProject(Project{Name: "其他"})
	if err != nil {
		t.Fatal(err)
	}
	handoff.ProjectID = other.ID
	if _, err := svc.Start(ctx, handoff); err == nil {
		t.Fatal("cross-project injection")
	}
}

func TestFollowUpInParallelKeepsEachHistorySeparate(t *testing.T) {
	store := mustOpen(t, t.TempDir())
	calls := make(chan agent.Request, 8)
	svc := NewService(store, runFunc(func(c context.Context, q agent.Request, emit func(agent.Progress)) (agent.Result, error) {
		calls <- q
		emit(agent.Progress{Delta: "单独结果-" + q.Target.Route})
		return agent.Result{}, nil
	}), nil)
	ctx := context.Background()
	in := question(store, ds, zai)
	id, err := svc.Start(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	svc.Wait()
	<-calls
	<-calls
	in.ChatID = id
	in.Prompt = "你前面建议的方案呢"
	in.Files = nil
	if _, err := svc.Start(ctx, in); err != nil {
		t.Fatal(err)
	}
	svc.Wait()
	for range 2 {
		q := <-calls
		if len(q.Messages) != 3 || !strings.Contains(q.Messages[0].Content, "一万元") || q.Messages[1].Content != "单独结果-"+q.Target.Route || q.Messages[2].Content != in.Prompt {
			t.Fatal(q)
		}
	}
	if err := svc.Judge(ctx, Review{ChatID: id, TurnID: "missing", Target: google}); err == nil {
		t.Fatal("no turn")
	}
}

func TestCancelAndRetry(t *testing.T) {
	store := mustOpen(t, t.TempDir())
	first := make(chan struct{})
	var once sync.Once
	var events []Event
	var mu sync.Mutex
	svc := NewService(store, runFunc(func(ctx context.Context, q agent.Request, emit func(agent.Progress)) (agent.Result, error) {
		cancelled := false
		once.Do(func() {
			emit(agent.Progress{Delta: "未完成"})
			close(first)
			<-ctx.Done()
			cancelled = true
		})
		if cancelled {
			return agent.Result{}, ctx.Err()
		}
		emit(agent.Progress{Delta: "好了"})
		return agent.Result{}, nil
	}), func(e Event) { mu.Lock(); events = append(events, e); mu.Unlock() })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	in := question(store, ds)
	id, err := svc.Start(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	<-first
	if !svc.Stop(id) {
		t.Fatal("stop refused")
	}
	svc.Wait()
	if svc.Stop(id) {
		t.Fatal("stale cancellation")
	}
	turn := store.State().Chats[0].Turns[0]
	r := turn.Replies[0]
	if r.Status != "stopped" || r.Text != "未完成" || len(events) < 2 {
		t.Fatal(r, len(events))
	}
	if err := svc.Judge(ctx, Review{ChatID: id, TurnID: turn.ID, Target: google}); err == nil {
		t.Fatal("insufficient results")
	}
	if err := svc.Retry(ctx, id, r.ID); err != nil {
		t.Fatal(err)
	}
	svc.Wait()
	got := store.State().Chats[0].Turns[0].Replies[0]
	if got.Status != "done" || got.Text != "好了" || got.ID == r.ID {
		t.Fatal(got)
	}
	if err := svc.Retry(ctx, id, got.ID); err == nil {
		t.Fatal("retried success")
	}
}

func TestInvalidRequestsNoSession(t *testing.T) {
	store := mustOpen(t, t.TempDir())
	svc := NewService(store, runFunc(func(context.Context, agent.Request, func(agent.Progress)) (agent.Result, error) {
		t.Error("runner invoked")
		return agent.Result{}, nil
	}), nil)
	in := question(store, ds)
	for i, mutate := range []func(*Send){
		func(x *Send) { x.ProjectID = "missing" }, func(x *Send) { x.Prompt = " " },
		func(x *Send) { x.Targets = nil }, func(x *Send) { x.Targets = []agent.Target{ds, ds} },
		func(x *Send) { x.Targets = []agent.Target{{Route: "unknown"}} },
		func(x *Send) { x.Targets = []agent.Target{{Route: "codex", Model: "--config"}} },
		func(x *Send) { x.Files = []agent.Material{{Name: "../file", Text: "x"}} },
		func(x *Send) { x.Targets = []agent.Target{ds, zai, google, chatGPT, {Route: "pi"}} },
		func(x *Send) { x.ChatID = "unknown" },
	} {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			bad := in
			mutate(&bad)
			if _, err := svc.Start(context.Background(), bad); err == nil {
				t.Error("invalid request accepted")
			}
		})
	}
	if len(store.State().Chats) != 0 {
		t.Error("bad requests persisted")
	}
}

func TestHistoryStopsAtFirstOverflow(t *testing.T) {
	answer := Reply{Target: ds, Status: "done", Text: "结论"}
	makeTurn := func(prompt string) Turn { return Turn{Prompt: prompt, Replies: []Reply{answer}} }
	c := &Chat{Turns: []Turn{makeTurn("已失效的旧约定"), makeTurn(strings.Repeat("新", historyBudget)), makeTurn("最近"), makeTurn("现在")}}
	req, err := buildRequest(c, 3, answer, "")
	if err != nil || len(req.Messages) != 3 || req.Messages[0].Content != "最近" {
		t.Error("history boundary skipped", err, len(req.Messages))
	}
	if _, err = buildRequest(c, 2, answer, ""); err == nil {
		t.Error("silently dropped latest oversized turn")
	}
}

func TestCursorFastWireTargetCannotBeInvitedTwice(t *testing.T) {
	first := agent.Target{Route: "cursor", Model: "test-high-fast"}
	second := agent.Target{Route: "cursor", Model: "test-high", ServiceTier: "fast"}
	if err := checkTeam([]agent.Target{first, second}); err == nil {
		t.Fatal("same Cursor request sent twice")
	}
	second.ServiceTier = ""
	if err := checkTeam([]agent.Target{first, second}); err != nil {
		t.Fatal("ordinary and fast should differ", err)
	}
}
