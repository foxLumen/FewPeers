package main

import (
	"context"
	"slices"
	"sync"

	"fewpeers/internal/agent"
)

// A batch starts on an explicit user action. The stamp survives until its
// last invited reviewer finishes, without copying credentials into a job.
type authorizationStamp struct{}

// Immutable, shared by requests admitted between settings changes. Keep only
// scope and identity, never tokens, paths, arguments or file contents.
type extensionGrant struct {
	id, project, workspace string
	skill                  bool
}
type grants struct {
	revision   uint64
	extensions []extensionGrant
}

func enabledGrants(items []agent.Extension) []extensionGrant {
	var result []extensionGrant
	for _, ext := range items {
		if ext.Enabled {
			result = append(result, extensionGrant{ext.ID, ext.ProjectID, ext.WorkspaceID, ext.Kind == "skill"})
		}
	}
	return result
}

// A queued answer or review may use only the extensions selected at intake.
// A revoked grant stops the request. Newly added grants apply to fresh work.
func (b *bridge) requestExtensions(ctx context.Context, q agent.Request, current []agent.Extension) ([]agent.Extension, error) {
	pinned, ok := ctx.Value(authorizationStamp{}).(grants)
	if !ok {
		return nil, agent.ErrAuthorizationChanged
	}
	var selected []agent.Extension
	for _, g := range pinned.extensions {
		if (!g.skill && q.Access() != "full") || (g.project != "" && g.project != q.ProjectID) || (g.workspace != "" && g.workspace != q.WorkspaceID) {
			continue
		}
		i := slices.IndexFunc(current, func(ext agent.Extension) bool { return ext.ID == g.id })
		if i < 0 || !current[i].Enabled || current[i].ProjectID != g.project || current[i].WorkspaceID != g.workspace {
			return nil, agent.ErrAuthorizationChanged
		}
		selected = append(selected, b.attachToken(current[i]))
	}
	return selected, nil
}

type authorization struct {
	mu         sync.Mutex
	revision   uint64
	extensions []extensionGrant
	changed    map[string]uint64
	active     map[*operation]context.CancelCauseFunc
	tokens     map[string]string
}

type operation struct {
	subjects []string
}

// PinAuthorization records the current grant once. A queued submission
// keeps the grant from intake through Service and the runner.
func (b *bridge) PinAuthorization(ctx context.Context) context.Context {
	if ctx.Value(authorizationStamp{}) != nil {
		return ctx
	}
	b.auth.mu.Lock()
	defer b.auth.mu.Unlock()
	return context.WithValue(ctx, authorizationStamp{}, grants{b.auth.revision, b.auth.extensions})
}

func (a *authorization) check(ctx context.Context, subject string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.checkLocked(ctx, subject)
}

func (a *authorization) checkLocked(ctx context.Context, subject string) error {
	stamp, ok := ctx.Value(authorizationStamp{}).(grants)
	if !ok || a.changed[subject] > stamp.revision {
		return agent.ErrAuthorizationChanged
	}
	return ctx.Err()
}

// Check and subscribe under one lock, so a change between preflight and
// actual dispatch cannot miss either the queue or a running operation.
func (a *authorization) watch(ctx context.Context, slot string, extensions []agent.Extension, related ...string) (context.Context, func(), error) {
	subjects := slices.Clone(related)
	if slot != "" {
		subjects = append(subjects, slot)
	}
	for _, ext := range extensions {
		subjects = append(subjects, ext.ID)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, subject := range subjects {
		if err := a.checkLocked(ctx, subject); err != nil {
			return nil, nil, err
		}
	}
	ctx, cancel := agent.WithRevocableAccess(ctx)
	op := &operation{subjects: subjects}
	if a.active == nil {
		a.active = make(map[*operation]context.CancelCauseFunc)
	}
	a.active[op] = cancel
	return ctx, func() {
		a.mu.Lock()
		delete(a.active, op)
		a.mu.Unlock()
		cancel(nil)
	}, nil
}

func (a *authorization) revoke(subject string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.revokeLocked(subject)
}

func (a *authorization) revokeLocked(subject string) {
	if a.changed == nil {
		a.changed = map[string]uint64{}
	}
	a.revision++
	a.changed[subject] = a.revision
	for op, cancel := range a.active {
		if slices.Contains(op.subjects, subject) {
			cancel(agent.ErrAuthorizationChanged)
		}
	}
}

func (a *authorization) setToken(id, token string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.tokens[id] == token {
		return
	}
	a.revokeLocked(id)
	if token == "" {
		delete(a.tokens, id)
		return
	}
	if a.tokens == nil {
		a.tokens = map[string]string{}
	}
	a.tokens[id] = token
}

func (b *bridge) attachToken(ext agent.Extension) agent.Extension {
	if ext.Kind == "http" {
		b.auth.mu.Lock()
		ext.Token = b.auth.tokens[ext.ID]
		b.auth.mu.Unlock()
	}
	return ext
}
