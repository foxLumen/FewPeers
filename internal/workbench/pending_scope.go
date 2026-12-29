package workbench

import (
	"context"
	"errors"

	"fewpeers/internal/agent"
)

// Snapshot the last committed scope edit at pipe intake, before a goroutine
// can wait for login, capability checks or another transaction. This stamp
// is process-local: neither queued requests nor unsent drafts survive restart.
type workspaceStamp struct{}

func (s *Store) PinWorkspace(ctx context.Context) context.Context {
	if ctx.Value(workspaceStamp{}) != nil {
		return ctx
	}
	return context.WithValue(ctx, workspaceStamp{}, int(s.scopeClock.Load()))
}

var errWorkspaceChanged = errors.New("工作区授权已变化，请重新选择资料并核对发送范围。")

// Called with the store locked, in the same transaction as the dispatch.
// Ordinary edits (including renames) and unrelated scopes do not revoke it.
func (s *Store) scopeChanged(project, workspace, chat string) int {
	return max(s.lastScopeEdit["project/"+project], s.lastScopeEdit["workspace/"+workspace], s.lastScopeEdit["chat/"+chat])
}

func (s *Store) checkWorkspace(ctx context.Context, q agent.Request) error {
	stamp, ok := ctx.Value(workspaceStamp{}).(int)
	if !ok || stamp < s.scopeChanged(q.ProjectID, q.WorkspaceID, q.ChatID) {
		return errWorkspaceChanged
	}
	return nil
}

// A pick can predate the pipe request. Compare its original snapshot even if
// the user moved a chat or removed a root and later restored the same path.
// Once saved, revocation is tracked on the stored reference itself.
func (s *Store) checkNewPicks(chat *Chat, files []agent.Material) error {
	changed := s.scopeChanged(chat.ProjectID, chat.WorkspaceID, chat.ID)
	for i, file := range files {
		if file.Source == nil || file.Source.Revision == nil {
			continue
		}
		if *file.Source.Revision < changed {
			return errWorkspaceChanged
		}
		source := *file.Source
		source.Revision = nil
		files[i].Source = &source
	}
	return nil
}
