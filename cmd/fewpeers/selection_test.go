package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sync/atomic"
	"testing"

	"fewpeers/internal/agent"
	"fewpeers/internal/workbench"
)

func TestLegacySelectionUsesKnownCatalogBeforeDispatch(t *testing.T) {
	for _, mode := range []string{"duplicate-default", "retired-model"} {
		t.Run(mode, func(t *testing.T) {
			b, _, _ := newTestBridge(t)
			pid := b.store.State().Projects[0].ID
			target := namedAPI(t, b, workID, "work")
			target.Model = "deepseek-v4-pro" // legacy record: no effort stored
			var posts []string
			liveModel := target.Model
			offline(t, func(r *http.Request) (*http.Response, error) {
				if r.Method == "GET" {
					return jsonResponse(fmt.Sprintf("{\"data\":[{\"id\":%q,\"effort\":{\"supported_levels\":[\"high\",\"low\"],\"default_level\":\"high\"}}]}", liveModel)), nil
				}
				var info struct {
					Model  string
					Effort string `json:"reasoning_effort"`
				}
				if err := json.NewDecoder(r.Body).Decode(&info); err != nil {
					return nil, err
				}
				posts = append(posts, fmt.Sprintf("%s/%s", info.Model, info.Effort))
				return jsonResponse(completedAnswer), nil
			})
			in := workbench.Send{ProjectID: pid, Prompt: "first", Targets: []agent.Target{target}}
			chat := invoke(t, b, "chat.send", in)
			b.service.Wait()
			if len(posts) != 1 {
				t.Fatal(posts)
			}
			posts = nil
			in.ChatID = chat["id"].(string)
			in.Prompt = "follow-up"
			if mode == "retired-model" {
				liveModel = "other"
			}
			catalog, err := b.models(pid, "", target)
			if err != nil || len(catalog.Models) != 1 || catalog.Models[0].DefaultEffort != "high" {
				t.Fatal(err, catalog)
			}
			if mode == "duplicate-default" {
				reviewer := target
				reviewer.Effort = catalog.Models[0].DefaultEffort
				in.Review = &workbench.ReviewPlan{Target: reviewer}
			}
			body, _ := json.Marshal(in)
			_, err = b.dispatch("chat.send", body)
			b.service.Wait()
			if len(posts) != 0 || err == nil || len(b.store.State().Chats[0].Turns) != 1 {
				t.Fatalf("model=%v, default=%s, calls=%q, err=%v", catalog.Models[0].ID, catalog.Models[0].DefaultEffort, posts, err)
			}
		})
	}
}
func TestRotatedKeyCannotRetryOldEffort(t *testing.T) {
	b, _, _ := newTestBridge(t)
	pid := b.store.State().Projects[0].ID
	target := namedAPI(t, b, workID, "work")
	target.Model = "dynamic-only"
	target.Effort = "low"
	var posts int
	offline(t, func(r *http.Request) (*http.Response, error) {
		if r.Method == "GET" {
			if r.Header.Get("Authorization") == "Bearer fixture-work" {
				return jsonResponse("{\"data\":[{\"id\":\"dynamic-only\",\"effort\":{\"supported_levels\":[\"low\"]}}]}"), nil
			}
			return jsonResponse("{\"data\":[{\"id\":\"dynamic-only\",\"effort\":{\"supported_levels\":[\"high\"]}}]}"), nil
		}
		posts++
		if posts == 1 {
			return jsonResponse("{\"error\":{\"message\":\"interrupted\"}}"), nil
		}
		return jsonResponse(completedAnswer), nil
	})
	old, err := b.models(pid, "", target)
	if err != nil || len(old.Models) < 1 {
		t.Fatal(err)
	}
	chat := invoke(t, b, "chat.send", workbench.Send{ProjectID: pid, Prompt: "first", Targets: []agent.Target{target}})
	b.service.Wait()
	prev := b.store.State().Chats[0].Turns[0].Replies[0]
	if prev.Status != "failed" {
		t.Fatal(prev)
	}
	updated := invoke(t, b, "account.validate", data{"route": "deepseek", "key": "new-test-only"})["models"]
	invoke(t, b, "key.set", data{"route": "deepseek", "accountID": workID, "key": "new-test-only"})
	raw, _ := json.Marshal(data{"chatID": chat["id"], "replyID": prev.ID})
	_, err = b.dispatch("chat.retry", raw)
	b.service.Wait()
	if posts != 1 || err == nil {
		t.Fatalf("old=%v, new=%v, retry sent unsupported low, posts=%d, err=%v", old.Models, updated, posts, err)
	}
	if _, err := b.models(pid, "", target); err != nil {
		t.Fatal(err)
	}
	if _, err := b.dispatch("chat.retry", raw); err == nil {
		t.Error("old effort accepted after new catalog")
	}
	b.service.Wait()
	if posts != 1 {
		t.Fatal("unsupported retry reached inference")
	}
}

func TestOldCatalogCannotReplaceNewCredentialOptions(t *testing.T) {
	b, _, _ := newTestBridge(t)
	project := b.store.State().Projects[0].ID
	target := namedAPI(t, b, workID, "original")
	target.Effort = "low"
	pause, wait, release := pauseExchange(t)
	offline(t, func(req *http.Request) (*http.Response, error) {
		if req.Method != http.MethodGet {
			t.Error("unexpected inference")
		}
		if req.Header.Get("Authorization") == "Bearer fixture-original" {
			pause()
			return jsonResponse("{\"data\":[{\"id\":\"test\",\"effort\":{\"supported_levels\":[\"low\"]}}]}"), nil
		}
		return jsonResponse("{\"data\":[{\"id\":\"test\",\"effort\":{\"supported_levels\":[\"high\"]}}]}"), nil
	})
	finished := make(chan error, 1)
	go func() { _, err := b.models(project, "", target); finished <- err }()
	wait()
	invoke(t, b, "key.set", data{"route": target.Route, "accountID": workID, "key": "fixture-replacement"})
	if _, err := b.models(project, "", target); err != nil {
		t.Fatal(err)
	}
	release()
	if err := <-finished; err == nil {
		t.Fatal("late catalog accepted")
	}
	if _, err := b.EffectiveTarget(target); err == nil {
		t.Fatal("old effort remained valid")
	}
	target.Effort = "high"
	if got, err := b.EffectiveTarget(target); err != nil || got != target {
		t.Fatal("new selection not accepted", err)
	}
}

func TestPendingReviewStopsIfModelDisappears(t *testing.T) {
	b, _, _ := newTestBridge(t)
	project := b.store.State().Projects[0].ID
	judge := namedAPI(t, b, workID, "review")
	pause, wait, release := pauseExchange(t)
	posts := 0
	offline(t, func(req *http.Request) (*http.Response, error) {
		if req.Method == http.MethodGet {
			return jsonResponse("{\"data\":[{\"id\":\"retired-replacement\"}]}"), nil
		}
		posts++
		if posts == 1 {
			pause()
		}
		return jsonResponse(completedAnswer), nil
	})
	invoke(t, b, "key.set", data{"route": "glm", "key": "answer"})
	invoke(t, b, "chat.send", workbench.Send{ProjectID: project, Prompt: "first", Targets: []agent.Target{{Route: "glm", Model: "answer"}}, Review: &workbench.ReviewPlan{Target: judge}})
	wait()
	if _, err := b.models(project, "", judge); err != nil {
		t.Fatal(err)
	}
	release()
	b.service.Wait()
	turn := b.store.State().Chats[0].Turns[0]
	if posts != 1 || turn.Judge != nil || turn.RequestedJudge == nil || turn.Replies[0].Status != "done" {
		t.Fatal("review began with unavailable model", posts, turn.Judge)
	}
}

type retryRecorder struct {
	modelRecorder
	calls int
}

func (rec *retryRecorder) Run(_ context.Context, q agent.Request, emit func(agent.Progress)) (agent.Result, error) {
	rec.calls++
	if rec.calls == 1 {
		return agent.Result{}, io.ErrUnexpectedEOF
	}
	emit(agent.Progress{Delta: "完成"})
	return agent.Result{Model: q.Target.Model}, nil
}

func TestExternalRetryChecksCurrentAPICatalog(t *testing.T) {
	b, _, _ := newTestBridge(t)
	local := &retryRecorder{}
	b.local = local
	project := b.store.State().Projects[0].ID
	target := namedAPI(t, b, workID, "review")
	target.Executor, target.Model, target.Effort = "codex", "deepseek-v4-pro", "low"
	level := "low"
	offline(t, func(req *http.Request) (*http.Response, error) {
		if req.Method != http.MethodGet {
			t.Error("unexpected direct execution")
		}
		return jsonResponse(fmt.Sprintf(`{"data":[{"id":"deepseek-v4-pro","effort":{"supported_levels":[%q],"default_level":%q}}]}`, level, level)), nil
	})
	refresh := func() {
		catalog, err := b.models(project, "", target)
		if err != nil || len(catalog.Models) != 1 || catalog.Models[0].DefaultEffort != level {
			t.Fatal("catalog not refreshed", err)
		}
	}
	refresh()
	chat := invoke(t, b, "chat.send", workbench.Send{ProjectID: project, Prompt: "initial", Targets: []agent.Target{target}})
	b.service.Wait()
	first := b.store.State().Chats[0].Turns[0].Replies[0]
	if first.Status != "failed" || local.calls != 1 {
		t.Fatal("setup", first.Status, local.calls)
	}
	raw, _ := json.Marshal(data{"chatID": chat["id"], "replyID": first.ID})
	level = "high"
	invoke(t, b, "key.set", data{"route": target.Route, "accountID": workID, "key": "fixture-replacement"})
	refresh()
	_, err := b.dispatch("chat.retry", raw)
	b.service.Wait()
	if err == nil || local.calls != 1 {
		t.Fatal("removed effort reached external executor", local.calls, err)
	}
	implicit := target
	implicit.Effort = ""
	if effective, err := b.EffectiveTarget(implicit); err != nil || effective != implicit {
		t.Fatal("inferred external default", err)
	}
	level = "low"
	refresh()
	if _, err := b.dispatch("chat.retry", raw); err != nil {
		t.Fatal(err)
	}
	b.service.Wait()
	if local.calls != 2 || b.store.State().Chats[0].Turns[0].Replies[0].Status != "done" {
		t.Fatal("valid retry failed")
	}
}

func TestAppendReviewerMatchesOriginalImplicitEffort(t *testing.T) {
	b, _, _ := newTestBridge(t)
	project := b.store.State().Projects[0].ID
	var posts atomic.Int32
	offline(t, func(req *http.Request) (*http.Response, error) {
		if req.Method == http.MethodGet {
			return jsonResponse(`{"data":[{"id":"deepseek-v4-flash","effort":{"supported_levels":["low","high"],"default_level":"high"}}]}`), nil
		}
		posts.Add(1)
		return jsonResponse(completedAnswer), nil
	})
	previous := namedAPI(t, b, workID, "judge")
	previous.Model = "deepseek-v4-flash"
	invoke(t, b, "key.set", data{"route": "glm", "key": "fixture-author"})
	chat := invoke(t, b, "chat.send", workbench.Send{
		ProjectID: project, Prompt: "活动日程",
		Targets: []agent.Target{{Route: "glm", Model: "one"}, {Route: "glm", Model: "two"}},
		Review:  &workbench.ReviewPlan{Target: previous},
	})
	b.service.Wait()
	turn := b.store.State().Chats[0].Turns[0]
	if turn.Judge == nil || turn.Judge.Status != "done" || posts.Load() != 3 {
		t.Fatal("setup", turn.Judge, posts.Load())
	}
	cat, err := b.models(project, "", previous)
	if err != nil {
		t.Fatal(err)
	}
	explicit := previous
	explicit.Effort = cat.Models[0].DefaultEffort
	a, _ := b.EffectiveTarget(previous)
	z, _ := b.EffectiveTarget(explicit)
	if a != z || a.Effort != "high" {
		t.Fatal("test not equivalent")
	}
	review := workbench.Review{ChatID: chat["id"].(string), TurnID: turn.ID, Target: explicit,
		ExpectedReplies: []string{turn.Replies[0].ID, turn.Replies[1].ID}}
	body, _ := json.Marshal(review)
	_, err = b.dispatch("chat.review", body)
	b.service.Wait()
	turn = b.store.State().Chats[0].Turns[0]
	if err == nil || posts.Load() != 3 {
		t.Fatalf("same effective reviewer accepted: err=%v, posts=%d, additional reviewers=%d", err, posts.Load(), len(turn.ExtraJudges))
	}
	if len(turn.ExtraJudges) != 0 || turn.Judge.Target != previous {
		t.Fatal("rejected review changed existing record", turn)
	}
	explicit.Effort = "low"
	review.Target = explicit
	invoke(t, b, "chat.review", review)
	b.service.Wait()
	turn = b.store.State().Chats[0].Turns[0]
	if len(turn.ExtraJudges) != 1 || turn.ExtraJudges[0].Target != explicit || turn.Judge.Target != previous || posts.Load() != 4 {
		t.Fatal("different level did not get its own review", turn, posts.Load())
	}
}
