package workbench

import (
	"context"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"fewpeers/internal/agent"
)

func TestSingleAnswerWithOptionalReview(t *testing.T) {
	for _, mode := range []string{"none", "planned", "manual"} {
		t.Run(mode, func(t *testing.T) {
			store := mustOpen(t, t.TempDir())
			in := question(store, ds)
			in.Context = "用户选择的摘要"
			const criteria = "检查预算"
			if mode == "planned" {
				in.Review = &ReviewPlan{Target: google, Criteria: criteria}
			}
			calls := make(chan agent.Request, 2)
			service := NewService(store, runFunc(func(_ context.Context, req agent.Request, emit func(agent.Progress)) (agent.Result, error) {
				calls <- req
				if req.Target == ds {
					emit(agent.Progress{Delta: "完整回答"})
				} else {
					emit(agent.Progress{Delta: "独立评审"})
				}
				return agent.Result{}, nil
			}), nil)
			ctx := context.Background()
			id, err := service.Start(ctx, in)
			if err != nil {
				t.Fatal(err)
			}
			service.Wait()
			turn := store.State().Chats[0].Turns[0]
			answer := <-calls
			if answer.Target != ds || answer.ChatID != id || answer.ReplyID != turn.Replies[0].ID || answer.Review || answer.Parallel ||
				answer.Permission != "readonly" || strings.Contains(answer.Messages[0].Content, criteria) {
				t.Errorf("wrong answer scope: %+v", answer)
			}
			if mode == "manual" {
				review := Review{ChatID: id, TurnID: turn.ID, Target: google, Criteria: criteria, ExpectedReplies: []string{turn.Replies[0].ID}}
				if err := service.Judge(ctx, review); err != nil {
					t.Fatal(err)
				}
				service.Wait()
				turn = store.State().Chats[0].Turns[0]
			}
			if mode == "none" {
				if len(calls) != 0 || turn.Judge != nil || turn.RequestedJudge != nil {
					t.Fatal("review was not requested")
				}
				return
			}
			if len(calls) != 1 || turn.Judge == nil || turn.Judge.Status != "done" || turn.Judge.Text != "独立评审" || turn.Criteria != criteria {
				t.Fatalf("expected exactly one review: %+v", turn)
			}
			review := <-calls
			if !review.Review || review.ChatID != id || review.ReplyID != turn.Judge.ID || review.Permission != "readonly" ||
				review.Target != google || review.Parallel || len(review.Files) != 1 || len(review.Messages) != 1 {
				t.Fatalf("wrong review scope: %+v", review)
			}
			body := review.Messages[0].Content
			if !strings.Contains(body, criteria) || !strings.Contains(body, "用户选择的摘要") || !strings.Contains(body, "候选 A") ||
				!strings.Contains(body, "完整回答") || strings.Contains(body, "候选 B") {
				t.Fatal(body)
			}
		})
	}
}

func TestRejectFourthAnswerByDefaultAndInvalidOptions(t *testing.T) {
	store := mustOpen(t, t.TempDir())
	var calls atomic.Int32
	service := NewService(store, runFunc(func(context.Context, agent.Request, func(agent.Progress)) (agent.Result, error) {
		calls.Add(1)
		return agent.Result{}, nil
	}), nil)
	for _, in := range []Send{
		question(store, ds, google, zai, chatGPT),
		question(store, agent.Target{Route: "glm", Model: "glm", Executor: "antigravity"}),
	} {
		if _, err := service.Start(context.Background(), in); err == nil {
			t.Error("expected invalid options to fail before dispatch")
		}
		service.Wait()
	}
	if calls.Load() != 0 || len(store.State().Chats) != 0 {
		t.Fatal("rejected request had side effects")
	}
}

func TestParallelAnswersAndReviewsUseIndependentInputs(t *testing.T) {
	store := mustOpen(t, t.TempDir())
	project, err := store.SaveProject(Project{Name: "日程", Folder: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	folder, root := actualDir(t), actualDir(t)
	workspace := Workspace{ID: newID(), Name: "筹备", Folder: folder}
	if err := store.change(func(state *State) error {
		owner := state.project(project.ID)
		owner.Related = []string{root}
		owner.Workspaces = []Workspace{workspace}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	first, second := chatGPT, agent.Target{Route: "grok", LoginID: historyLogin}
	in := question(store, ds, zai, google)
	in.ProjectID, in.WorkspaceID, in.Permission = project.ID, workspace.ID, "auto"
	in.Review = &ReviewPlan{Target: first, More: []agent.Target{second}, Criteria: "核对原始证据"}
	in.Context = "交接摘要"
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	calls := make(chan agent.Request, 8)
	releaseAnswers, releaseReviews := make(chan struct{}), make(chan struct{})
	service := NewService(store, runFunc(func(ctx context.Context, req agent.Request, emit func(agent.Progress)) (agent.Result, error) {
		calls <- req
		gate := releaseAnswers
		if req.Review {
			gate = releaseReviews
		}
		select {
		case <-ctx.Done():
			return agent.Result{}, ctx.Err()
		case <-gate:
		}
		if req.Review {
			emit(agent.Progress{Delta: "评审结果-" + req.Target.Route})
			return agent.Result{NativeID: "judge-" + req.Target.Route, NativeVersion: "version"}, nil
		}
		emit(agent.Progress{Delta: "回答-" + req.Target.Route, Document: &agent.Material{Name: "建议.md", Text: "文档-" + req.Target.Route}})
		return agent.Result{}, nil
	}), nil)
	defer func() { cancel(); service.Wait() }()
	id, err := service.Start(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	turn := store.State().Chats[0].Turns[0]
	if turn.RequestedJudge == nil || *turn.RequestedJudge != first || !slices.Equal(turn.ExtraRequested, []agent.Target{second}) || turn.Permission != "readonly" {
		t.Errorf("invitation or permission not saved: %+v", turn)
	}
	readBatch := func(count int, review bool) []agent.Request {
		t.Helper()
		var batch []agent.Request
		for range count {
			select {
			case <-ctx.Done():
				t.Fatal("missing concurrent requests")
			case req := <-calls:
				if req.ChatID != id || req.ProjectID != project.ID || req.WorkspaceID != workspace.ID || req.Folder != folder ||
					!slices.Equal(req.Related, []string{root}) || req.Review != review || !req.Parallel || req.Permission != "readonly" ||
					req.ReplyID == "" || req.NativeID != "" || !slices.Equal(req.Files, in.Files) || len(req.Messages) != 1 {
					t.Fatalf("unexpected scope %+v", req)
				}
				if len(batch) > 0 && !slices.Equal(batch[0].Messages, req.Messages) {
					t.Fatal("different initial context")
				}
				batch = append(batch, req)
			}
		}
		// Each runner owns its mutable slices. Neither peer input nor the
		// caller's draft may change when another runner edits its copy.
		batch[0].Files[0].Text = "仅本地"
		batch[0].Related[0] = "仅本地"
		if batch[1].Files[0].Text != "一万元" || in.Files[0].Text != "一万元" || batch[1].Related[0] != root {
			t.Fatal("runner modified a peer's request")
		}
		return batch
	}
	answers := readBatch(3, false)
	if body := answers[0].Messages[0].Content; !strings.Contains(body, in.Context) || strings.Contains(body, in.Review.Criteria) {
		t.Fatal(body)
	}
	close(releaseAnswers)
	reviews := readBatch(2, true)
	body := reviews[0].Messages[0].Content
	for _, target := range in.Targets {
		if !strings.Contains(body, "回答-"+target.Route) || !strings.Contains(body, "文档-"+target.Route) {
			t.Fatal(body)
		}
	}
	if !strings.Contains(body, in.Review.Criteria) || !strings.Contains(body, in.Context) || strings.Contains(body, "评审结果") {
		t.Fatal(body)
	}
	close(releaseReviews)
	service.Wait()
	chat := store.State().Chats[0]
	turn = chat.Turns[0]
	if chat.WorkspaceID != workspace.ID || turn.RequestedJudge != nil || len(turn.ExtraRequested) != 0 || turn.Judge == nil ||
		turn.Judge.Target != first || len(turn.ExtraJudges) != 1 || turn.ExtraJudges[0].Target != second {
		t.Fatal("lost review order or invitation was not consumed")
	}
	for _, req := range append(answers, reviews...) {
		if !slices.ContainsFunc(turn.replies(), func(result *Reply) bool {
			return result.ID == req.ReplyID && req.Target == result.Target && result.Status == "done" && result.At > 0
		}) {
			t.Errorf("lost result for %s", req.Target.Route)
		}
	}
	in.Review, in.ChatID, in.Prompt, in.Files, in.Context = nil, id, "下一步", nil, ""
	if _, err := service.Start(ctx, in); err != nil {
		t.Fatal(err)
	}
	service.Wait()
	if len(calls) != 3 {
		t.Fatal("wrong number of followup calls")
	}
	for range 3 {
		req := <-calls
		if req.Review || req.NativeID != "" || len(req.Messages) != 3 || req.Messages[2].Content != "下一步" ||
			!strings.Contains(req.Messages[0].Content, "一万元") || !strings.Contains(req.Messages[1].Content, "回答-"+req.Target.Route) ||
			strings.Count(req.Messages[1].Content, "回答-") != 1 || strings.Contains(req.Messages[1].Content, "评审结果") {
			t.Fatal("followup scope expanded", req)
		}
	}
	in.WorkspaceID = ""
	if _, err := service.Start(ctx, in); err == nil {
		t.Error("a continuation selected a different workspace")
	}
}

func TestManualSelfCheckAndAppendReview(t *testing.T) {
	store := mustOpen(t, t.TempDir())
	ctx := context.Background()
	var calls atomic.Int32
	service := NewService(store, runFunc(func(_ context.Context, req agent.Request, emit func(agent.Progress)) (agent.Result, error) {
		calls.Add(1)
		if req.Review {
			if req.NativeID != "" || req.NativeVersion != "" || req.Permission != "readonly" || req.Parallel || len(req.Messages) != 1 ||
				!strings.Contains(req.Messages[0].Content, "原标准") || strings.Contains(req.Messages[0].Content, "其他评审") {
				t.Error("manual review inherited another session or its permission")
			}
			emit(agent.Progress{Delta: "其他评审"})
			return agent.Result{NativeID: "review", NativeVersion: "v1"}, nil
		}
		emit(agent.Progress{Delta: "可用结果"})
		return agent.Result{NativeID: "answer", NativeVersion: "v1"}, nil
	}), nil)
	in := question(store, chatGPT)
	in.Permission = "auto"
	id, err := service.Start(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	service.Wait()
	turn := store.State().Chats[0].Turns[0]
	review := Review{ChatID: id, TurnID: turn.ID, Target: chatGPT, Criteria: "原标准",
		ExpectedReplies: []string{turn.Replies[0].ID}}
	err = service.Judge(ctx, review)
	service.Wait()
	if err == nil || !strings.Contains(err.Error(), "同一模型") || calls.Load() != 1 {
		t.Fatalf("first self-review was not blocked: error=%v, requests=%d", err, calls.Load())
	}
	review.SelfConfirmed = true
	if err := service.Judge(ctx, review); err != nil {
		t.Fatal(err)
	}
	service.Wait()
	original := *store.State().Chats[0].Turns[0].Judge
	if original.Status != "done" || original.NativeID != "review" {
		t.Fatal("self-check did not use an independent session")
	}
	review.Target, review.Criteria, review.SelfConfirmed = ds, "不同标准", false
	if err := service.Judge(ctx, review); err == nil {
		t.Fatal("existing review criteria changed")
	}
	review.Criteria = ""
	if err := service.Judge(ctx, review); err != nil {
		t.Fatal(err)
	}
	service.Wait()
	turn = store.State().Chats[0].Turns[0]
	if len(turn.ExtraJudges) != 1 || turn.ExtraJudges[0].Status != "done" || turn.ExtraJudges[0].Target != ds ||
		turn.Judge.ID != original.ID || turn.Criteria != "原标准" {
		t.Fatal("append lost the original review")
	}
	for _, target := range []agent.Target{ds, google} {
		review.Target = target
		if err := service.Judge(ctx, review); err == nil {
			t.Fatal("duplicate or excess manual review")
		}
	}
	if calls.Load() != 3 {
		t.Fatal("manual review repeated a request")
	}
}

func TestConfigurableParticipationLimitsAndAccountPreflight(t *testing.T) {
	store := mustOpen(t, t.TempDir())
	var calls atomic.Int32
	service := NewService(store, runFunc(func(_ context.Context, req agent.Request, emit func(agent.Progress)) (agent.Result, error) {
		calls.Add(1)
		emit(agent.Progress{Delta: "通过"})
		return agent.Result{}, nil
	}), nil)
	ctx := context.Background()
	answers := []agent.Target{ds, google, zai, chatGPT}
	others := []agent.Target{
		{Route: "cursor", LoginID: historyLogin}, {Route: "pi"}, {Route: "antigravity", LoginID: historyLogin}, {Route: "grok", LoginID: historyLogin},
	}
	in := question(store, answers[:3]...)
	in.Review = &ReviewPlan{Target: others[0], More: others[1:3]}
	reject := func() {
		t.Helper()
		before := store.State().Revision
		if _, err := service.Start(ctx, in); err == nil {
			t.Error("invalid team accepted")
		}
		service.Wait()
		if calls.Load() != 0 || store.State().Revision != before {
			t.Fatal("team validation did not roll back atomically")
		}
	}
	reject()
	in.Review.More = []agent.Target{{Route: "glm", Model: "glm", AccountID: strings.Repeat("a", 32)}}
	reject()
	if err := store.change(func(st *State) error {
		st.Preferences.AnswerLimit, st.Preferences.ReviewLimit = 4, 4
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	in.Targets = answers
	in.Review.More = append(slices.Clone(others[1:]), agent.Target{Route: "codex", Model: "fifth"})
	reject()
	in.Review.More = others[1:]
	if _, err := service.Start(ctx, in); err != nil {
		t.Fatal(err)
	}
	service.Wait()
	turn := store.State().Chats[0].Turns[0]
	if calls.Load() != 8 || len(turn.Replies) != 4 || len(turn.ExtraJudges) != 3 || turn.Judge == nil {
		t.Fatal("failed to honor configured bounds")
	}
}

func TestInvitationIsBoundToOriginalRecipientsAndAuthorization(t *testing.T) {
	for _, mode := range []string{"account-removed", "directory-changed", "invitation-changed"} {
		t.Run(mode, func(t *testing.T) {
			store := mustOpen(t, t.TempDir())
			other := google
			other.AccountID = strings.Repeat("a", 32)
			if err := store.SaveAccount(other, "副账号", false); err != nil {
				t.Fatal(err)
			}
			// Adding a related directory requires a project with a main directory.
			project := store.State().Projects[0]
			project.Folder = actualDir(t)
			if _, err := store.SaveProject(project); err != nil {
				t.Fatal(err)
			}
			in := question(store, ds)
			in.Review = &ReviewPlan{Target: zai, More: []agent.Target{other}}
			root := actualDir(t)
			var attempts atomic.Int32
			service := NewService(store, runFunc(func(_ context.Context, req agent.Request, emit func(agent.Progress)) (agent.Result, error) {
				if attempts.Add(1) == 1 {
					var err error
					if mode == "account-removed" {
						err = store.RemoveAccount(other)
					} else {
						err = store.change(func(st *State) error {
							if mode == "directory-changed" {
								st.project(req.ProjectID).Related = []string{root}
							} else {
								st.chat(req.ChatID).Turns[0].ExtraRequested[0] = chatGPT
							}
							return nil
						})
					}
					if err != nil {
						t.Error(err)
					}
				}
				emit(agent.Progress{Delta: "可见文字"})
				return agent.Result{}, nil
			}), nil)
			if _, err := service.Start(context.Background(), in); err != nil {
				t.Fatal(err)
			}
			service.Wait()
			turn := store.State().Chats[0].Turns[0]
			if attempts.Load() != 1 || turn.Judge != nil || len(turn.ExtraJudges) > 0 || turn.Replies[0].Status != "done" {
				t.Fatal("review ran after the authorization changed")
			}
		})
	}
}

func TestAdditionalSelfCheckCannotShareResponderNativeSession(t *testing.T) {
	store := mustOpen(t, t.TempDir())
	service := NewService(store, runFunc(func(_ context.Context, req agent.Request, emit func(agent.Progress)) (agent.Result, error) {
		emit(agent.Progress{Delta: "已收到"})
		return agent.Result{NativeID: "same-native", NativeVersion: "version"}, nil
	}), nil)
	ctx := context.Background()
	id, err := service.Start(ctx, question(store, chatGPT))
	if err != nil {
		t.Fatal(err)
	}
	service.Wait()
	turn := store.State().Chats[0].Turns[0]
	review := Review{ChatID: id, TurnID: turn.ID, Target: ds, More: []agent.Target{chatGPT},
		ExpectedReplies: []string{turn.Replies[0].ID}}
	before := store.State().Revision
	err = service.Judge(ctx, review)
	service.Wait()
	if err == nil || !strings.Contains(err.Error(), "同一模型") || store.State().Revision != before {
		t.Fatalf("self-review acceptance reached the batch: %v", err)
	}
	review.SelfConfirmed = true
	if err := service.Judge(ctx, review); err != nil {
		t.Fatal(err)
	}
	service.Wait()
	turn = store.State().Chats[0].Turns[0]
	if turn.Replies[0].NativeID != "same-native" || turn.Judge.Status != "done" || turn.ExtraJudges[0].Status != "failed" || turn.ExtraJudges[0].NativeID != "" || turn.ExtraJudges[0].Text != "已收到" {
		t.Fatal("shared a native session or lost the result")
	}
}
