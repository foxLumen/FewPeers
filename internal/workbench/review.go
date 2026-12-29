package workbench

import (
	"context"
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

	"fewpeers/internal/agent"
)

var (
	errReviewLimit        = errors.New("评审人数超过当前上限，请在设置中调整")
	errReviewConfirmation = errors.New("请重新打开评审确认本次发送的回答")
)

func (plan ReviewPlan) validate() error {
	if len(plan.More) > 3 {
		return errReviewLimit
	}
	if utf8.RuneCountInString(plan.Criteria) > 3000 {
		return errors.New("评审要求最多 3000 字")
	}
	return nil
}

func (plan ReviewPlan) targets() []agent.Target {
	return append([]agent.Target{plan.Target}, plan.More...)
}

func (turn *Turn) judges() []*Reply {
	return turn.replies()[len(turn.Replies):]
}

// Older native API replies may omit a default effort. Compare only the
// matching account, model and mode. Adding a new reviewer must not re-open
// unrelated old accounts or reinterpret their saved requests.
func (s *Service) sameReviewer(a, b agent.Target) bool {
	a, b = a.Selection(), b.Selection()
	if a == b {
		return true
	}
	if !agent.IsAPI(a.Route) || a.Effort != "" && b.Effort != "" {
		return false
	}
	if a.Effort != "" {
		a, b = b, a
	}
	explicit := b
	b.Effort = ""
	if a != b {
		return false
	}
	guard, ok := s.runner.(selectionGuard)
	if !ok {
		return false
	}
	current, err := guard.EffectiveTarget(a)
	return err == nil && current == explicit
}

func (turn *Turn) selectedReviewer(id string) (*Reply, error) {
	if id == "" {
		return nil, nil
	}
	for _, reply := range turn.judges() {
		if reply.ID == id && (reply.Status == "failed" || reply.Status == "stopped") {
			return reply, nil
		}
	}
	return nil, errors.New("选中的评审已变化，请重新确认")
}

func (turn *Turn) checkReviewPreview(expected []string) error {
	if len(expected) == 0 {
		return errReviewConfirmation
	}
	var actual []string
	for _, reply := range turn.Replies {
		if reply.Status == "done" {
			actual = append(actual, reply.ID)
		}
	}
	// Retrying an answer changes its ID. Compare the same set and order
	// that was shown with the question and candidate materials.
	if !slices.Equal(actual, expected) {
		return errors.New("待评审的回答已变化，请重新确认评审范围")
	}
	return nil
}

func (turn *Turn) selfReview(target agent.Target) bool {
	model := func(id string) string {
		if target.Route == "cursor" {
			id = strings.TrimSuffix(id, "-fast")
		}
		return (agent.Target{Route: target.Route, Model: id}).Selection().Model
	}
	chosen := model(target.Model)
	for _, answer := range turn.Replies {
		if answer.Status != "done" || answer.Target.Route != target.Route {
			continue
		}
		if chosen == "" || (answer.Target.Model == "" && answer.ModelUsed == "") ||
			model(answer.Target.Model) == chosen || (answer.ModelUsed != "" && model(answer.ModelUsed) == chosen) {
			return true
		}
	}
	return false
}

// Old workspaces may lack the login of a failed reviewer or a pending
// invitation. Loading today's model list cannot identify that recipient.
// Explicit consent expires with the failed reply or with the invitation.
func (turn *Turn) checkReassignment(in Review, retry *Reply) error {
	var source string
	switch {
	case retry != nil:
		if needsVerifiedLogin(retry.Target) {
			source = retry.ID
		}
	case turn.Judge != nil:
		if turn.Judge.Status != "done" && len(turn.ExtraJudges) == 0 && needsVerifiedLogin(turn.Judge.Target) {
			source = turn.Judge.ID
		}
	case turn.RequestedJudge != nil:
		if needsVerifiedLogin(*turn.RequestedJudge) || slices.ContainsFunc(turn.ExtraRequested, needsVerifiedLogin) {
			source = turn.ID
		}
	}
	if source != in.ReassignFrom {
		return errors.New("无法核对原评审账号，请重新确认本次评审的接收者")
	}
	return nil
}

// Manual reviews must confirm the completed answers and any self-review.
// Only reviewAfterBatch supplies nil after verifying the invitation saved at send time.
func (s *Service) prepareReviews(st *State, chat *Chat, turn *Turn, plan ReviewPlan, confirmation *Review) ([]job, error) {
	if chat.Archived {
		return nil, errors.New("请先恢复已归档的对话")
	}
	var retry *Reply
	if confirmation != nil {
		if err := turn.checkReviewPreview(confirmation.ExpectedReplies); err != nil {
			return nil, err
		}
		var err error
		retry, err = turn.selectedReviewer(confirmation.RetryReplyID)
		if err != nil {
			return nil, err
		}
		if retry != nil && len(plan.More) != 0 {
			return nil, errors.New("仅可重试选中的一份评审")
		}
		if err := turn.checkReassignment(*confirmation, retry); err != nil {
			return nil, err
		}
	}
	if err := plan.validate(); err != nil {
		return nil, err
	}
	targets := plan.targets()
	if err := checkTeam(targets); err != nil {
		return nil, err
	}
	if confirmation != nil && !confirmation.SelfConfirmed && slices.ContainsFunc(targets, turn.selfReview) {
		return nil, errors.New("请确认让参与回答的同一模型独立评审")
	}
	folder, related, err := st.resolveWorkspace(chat.ProjectID, chat.WorkspaceID)
	if err != nil {
		return nil, err
	}
	_, limit := st.limits()
	if len(targets) > limit {
		return nil, errReviewLimit
	}
	group := len(turn.ExtraJudges) > 0
	replaceSingle := turn.Judge != nil && turn.Judge.Status != "done" && !group && len(targets) == 1
	criteria := strings.TrimSpace(plan.Criteria)
	if turn.Judge != nil && !replaceSingle {
		if criteria != "" && criteria != turn.Criteria {
			return nil, errors.New("追加评审需沿用本轮评审要求")
		}
		criteria = turn.Criteria
	}
	jobs := make([]job, 0, len(targets))
	for _, target := range targets {
		slot := retry
		if replaceSingle {
			slot = turn.Judge
		} else {
			for _, existing := range turn.judges() {
				if existing == retry || !s.sameReviewer(existing.Target, target) {
					continue
				}
				if existing.Status == "done" {
					return nil, errors.New("本轮已有这位评审者的结果")
				}
				if retry != nil {
					return nil, errors.New("这位评审者已参加本轮评审，请另选一位")
				}
				slot = existing
			}
		}
		if slot != nil && (confirmation == nil || (group && retry == nil)) {
			return nil, errReviewConfirmation
		}
		request, err := buildReview(*turn, target, criteria, folder)
		if err != nil {
			return nil, err
		}
		request.Parallel = len(targets) > 1
		fresh := newReply(target)
		switch {
		case slot != nil:
			fresh.Backup = turn.beforeRetry(slot, true)
			*slot = fresh
		case turn.Judge == nil:
			turn.Judge = &fresh
		case 1+len(turn.ExtraJudges) >= limit:
			return nil, errReviewLimit
		default:
			turn.ExtraJudges = append(turn.ExtraJudges, fresh)
		}
		jobs = append(jobs, makeJob(chat, fresh, request, related))
	}
	turn.Criteria = criteria
	turn.RequestedJudge, turn.ExtraRequested = nil, nil
	chat.Updated = timestamp()
	return jobs, nil
}

// The only trigger is an explicitly opted-in, still active send. A record of
// a prior invitation on disk never authorizes a restart, retry or follow-up.
func (s *Service) reviewAfterBatch(ctx context.Context, first agent.Request, invitation ReviewPlan) {
	var jobs []job
	err := s.withImageCheck(ctx, func(batch *imageBatch) error {
		return s.store.change(func(st *State) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			chat := st.chat(first.ChatID)
			if chat == nil || len(chat.Turns) == 0 || chat.ProjectID != first.ProjectID || chat.WorkspaceID != first.WorkspaceID {
				return errors.New("原对话不可用或已移动")
			}
			turn := &chat.Turns[len(chat.Turns)-1]
			if turn.Replies[0].ID != first.ReplyID || turn.RequestedJudge == nil || turn.Judge != nil {
				return errors.New("未指定评审者")
			}
			for _, reply := range turn.Replies {
				if reply.Status != "done" {
					return errors.New("未集齐全部回答")
				}
			}
			if *turn.RequestedJudge != invitation.Target || !slices.Equal(turn.ExtraRequested, invitation.More) || turn.Criteria != invitation.Criteria {
				return errors.New("原评审邀请已变化")
			}
			var err error
			jobs, err = s.prepareReviews(st, chat, turn, invitation, nil)
			if err != nil {
				return err
			}
			if err = s.store.checkWorkspace(ctx, jobs[0].request); err != nil {
				return err
			}
			if err = s.store.prepareMaterials(jobs); err != nil {
				return err
			}
			if jobs[0].request.Folder != first.Folder || !slices.Equal(jobs[0].request.Related, first.Related) {
				return errors.New("授权目录已变化")
			}
			if err := s.checkSelection(jobs, nil); err != nil {
				return err
			}
			for _, entry := range jobs {
				if err := s.checkAccount(ctx, st, entry.request.Target); err != nil {
					return err
				}
			}
			if err := batch.check(jobs, nil); err != nil {
				return err
			}
			return ctx.Err()
		})
	})
	if err != nil {
		if ctx.Err() == nil {
			s.notify(Event{Kind: "error", ChatID: first.ChatID, Error: "未能开始预先邀请的评审，请检查回答、账号、目录和可用空间。"})
		}
		return
	}
	s.notify(Event{Kind: "changed", ChatID: first.ChatID})
	s.runBatch(ctx, first.ChatID, jobs)
}
