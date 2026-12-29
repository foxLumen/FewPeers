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

func TestPlannedReviewOneShotOnlyAfterAllAnswers(t *testing.T) {
	store := mustOpen(t, t.TempDir())
	q := question(store, ds, zai)
	q.Review = &ReviewPlan{Target: google, Criteria: "检查交接风险"}
	q.Context = "同一段上下文"
	var finished, judges atomic.Int32
	received := make(chan struct{}, 2)
	finish := make(chan struct{}, 2)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	service := NewService(store, runFunc(func(ctx context.Context, req agent.Request, emit func(agent.Progress)) (agent.Result, error) {
		body := req.Messages[len(req.Messages)-1].Content
		if req.Target == google {
			if finished.Load() != 2 || len(req.Messages) != 1 || req.NativeID != "" ||
				!strings.Contains(body, "候选 A") || !strings.Contains(body, "候选 B") ||
				!strings.Contains(body, "检查交接风险") || !strings.Contains(body, "同一段上下文") ||
				!strings.Contains(body, "草稿") || len(req.Files) != 1 {
				t.Error("unexpected judge scope or order")
			}
			judges.Add(1)
			emit(agent.Progress{Delta: "评审结论"})
		} else {
			if strings.Contains(body, "检查交接风险") || strings.Contains(body, "评审结论") {
				t.Error("judge details leaked")
			}
			received <- struct{}{}
			select {
			case <-finish:
			case <-ctx.Done():
				return agent.Result{}, ctx.Err()
			}
			emit(agent.Progress{Delta: "独立答案"})
			emit(agent.Progress{Document: &agent.Material{Name: "草稿.md", Text: "草稿"}})
			finished.Add(1)
		}
		return agent.Result{}, nil
	}), nil)
	id, err := service.Start(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		select {
		case <-received:
		case <-ctx.Done():
			t.Fatal("not concurrent")
		}
	}
	first := store.State().Chats[0].Turns[0]
	if first.RequestedJudge == nil || *first.RequestedJudge != google || first.Judge != nil {
		t.Fatal("expected visible plan without a result")
	}
	close(finish)
	service.Wait()
	first = store.State().Chats[0].Turns[0]
	if first.RequestedJudge != nil || first.Judge == nil || first.Judge.Status != "done" || first.Judge.Text != "评审结论" || first.Criteria != "检查交接风险" {
		t.Fatal("missing review")
	}
	q.ChatID = id
	q.Review = nil
	q.Prompt = "继续"
	if _, err := service.Start(ctx, q); err != nil {
		t.Fatal(err)
	}
	service.Wait()
	if judges.Load() != 1 || store.State().Chats[0].Turns[1].Judge != nil {
		t.Error("review repeated without consent")
	}
}

func TestPlannedReviewNeverOnFailureStopRetryOrRestart(t *testing.T) {
	for _, mode := range []string{"failure", "stop"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			s := mustOpen(t, dir)
			q := question(s, ds, zai, chatGPT)
			q.Review = &ReviewPlan{Target: google}
			var fails, judges atomic.Int32
			entered := make(chan struct{})
			service := NewService(s, runFunc(func(ctx context.Context, req agent.Request, emit func(agent.Progress)) (agent.Result, error) {
				if req.Target == google {
					judges.Add(1)
				}
				if req.Target == chatGPT && fails.Add(1) == 1 {
					close(entered)
					if mode == "stop" {
						<-ctx.Done()
						return agent.Result{}, ctx.Err()
					}
					return agent.Result{}, errors.New("无结果")
				}
				emit(agent.Progress{Delta: "结果"})
				return agent.Result{}, nil
			}), nil)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			id, err := service.Start(ctx, q)
			if err != nil {
				t.Fatal(err)
			}
			select {
			case <-entered:
			case <-ctx.Done():
				t.Fatal("no attempt")
			}
			if mode == "stop" {
				service.Stop(id)
			}
			service.Wait()
			turn := s.State().Chats[0].Turns[0]
			if turn.Judge != nil || judges.Load() != 0 {
				t.Fatal("partial work was reviewed automatically")
			}
			if err := service.Retry(ctx, id, turn.Replies[2].ID); err != nil {
				t.Fatal(err)
			}
			service.Wait()
			s.Close()
			turn = mustOpen(t, dir).State().Chats[0].Turns[0]
			if turn.Judge != nil || judges.Load() != 0 {
				t.Fatal("plan was replayed")
			}
		})
	}
}

func TestRejectInvalidReviewBeforeAnyRequest(t *testing.T) {
	s := mustOpen(t, t.TempDir())
	service := NewService(s, runFunc(func(context.Context, agent.Request, func(agent.Progress)) (agent.Result, error) {
		t.Error("bad plan started a request")
		return agent.Result{}, nil
	}), nil)
	q := question(s, ds, zai)
	for _, r := range []ReviewPlan{
		{Target: ds},
		{Target: agent.Target{Route: "missing"}},
		{Target: google, Criteria: strings.Repeat("字", 3001)},
		{Target: google, More: []agent.Target{google}},
		{Target: google, More: []agent.Target{ds}},
		{Target: google, More: []agent.Target{{Route: "missing"}}},
	} {
		q.Review = &r
		if _, err := service.Start(context.Background(), q); err == nil {
			t.Error("bad plan")
		}
	}
	service.Wait()
	if len(s.State().Chats) != 0 {
		t.Error("invalid plan saved")
	}
}
