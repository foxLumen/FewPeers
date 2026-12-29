package main

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	"fewpeers/internal/agent"
	"fewpeers/internal/workbench"
)

type localReviewRetry struct {
	recorder
	answersB atomic.Int32
	reviews  chan agent.Request
}

func (f *localReviewRetry) Run(_ context.Context, req agent.Request, emit func(agent.Progress)) (agent.Result, error) {
	switch {
	case req.Review:
		f.reviews <- req
		if !strings.Contains(req.Messages[0].Content, "恢复后的 B") {
			return agent.Result{}, errors.New("评审中断")
		}
		emit(agent.Progress{Delta: "新意见"})
	case req.Target.Model == "b":
		if f.answersB.Add(1) == 1 {
			return agent.Result{}, errors.New("回答中断")
		}
		emit(agent.Progress{Delta: "恢复后的 B"})
	default:
		emit(agent.Progress{Delta: "完整的 A"})
	}
	return agent.Result{}, nil
}

func TestReviewRetryIPCRequiresConfirmationAndSelectedReply(t *testing.T) {
	b, _, _ := newTestBridge(t)
	if err := b.store.SavePreferences(workbench.Preferences{ReviewLimit: 3}); err != nil {
		t.Fatal(err)
	}
	client := &localReviewRetry{reviews: make(chan agent.Request, 8)}
	b.local = client
	first := agent.Target{Route: "codex", Model: "a", LoginID: workID}
	second, extra := first, first
	second.Model, extra.Model = "b", "c"
	opened := invoke(t, b, "chat.send", workbench.Send{
		ProjectID: b.store.State().Projects[0].ID, Prompt: "合成问题", Targets: []agent.Target{first, second},
	})
	b.service.Wait()
	chatID := opened["id"].(string)
	turn := b.store.State().Chats[0].Turns[0]
	original := []string{turn.Replies[0].ID}
	invoke(t, b, "chat.review", data{
		"chatID": chatID, "turnID": turn.ID, "target": second, "more": []agent.Target{extra},
		"expectedReplies": original,
	})
	b.service.Wait()
	turn = b.store.State().Chats[0].Turns[0]
	if len(client.reviews) != 2 || turn.Judge.Status != "failed" || turn.ExtraJudges[0].Status != "failed" {
		t.Fatal("both initial reviews should have failed")
	}
	for range 2 {
		<-client.reviews
	}
	invoke(t, b, "chat.retry", data{"chatID": chatID, "replyID": turn.Replies[1].ID})
	b.service.Wait()
	turn = b.store.State().Chats[0].Turns[0]
	current := []string{turn.Replies[0].ID, turn.Replies[1].ID}
	if len(client.reviews) != 0 || turn.Replies[1].Status != "done" {
		t.Fatal("answer retry did not recover independently")
	}
	before := b.store.State().Revision
	addition := data{"chatID": chatID, "turnID": turn.ID, "target": first}
	rejectAccount(t, b, "chat.review", addition)
	addition["expectedReplies"] = current
	rejectAccount(t, b, "chat.review", addition)
	rejectAccount(t, b, "chat.retry", data{
		"chatID": chatID, "replyID": turn.Judge.ID, "expectedReplies": current, "selfConfirmed": true,
	})
	retry := data{
		"chatID": chatID, "turnID": turn.ID, "target": second, "retryReplyID": turn.Judge.ID,
		"expectedReplies": current,
	}
	rejectAccount(t, b, "chat.review", retry)
	retry["selfConfirmed"], retry["expectedReplies"] = true, original
	rejectAccount(t, b, "chat.review", retry)
	b.service.Wait()
	if len(client.reviews) != 0 || b.store.State().Revision != before {
		t.Fatal("rejection dispatched a request or changed state")
	}
	retry["expectedReplies"] = current
	invoke(t, b, "chat.review", retry)
	b.service.Wait()
	after := b.store.State().Chats[0].Turns[0]
	if len(client.reviews) != 1 || after.Judge.Status != "done" || after.ExtraJudges[0].ID != turn.ExtraJudges[0].ID {
		t.Fatal("confirmed retry changed more than the selected review")
	}
	req := <-client.reviews
	if req.Target != second || req.Parallel || req.Access() != "readonly" ||
		!strings.Contains(req.Messages[0].Content, "恢复后的 B") {
		t.Fatal("selected review received an unexpected request")
	}
	addition["selfConfirmed"] = true
	invoke(t, b, "chat.review", addition)
	b.service.Wait()
	final := b.store.State().Chats[0].Turns[0]
	if len(client.reviews) != 1 || len(final.ExtraJudges) != 2 || final.ExtraJudges[1].Target != first ||
		final.Judge.ID != after.Judge.ID || final.ExtraJudges[0].ID != after.ExtraJudges[0].ID {
		t.Fatal("confirmed self-review did not add exactly the selected reviewer")
	}
}
