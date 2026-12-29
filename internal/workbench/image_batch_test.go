package workbench

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"fewpeers/internal/agent"
)

type photoCheck struct {
	store   *Store
	calls   atomic.Int32
	inspect func(agent.Target) error
}

func (p *photoCheck) ImageInputReady(_ context.Context, target agent.Target, project, folder string) error {
	// Reading state here would deadlock if a probe was started in a transaction.
	current := p.store.State().Projects[0]
	if project != current.ID || folder != current.Folder {
		return errors.New("wrong scope")
	}
	return p.inspect(target)
}
func (p *photoCheck) Run(_ context.Context, _ agent.Request, emit func(agent.Progress)) (agent.Result, error) {
	p.calls.Add(1)
	emit(agent.Progress{Delta: "已看到图片"})
	return agent.Result{}, nil
}
func TestNoPhotoLeavesWhenOneRecipientRejectsImages(t *testing.T) {
	for _, mode := range []string{"answer", "planned", "manual", "allowed"} {
		t.Run(mode, func(t *testing.T) {
			store := mustOpen(t, t.TempDir())
			incapable := agent.Target{Route: "grok", Model: "text-only", LoginID: historyLogin}
			runner := &photoCheck{store: store, inspect: func(target agent.Target) error {
				if target == incapable && mode != "allowed" {
					return errors.New("模型不支持图片")
				}
				return nil
			}}
			svc := NewService(store, runner, nil)
			in := question(store, google)
			in.Files = []agent.Material{samplePhoto(t, 5)}
			switch mode {
			case "planned":
				in.Review = &ReviewPlan{Target: chatGPT, More: []agent.Target{incapable}}
			case "answer", "allowed":
				in.Targets = append(in.Targets, incapable)
			}
			id, err := svc.Start(t.Context(), in)
			svc.Wait()
			if mode == "manual" {
				if err != nil {
					t.Fatal(err)
				}
				turn := store.State().Chats[0].Turns[0]
				err = svc.Judge(t.Context(), Review{ChatID: id, TurnID: turn.ID, Target: chatGPT,
					More: []agent.Target{incapable}, ExpectedReplies: []string{turn.Replies[0].ID}})
				svc.Wait()
			}
			calls, chats := runner.calls.Load(), store.State().Chats
			if mode == "allowed" {
				if err != nil || calls != 2 || len(chats) != 1 {
					t.Fatalf("valid group rejected: %d %v", calls, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), "图片") {
				t.Fatalf("expected to reject before dispatch, actual calls %d, err %v", calls, err)
			}
			if mode == "manual" {
				if calls != 1 || chats[0].Turns[0].Judge != nil {
					t.Fatal("partial review")
				}
			} else if calls != 0 || len(chats) != 0 {
				t.Fatal("accepted a partial group")
			}
		})
	}
}

type gatedReviewImages struct {
	checking chan struct{}
	allow    chan struct{}
	attempts atomic.Int32
	reviews  atomic.Int32
}

func (r *gatedReviewImages) ImageInputReady(ctx context.Context, target agent.Target, _, _ string) error {
	if target.Route == "pi" {
		close(r.checking)
		select {
		case <-r.allow:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

func (r *gatedReviewImages) Run(_ context.Context, q agent.Request, emit func(agent.Progress)) (agent.Result, error) {
	if q.Review {
		r.reviews.Add(1)
		if strings.Contains(q.Messages[0].Content, "unseen B") {
			return agent.Result{}, errors.New("unconfirmed candidate included")
		}
	} else if q.Target.Route == "codex" {
		if r.attempts.Add(1) == 1 {
			return agent.Result{}, errors.New("failed B")
		}
		emit(agent.Progress{Delta: "unseen B"})
	}
	emit(agent.Progress{Delta: "visible"})
	return agent.Result{}, nil
}

func TestReviewPinsVisibleCandidatesWhileCheckingImages(t *testing.T) {
	store := mustOpen(t, t.TempDir())
	r := &gatedReviewImages{checking: make(chan struct{}), allow: make(chan struct{})}
	svc := NewService(store, r, nil)
	in := question(store, google, chatGPT)
	in.Files = []agent.Material{samplePhoto(t, 1)}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	id, err := svc.Start(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	svc.Wait()
	turn := store.State().Chats[0].Turns[0]
	if turn.Replies[0].Status != "done" || turn.Replies[1].Status == "done" {
		t.Fatal("expected incomplete group")
	}
	review := Review{ChatID: id, TurnID: turn.ID, Target: agent.Target{Route: "pi", Model: "review"},
		ExpectedReplies: []string{turn.Replies[0].ID}}
	accepted := make(chan error, 1)
	go func() { accepted <- svc.Judge(ctx, review) }()
	select {
	case <-r.checking:
	case err := <-accepted:
		t.Fatal("expected pending check", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	retryErr := svc.Retry(ctx, id, turn.Replies[1].ID)
	svc.Wait()
	close(r.allow)
	if err := <-accepted; err != nil {
		t.Fatal(err)
	}
	svc.Wait()
	if !errors.Is(retryErr, errBusy) || r.attempts.Load() != 1 || r.reviews.Load() != 1 || store.State().Chats[0].Turns[0].Judge.Status != "done" {
		t.Fatalf("a competing retry changed the previewed answers, retry=%v, B calls=%d, reviews=%d", retryErr, r.attempts.Load(), r.reviews.Load())
	}
}

func TestReviewRejectsOutdatedPreview(t *testing.T) {
	store := mustOpen(t, t.TempDir())
	r := &gatedReviewImages{}
	svc := NewService(store, r, nil)
	ctx := t.Context()
	id, err := svc.Start(ctx, question(store, google, chatGPT))
	if err != nil {
		t.Fatal(err)
	}
	svc.Wait()
	turn := store.State().Chats[0].Turns[0]
	if err := svc.Retry(ctx, id, turn.Replies[1].ID); err != nil {
		t.Fatal(err)
	}
	svc.Wait()
	review := Review{ChatID: id, TurnID: turn.ID, Target: ds}
	raw, _ := json.Marshal(map[string][]string{"expectedReplies": {turn.Replies[0].ID}})
	if err := json.Unmarshal(raw, &review); err != nil {
		t.Fatal(err)
	}
	err = svc.Judge(ctx, review)
	svc.Wait()
	if err == nil || r.reviews.Load() != 0 {
		t.Fatal("sent a reply not listed in the review preview", err)
	}
}

// The 0.2 format can hold a verified native session and an actual reply
// model without an explicit picker choice. A new default is not evidence
// about the capabilities of that original thread.
func TestLegacyCodexImageTargets(t *testing.T) {
	for _, tc := range []struct {
		name, used                       string
		parallel, defaultText, judgeText bool
		want                             int
	}{
		{"changed-explicit", "actual", true, false, false, 0},
		{"text-in-group", "text-only", true, false, false, 0},
		{"missing-in-group", "", true, false, false, 0},
		{"invalid-in-group", "invalid model", true, false, false, 0},
		{"vision-in-group", "vision", true, true, false, 2},
		{"text-alone", "text-only", false, false, false, 0},
		{"vision-alone", "vision", false, true, false, 1},
		{"single-determined-on-resume", "", false, true, false, 1},
		{"review-still-checked", "", false, true, true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := mustOpen(t, t.TempDir())
			project := store.State().Projects[0].ID
			id := newID()
			known := historyCodex
			if tc.name == "changed-explicit" {
				known.Model = "selected"
			}
			targets := []agent.Target{known}
			replies := []Reply{{ID: newID(), Status: "done", Text: "历史", Target: known, NativeID: "thread", NativeVersion: historyCheckpoint("codex", "turn"), ModelUsed: tc.used}}
			if tc.parallel {
				targets = append(targets, google)
				replies = append(replies, Reply{ID: newID(), Status: "done", Text: "乙", Target: google})
			}
			if err := store.change(func(st *State) error {
				st.Chats = []Chat{{ID: id, ProjectID: project, Title: "旧会话", Turns: []Turn{{ID: newID(), Prompt: "问题", Replies: replies}}}}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			var judgeInspected atomic.Bool
			runner := &photoCheck{store: store, inspect: func(target agent.Target) error {
				if target.Route == "grok" {
					judgeInspected.Store(true)
				}
				if target.Model == "text-only" || target.Route == "codex" && target.Model == "" && tc.defaultText {
					return errors.New("不支持图片")
				}
				return nil
			}}
			svc := NewService(store, runner, nil)
			in := Send{ChatID: id, ProjectID: project, Targets: targets, Prompt: "检查", Files: []agent.Material{samplePhoto(t, 5)}}
			if tc.judgeText {
				in.Review = &ReviewPlan{Target: agent.Target{Route: "grok", LoginID: historyLogin, Model: "text-only"}}
			}
			_, err := svc.Start(t.Context(), in)
			svc.Wait()
			if calls := int(runner.calls.Load()); calls != tc.want || (tc.want == 0) != (err != nil) || tc.judgeText && !judgeInspected.Load() {
				t.Fatalf("expected %d calls, got %d (judge checked=%t), error %v", tc.want, calls, judgeInspected.Load(), err)
			}
			turns := store.State().Chats[0].Turns
			if tc.want == 0 && len(turns) != 1 || turns[0].Replies[0].Target != known || turns[len(turns)-1].Replies[0].Target != known {
				t.Fatal("modified authors or accepted part of a rejected turn")
			}
		})
	}
}

func TestReopenCodexImageModelOnUntouchedOrigin(t *testing.T) {
	store := mustOpen(t, t.TempDir())
	project := store.State().Projects[0].ID
	item := agent.Session{Target: historyCodex, NativeID: "thread", Version: historyCheckpoint("codex", "v1"), Title: "未指定型号"}
	if _, err := store.Import(project, item); err != nil {
		t.Fatal(err)
	}
	item.Target.Model = "vision"
	preview, err := store.PreviewImport(project, "", item)
	if err != nil || preview.Model != "vision" || store.State().Chats[0].Origin.Target.Model != "" {
		t.Fatalf("preview lost newly reported model or mutated state: %v, %v", preview, err)
	}
	chat, err := store.Import(project, item)
	if err != nil || chat.Origin.Target != item.Target {
		t.Fatalf("failed to bind a verified model: %v", err)
	}
	item.Target.Model = "text-only"
	if _, err := store.Import(project, item); err == nil {
		t.Fatal("accepted changed original model")
	}
}

func TestPiLegacyImageTargetRequiresProviderInParallel(t *testing.T) {
	for _, used := range []string{"", "short", "vendor/short"} {
		t.Run(used, func(t *testing.T) {
			pi := agent.Target{Route: "pi"}
			replies := []Reply{{ID: "pi", Status: "done", Target: pi, ModelUsed: used, NativeID: "session", NativeVersion: historyCheckpoint("pi", "v1")}}
			for _, parallel := range []bool{false, true} {
				now := Turn{ID: "new", Prompt: "看图", Replies: []Reply{{Target: pi}}, Files: []agent.Material{samplePhoto(t, 5)}}
				if parallel {
					now.Replies = append(now.Replies, Reply{Target: google})
				}
				chat := Chat{Turns: []Turn{{ID: "old", Prompt: "历史", Replies: replies}, now}}
				q, err := buildRequest(&chat, 1, now.Replies[0], "")
				if err != nil {
					t.Fatal(err)
				}
				jobs := []job{{request: q}}
				if parallel {
					jobs = append(jobs, job{request: agent.Request{Target: google, Files: now.Files}})
				}
				var batch imageBatch
				err = batch.check(jobs, nil)
				if used == "vendor/short" {
					if err != errInspectImages || len(batch.targets) != len(jobs) || batch.targets[0].Model != used {
						t.Fatalf("lost exact Pi model %v %+v", err, batch.targets)
					}
				} else if parallel && (err == nil || err == errInspectImages) || !parallel && err != nil {
					t.Errorf("unresolved Pi model should only be checked on single resume, parallel=%v err=%v", parallel, err)
				}
			}
		})
	}
}
