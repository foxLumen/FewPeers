package workbench

import (
	"context"
	"sync/atomic"
	"testing"

	"fewpeers/internal/agent"
)

func TestStartFromCardOnlyLinksANewChatOnce(t *testing.T) {
	dir := t.TempDir()
	st := mustOpen(t, dir)
	q := question(st, ds)
	q.Prompt = "只发送这段已编辑的文字"
	owner := q.ProjectID
	card, err := st.SaveCard(Card{ProjectID: owner, Stage: "review", Title: "任务", Detail: "仅供本人参考"})
	if err != nil {
		t.Fatal(err)
	}
	other, err := st.SaveProject(Project{Name: "另一个项目"})
	if err != nil {
		t.Fatal(err)
	}

	var calls atomic.Int32
	svc := NewService(st, runFunc(func(ctx context.Context, req agent.Request, emit func(agent.Progress)) (agent.Result, error) {
		calls.Add(1)
		if len(req.Messages) != 1 || req.Messages[0].Content != "只发送这段已编辑的文字" {
			t.Error("task metadata added to edited request")
		}
		emit(agent.Progress{Delta: "完成"})
		return agent.Result{}, nil
	}), nil)

	checkBlocked := func(in Send) {
		t.Helper()
		before := st.State().Revision
		if _, err := svc.Start(context.Background(), in); err == nil {
			t.Error("must reject stale link")
		}
		svc.Wait()
		if st.State().Revision != before {
			t.Fatal("invalid link changed state")
		}
	}
	q.CardID = "missing"
	checkBlocked(q)
	q.CardID = card.ID
	q.ProjectID = other.ID
	checkBlocked(q)
	q.ProjectID = owner
	id, err := svc.Start(context.Background(), q)
	if err != nil {
		t.Fatal(err)
	}
	svc.Wait()
	checkBlocked(q)
	fresh, err := st.SaveCard(Card{ProjectID: owner, Stage: "todo", Title: "另一张卡片"})
	if err != nil {
		t.Fatal(err)
	}
	q.ChatID = id
	q.CardID = fresh.ID
	checkBlocked(q)
	st.Close()
	restored := mustOpen(t, dir).State()
	if calls.Load() != 1 || len(restored.Chats) != 1 || restored.Cards[0].ChatID != id || restored.Cards[1].ChatID != "" ||
		restored.Cards[0].Stage != card.Stage || restored.Cards[0].Detail != card.Detail {
		t.Fatal("unexpected send or task change")
	}
}
