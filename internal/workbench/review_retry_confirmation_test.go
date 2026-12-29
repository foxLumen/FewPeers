package workbench

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"fewpeers/internal/agent"
)

func TestReviewRetryReconfirmsAddedCandidateAndUsesSelectedSlot(t *testing.T) {
	firstAnswer, replacement, extra := chatGPT, chatGPT, chatGPT
	firstAnswer.Model, replacement.Model, extra.Model = "candidate-a", "replacement", "extra"
	for _, tc := range []struct {
		name   string
		slot   int
		target agent.Target
	}{
		{"retry first reviewer", 0, google},
		{"replace second reviewer", 1, replacement},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, err := OpenDesktop(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			if err := store.SavePreferences(Preferences{ReviewLimit: 3}); err != nil {
				t.Fatal(err)
			}
			photo := samplePhoto(t, 3)
			requests := make(chan agent.Request, 12)
			var secondAttempts atomic.Int32
			var ready atomic.Bool
			service := NewService(store, runFunc(func(_ context.Context, req agent.Request, emit func(agent.Progress)) (agent.Result, error) {
				requests <- req
				switch {
				case req.Review && !ready.Load():
					emit(agent.Progress{Delta: "未完成的评审"})
					return agent.Result{}, errors.New("评审连接中断")
				case req.Review:
					emit(agent.Progress{Delta: "新评审"})
				case req.Target == google:
					if secondAttempts.Add(1) == 1 {
						return agent.Result{}, errors.New("B 连接中断")
					}
					emit(agent.Progress{Delta: "恢复后的 B", Document: &photo})
				default:
					emit(agent.Progress{Delta: "完整的 A"})
				}
				return agent.Result{}, nil
			}), nil)
			ctx := t.Context()
			id, err := service.Start(ctx, question(store, firstAnswer, google))
			if err != nil {
				t.Fatal(err)
			}
			service.Wait()
			readTurn := func() Turn {
				snapshot := store.State()
				return snapshot.chat(id).Turns[0]
			}
			turn := readTurn()
			original := []string{turn.Replies[0].ID}
			in := Review{ChatID: id, TurnID: turn.ID, ExpectedReplies: original, Target: google,
				More: []agent.Target{zai}, Criteria: "核对原始依据"}
			if err := service.Judge(ctx, in); err != nil {
				t.Fatal(err)
			}
			service.Wait()
			if len(requests) != 4 {
				t.Fatalf("first answer and review dispatches = %d", len(requests))
			}
			for range 4 {
				req := <-requests
				if req.Review && (strings.Contains(req.Messages[0].Content, "候选 B") || agent.HasImages(req.Files)) {
					t.Fatal("first reviewers received materials from incomplete B")
				}
			}
			before := readTurn()
			if err := service.Retry(ctx, id, before.Replies[1].ID); err != nil {
				t.Fatal(err)
			}
			service.Wait()
			if len(requests) != 1 {
				t.Fatalf("answer retry started other work: %d dispatches", len(requests))
			}
			if req := <-requests; req.Review || req.Target != google {
				t.Fatal("answer retry did not only send to B")
			}
			ready.Store(true)
			state := store.State()
			turn = state.chat(id).Turns[0]
			judge, other := *turn.judges()[tc.slot], *turn.judges()[1-tc.slot]
			current := []string{turn.Replies[0].ID, turn.Replies[1].ID}
			if turn.Replies[1].Status != "done" || judge.Status != "failed" || other.Status != "failed" {
				t.Fatal("invalid retry setup")
			}
			reject := func(name string, submit func() error) {
				t.Helper()
				err := submit()
				service.Wait()
				if err == nil || len(requests) != 0 || !reflect.DeepEqual(store.State(), state) {
					t.Fatalf("%s: rejection=%v, new dispatches=%d", name, err, len(requests))
				}
			}
			reject("new reviewer without a preview", func() error {
				return service.Judge(ctx, Review{ChatID: id, TurnID: turn.ID, Target: extra})
			})
			reject("new reviewer with an empty preview", func() error {
				return service.Judge(ctx, Review{ChatID: id, TurnID: turn.ID, Target: extra, ExpectedReplies: []string{}})
			})
			reject("new reviewer with an obsolete preview", func() error {
				return service.Judge(ctx, Review{ChatID: id, TurnID: turn.ID, Target: extra, ExpectedReplies: original})
			})
			reject("new self-reviewer without self-review confirmation", func() error {
				return service.Judge(ctx, Review{ChatID: id, TurnID: turn.ID, Target: firstAnswer, ExpectedReplies: current})
			})
			reject("new reviewer with reordered candidates", func() error {
				return service.Judge(ctx, Review{ChatID: id, TurnID: turn.ID, Target: extra, ExpectedReplies: []string{current[1], current[0]}})
			})
			reject("unconfirmed retry entry", func() error { return service.Retry(ctx, id, judge.ID) })
			reject("unconfirmed implicit review retry", func() error {
				return service.Judge(ctx, Review{ChatID: id, TurnID: turn.ID, Target: judge.Target})
			})
			retry := func(replyID string, expected []string, target agent.Target, confirmed bool, more ...agent.Target) error {
				return service.Judge(ctx, Review{ChatID: id, TurnID: turn.ID, RetryReplyID: replyID,
					ExpectedReplies: expected, SelfConfirmed: confirmed, Target: target, More: more})
			}
			reject("missing preview", func() error { return retry(judge.ID, nil, tc.target, true) })
			reject("stale preview", func() error { return retry(judge.ID, original, tc.target, true) })
			reject("stale reviewer slot", func() error { return retry("outdated", current, tc.target, true) })
			reject("other reviewer's target", func() error { return retry(judge.ID, current, other.Target, true) })
			reject("more than one reviewer", func() error { return retry(judge.ID, current, tc.target, true, other.Target) })
			selfReview := tc.target == google
			if selfReview {
				reject("missing self-review confirmation", func() error {
					return retry(judge.ID, current, tc.target, false)
				})
			}
			if err := retry(judge.ID, current, tc.target, selfReview); err != nil {
				t.Fatal(err)
			}
			service.Wait()
			next := readTurn()
			selected, unchanged := next.judges()[tc.slot], next.judges()[1-tc.slot]
			if len(requests) != 1 || selected.ID == judge.ID || selected.Target != tc.target || selected.Text != "新评审" ||
				!reflect.DeepEqual(*unchanged, other) || next.Criteria != in.Criteria {
				t.Fatal("retry changed more than the explicitly selected reviewer")
			}
			req := <-requests
			body := req.Messages[0].Content
			if !req.Review || req.Target != tc.target || req.Parallel || req.Access() != "readonly" || req.ReplyID != selected.ID ||
				!strings.Contains(body, "完整的 A") || !strings.Contains(body, "恢复后的 B") || !strings.Contains(body, "核对原始依据") ||
				strings.Contains(body, "未完成的评审") || len(req.Files) != 2 || req.Files[1].Image != photo.Image {
				t.Fatalf("unexpected review request: %+v", req)
			}
			if err := retry(judge.ID, current, tc.target, selfReview); err == nil {
				t.Fatal("same confirmation restarted an already replaced reviewer")
			}
			service.Wait()
			if len(requests) != 0 {
				t.Fatal("stale reviewer confirmation dispatched twice")
			}
			if err := service.Judge(ctx, Review{ChatID: id, TurnID: turn.ID, Target: firstAnswer,
				ExpectedReplies: current, SelfConfirmed: true}); err != nil {
				t.Fatal(err)
			}
			service.Wait()
			after := readTurn()
			if len(requests) != 1 || len(after.ExtraJudges) != 2 ||
				after.Judge.ID != next.Judge.ID || after.ExtraJudges[0].ID != next.ExtraJudges[0].ID {
				t.Fatal("confirmed addition dispatched more than the new reviewer")
			}
			added := <-requests
			if !added.Review || added.Target != firstAnswer || added.Access() != "readonly" ||
				!strings.Contains(added.Messages[0].Content, "恢复后的 B") ||
				len(added.Files) != 2 || added.Files[1].Image != photo.Image {
				t.Fatal("confirmed addition did not receive the reviewed materials")
			}
		})
	}
}

func TestSingleReviewerRetryRequiresSelfConfirmationForActualModel(t *testing.T) {
	store := mustOpen(t, t.TempDir())
	reviewer := google
	reviewer.Model = "actual-gemini"
	if err := store.change(func(st *State) error {
		st.Chats = []Chat{{
			ID: "chat", ProjectID: st.Projects[0].ID, Title: "试用记录",
			Turns: []Turn{{
				ID: "turn", Prompt: "核对计划",
				Replies: []Reply{{ID: "answer", Target: google, ModelUsed: reviewer.Model, Text: "原回答", Status: "done"}},
				Judge:   &Reply{ID: "judge", Target: zai, Text: "未完成", Status: "failed"},
			}},
		}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	calls := 0
	service := NewService(store, runFunc(func(_ context.Context, req agent.Request, emit func(agent.Progress)) (agent.Result, error) {
		calls++
		if !req.Review || req.Target != reviewer || req.Access() != "readonly" {
			t.Error("wrong self-review target or permission")
		}
		emit(agent.Progress{Delta: "新评审"})
		return agent.Result{}, nil
	}), nil)
	ctx := t.Context()
	before := store.State().Revision
	review := Review{ChatID: "chat", TurnID: "turn", Target: reviewer, ExpectedReplies: []string{"answer"}}
	for _, slot := range []string{"", "judge"} {
		review.RetryReplyID = slot
		err := service.Judge(ctx, review)
		service.Wait()
		if err == nil || !strings.Contains(err.Error(), "同一模型") || calls != 0 || store.State().Revision != before {
			t.Fatalf("self-review ran without consent: err=%v, calls=%d", err, calls)
		}
	}
	review.SelfConfirmed = true
	if err := service.Judge(ctx, review); err != nil {
		t.Fatal(err)
	}
	service.Wait()
	if calls != 1 || store.State().Chats[0].Turns[0].Judge.Text != "新评审" {
		t.Fatal("the confirmed review was not dispatched once")
	}
}

func TestManualReviewRecognizesCursorSpeedAlias(t *testing.T) {
	turn := Turn{Replies: []Reply{{
		Status: "done", Target: agent.Target{Route: "cursor", Model: "draft-fast"},
	}}}
	if !turn.selfReview(agent.Target{Route: "cursor", Model: "draft"}) {
		t.Error("changing Cursor's speed avoided self-review confirmation")
	}
	if !turn.selfReview(agent.Target{Route: "cursor"}) {
		t.Error("using an unspecified model avoided self-review confirmation")
	}
	if turn.selfReview(agent.Target{Route: "cursor", Model: "another"}) {
		t.Error("unrelated models required self-review confirmation")
	}
}
