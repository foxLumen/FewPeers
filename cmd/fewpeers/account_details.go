package main

import (
	"context"
	"errors"

	"fewpeers/internal/agent"
)

type accountDetailSource interface {
	AccountDetails(context.Context, agent.Target, string) (agent.AccountDetails, error)
}

func (b *bridge) accountDetails(projectID, workspaceID string, target agent.Target) (any, error) {
	parent := b.PinAuthorization(b.ctx)
	state := b.store.State()
	if !state.HasAccount(target) || target.Executor != "" || target.Effort != "" || target.ServiceTier != "" {
		return nil, errInput
	}
	root, _, err := state.ResolveWorkspace(projectID, workspaceID)
	if err != nil {
		return nil, err
	}
	if err := b.AccountReady(parent, target); err != nil {
		return nil, err
	}
	ctx, release, err := b.auth.watch(parent, target.CredentialSlot(), nil)
	if err != nil {
		return nil, err
	}
	defer release()
	var details agent.AccountDetails
	if agent.IsAPI(target.Route) {
		details, err = b.core.AccountDetails(ctx, target)
	} else {
		source, ok := b.local.(accountDetailSource)
		if !ok {
			return nil, errors.New("当前连接未提供账号信息")
		}
		// The client can select a different login in another directory.
		// Use the same workspace snapshot as the account preflight.
		folder, folderErr := b.local.Folder(projectID, root)
		if folderErr != nil {
			return nil, folderErr
		}
		details, err = source.AccountDetails(ctx, target, folder)
	}
	state = b.store.State()
	current, _, scopeErr := state.ResolveWorkspace(projectID, workspaceID)
	if scopeErr != nil || current != root || b.auth.check(ctx, target.CredentialSlot()) != nil || !state.HasAccount(target) {
		return nil, agent.ErrAuthorizationChanged
	}
	if err != nil {
		return nil, err
	}
	return details, nil
}
