package workbench

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"

	"fewpeers/internal/agent"
)

// The runner receives only the destination and folder during this check.
// No selected files, questions, session contents or approvals leave the store.
type imageGuard interface {
	ImageInputReady(context.Context, agent.Target, string, string) error
}

type imageBatch struct {
	location ExpectedLocation
	targets  []agent.Target
}

var errInspectImages = errors.New("正在核对接收图片的助手")

// Called at the end of a proposed transaction, before any dispatch. An image
// batch requires a fresh capability check outside the service and store locks.
// Retry the transaction once so concurrent edits, revocations and file changes
// are also checked against the state that will actually be committed.
func (batch *imageBatch) check(jobs []job, invitation *ReviewPlan) error {
	if batch == nil || len(jobs) == 0 {
		return nil
	}
	first := jobs[0].request
	var targets []agent.Target
	hasImages := false
	for _, j := range jobs {
		q := j.request
		if !agent.HasImages(q.Files) {
			continue
		}
		hasImages = true
		unknown := q.Target.Route == "codex" && q.Target.Model == "" ||
			q.Target.Route == "pi" && !strings.Contains(q.Target.Model, "/")
		if q.NativeID != "" && unknown {
			// Some old threads only identify their model on resume. A single
			// sender can check it before turn/start. In parallel, no other
			// participant may start while this capability is unresolved.
			if len(jobs) > 1 {
				return errors.New("无法提前核对原会话是否支持图片，未发送给任何助手。请移除图片，或引用到新对话并选择型号")
			}
			continue
		}
		targets = append(targets, q.Target)
	}
	if hasImages && invitation != nil {
		targets = append(targets, invitation.targets()...)
	}
	if batch.targets != nil {
		if !batch.location.matches(first) || !slices.Equal(batch.targets, targets) {
			return errors.New("接收图片的助手或工作区已变化，请重新核对")
		}
		return nil
	}
	if len(targets) == 0 {
		return nil
	}
	batch.location = ExpectedLocation{ProjectID: first.ProjectID, WorkspaceID: first.WorkspaceID, Folder: first.Folder, Related: slices.Clone(first.Related)}
	batch.targets = targets
	return errInspectImages
}

func (s *Service) withImageCheck(ctx context.Context, accept func(*imageBatch) error) error {
	inspector, ok := s.runner.(imageGuard)
	if !ok {
		return accept(nil)
	}
	var batch imageBatch
	if err := accept(&batch); err != errInspectImages {
		return err
	}
	var checks sync.WaitGroup
	failures := make([]error, len(batch.targets))
	for i, t := range batch.targets {
		checks.Go(func() {
			failures[i] = inspector.ImageInputReady(ctx, t, batch.location.ProjectID, batch.location.Folder)
		})
	}
	checks.Wait()
	for _, err := range failures {
		if err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return accept(&batch)
}
