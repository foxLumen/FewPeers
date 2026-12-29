package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"fewpeers/internal/agent"
	"fewpeers/internal/workbench"
)

func (b *bridge) approver(chatID, replyID string) agent.Approver {
	return func(ctx context.Context, act agent.Approval) bool {
		if ctx.Err() != nil {
			return false
		}
		id := rand.Text()
		ch := make(chan bool, 1)
		b.approvals.Store(id, ch)
		defer func() {
			b.approvals.Delete(id)
			b.write(response{Event: data{"kind": "approval.closed", "approvalID": id}})
		}()
		b.write(response{Event: data{"kind": "approval", "purpose": act.Kind, "approvalID": id, "chatID": chatID, "replyID": replyID, "title": act.Title, "detail": act.Detail}})
		select {
		case <-ctx.Done():
			return false
		case <-b.ctx.Done():
			return false
		case <-time.After(5 * time.Minute):
			return false
		case allow := <-ch:
			return allow && ctx.Err() == nil && b.ctx.Err() == nil
		}
	}
}
func (b *bridge) decide(id string, allow *bool) error {
	if allow == nil {
		return errInput
	}
	value, ok := b.approvals.LoadAndDelete(id)
	if !ok {
		return errors.New("这项操作已结束或过期")
	}
	value.(chan bool) <- *allow
	return nil
}

type catalogSource interface {
	Catalog(context.Context, agent.Target, string) (agent.Catalog, error)
}
type capabilityFilter interface {
	FilterCatalog(context.Context, agent.Target, agent.Catalog) (agent.Catalog, error)
}

func (b *bridge) models(project, workspace string, t agent.Target) (agent.Catalog, error) {
	var out agent.Catalog
	parent := b.PinAuthorization(b.ctx)
	state := b.store.State()
	if !state.HasAccount(t) || !state.Linked(t) {
		return out, errors.New("请先保存所选账号")
	}
	if err := b.AccountReady(parent, t); err != nil {
		return out, err
	}
	parent, release, err := b.auth.watch(parent, t.CredentialSlot(), nil, linkSubject(t))
	if err != nil {
		return out, err
	}
	defer release()
	if agent.IsAPI(t.Route) {
		ctx, cancel := context.WithTimeout(parent, 35*time.Second)
		defer cancel()
		provider := agent.Target{Route: t.Route, AccountID: t.AccountID}
		catalog, err := b.core.Catalog(ctx, provider)
		if err != nil || t.Executor == "" {
			return catalog, err
		}
		filter, ok := b.local.(capabilityFilter)
		if !ok {
			return out, errors.New("当前平台无法核对这个模型服务")
		}
		return filter.FilterCatalog(ctx, t, catalog)
	}
	source, ok := b.local.(catalogSource)
	if !ok {
		return out, errors.New("当前连接不支持列出模型")
	}
	err = b.withWorkspaceContext(parent, project, workspace, func(ctx context.Context, folder string) error {
		var err error
		out, err = source.Catalog(ctx, t, folder)
		return err
	})
	return out, err
}

// A Markdown path identifies a picture only inside the original primary
// workspace. A search preview has a selected workspace but no local chat yet.
type pictureScope struct {
	ExpectedFolder, ChatID, TurnID string
}

func (s pictureScope) matches(state *workbench.State, project, workspace, folder string) bool {
	if s.ExpectedFolder == "" || s.ExpectedFolder != folder {
		return false
	}
	if s.ChatID == "" {
		return s.TurnID == ""
	}
	for _, chat := range state.Chats {
		if chat.ID != s.ChatID || chat.Archived || chat.ProjectID != project || chat.WorkspaceID != workspace {
			continue
		}
		if s.TurnID == "" {
			return chat.Origin != nil && !chat.OriginLocationRevoked
		}
		return slices.ContainsFunc(chat.Turns, func(t workbench.Turn) bool { return t.ID == s.TurnID && !t.LocationRevoked })
	}
	return false
}

func (b *bridge) workspaceAction(method string, raw json.RawMessage) (any, error) {
	var p struct {
		pictureScope
		ID, Action, WorkspaceID, ProjectID, Path, Key, Query string
		Confirmed, MakeDefault, Detach                       bool
		Target                                               agent.Target
		Allow                                                *bool
		Root                                                 int
	}
	if err := decode(raw, &p); err != nil {
		return nil, err
	}
	ok := data{"ok": true}
	if method == "extension.save" || method == "extension.remove" || ((method == "project.edit" || method == "workspace.edit") && p.Action == "delete") {
		defer b.refreshAuthorizations(b.store.State().Extensions)
	}
	switch method {
	case "workspace.save":
		var w workbench.Workspace
		if err := decode(raw, &w); err != nil {
			return nil, err
		}
		return b.store.SaveWorkspace(p.ProjectID, w)
	case "workspace.edit":
		return ok, b.store.EditWorkspace(p.ProjectID, p.ID, p.Action)
	case "project.edit":
		return ok, b.store.EditProject(p.ProjectID, p.Action)
	case "chat.move":
		return ok, b.store.MoveChat(p.ID, p.ProjectID, p.WorkspaceID, p.Detach)
	case "preferences.save":
		return ok, b.store.UpdatePreferences(func(current *workbench.Preferences) error {
			return decode(raw, current)
		})
	case "models.list":
		return b.models(p.ProjectID, p.WorkspaceID, p.Target)
	case "models.save":
		var item workbench.ModelRule
		if err := decode(raw, &item); err != nil {
			return nil, err
		}
		if p.Action == "reset" {
			return ok, b.store.DeleteModelRule(item)
		}
		return ok, b.store.SaveModelRule(item, p.MakeDefault)
	case "approval.answer":
		return ok, b.decide(p.ID, p.Allow)
	case "files.list", "files.reference", "files.read":
		return b.files(method, p.ProjectID, p.WorkspaceID, p.Root, p.Path, p.Query, p.pictureScope)
	case "extension.save":
		var ext agent.Extension
		if err := decode(raw, &ext); err != nil {
			return nil, err
		}
		return b.store.SaveExtension(ext)
	case "extension.remove":
		return ok, b.store.RemoveExtension(p.ID)
	case "extension.key", "extension.probe":
		parent := b.PinAuthorization(b.ctx)
		st := b.store.State()
		for _, ext := range st.Extensions {
			if ext.ID != p.ID {
				continue
			}
			if method == "extension.key" {
				if ext.Kind != "http" {
					return nil, errInput
				}
				ext.Token = p.Key
				if err := agent.CheckExtension(ext); err != nil {
					return nil, err
				}
				b.auth.setToken(p.ID, p.Key)
				return ok, nil
			}
			if !ext.Enabled {
				return nil, errors.New("请先启用该技能或工具")
			}
			if ext.Kind != "skill" && !p.Confirmed {
				return nil, errors.New("请确认要连接的工具")
			}
			if ext.ProjectID != "" && (ext.ProjectID != p.ProjectID || ext.WorkspaceID != "" && ext.WorkspaceID != p.WorkspaceID) {
				return nil, errors.New("工具不属于当前工作区")
			}
			dir, _, err := st.ResolveWorkspace(p.ProjectID, p.WorkspaceID)
			if err != nil {
				return nil, err
			}
			parent, release, err := b.auth.watch(parent, "", []agent.Extension{ext})
			if err != nil {
				return nil, err
			}
			defer release()
			ctx, cancel := context.WithTimeout(parent, 20*time.Second)
			defer cancel()
			tools, err := agent.ProbeExtension(ctx, b.attachToken(ext), dir)
			return data{"tools": tools}, err
		}
		return nil, errors.New("该工具已经移除")
	}
	return nil, errors.New("不支持这项操作")
}

// Extension addresses and commands are immutable in the store. A name
// change keeps the grant. Removing the extension also drops its token.
func (b *bridge) refreshAuthorizations(before []agent.Extension) {
	after := b.store.State().Extensions
	b.auth.mu.Lock()
	defer b.auth.mu.Unlock()
	b.auth.extensions = enabledGrants(after)
	for _, previous := range before {
		index := slices.IndexFunc(after, func(ext agent.Extension) bool { return previous.ID == ext.ID })
		if index < 0 {
			delete(b.auth.tokens, previous.ID)
			b.auth.revokeLocked(previous.ID)
			continue
		}
		current := after[index]
		if previous.Enabled != current.Enabled || previous.ProjectID != current.ProjectID || previous.WorkspaceID != current.WorkspaceID {
			b.auth.revokeLocked(previous.ID)
		}
	}
}

func (b *bridge) files(method, project, workspace string, root int, path, query string, scope pictureScope) (any, error) {
	state := b.store.State()
	folder, others, err := state.ResolveWorkspace(project, workspace)
	if err != nil {
		return nil, err
	}
	if folder == "" {
		return nil, errors.New("请先为项目选择工作目录，或用附件按钮选文件")
	}
	if root == 0 {
		root = 1
	}
	if root < 1 || root > len(others)+1 {
		return nil, errInput
	}
	req := agent.Request{Folder: folder, Related: others, Permission: "readonly"}
	if path == "" {
		path = "."
	}
	ctx, cancel := context.WithTimeout(b.ctx, 10*time.Second)
	defer cancel()
	if method == "files.reference" {
		if scope == (pictureScope{}) {
			return agent.WorkspaceAttachment(ctx, req, root, path)
		}
		if root != 1 || !scope.matches(&state, project, workspace, folder) {
			return nil, errInput
		}
		pic, err := agent.WorkspaceAttachment(ctx, req, root, path)
		if err != nil {
			return nil, err
		}
		// Never issue a reusable file or directory grant from a Markdown link.
		if pic.Kind != "image" || pic.Image == "" {
			return nil, errInput
		}
		latest := b.store.State()
		current, _, err := latest.ResolveWorkspace(project, workspace)
		if err != nil || !scope.matches(&latest, project, workspace, current) {
			return nil, errInput
		}
		return pic, nil
	}
	if method == "files.read" {
		var text string
		if strings.EqualFold(filepath.Ext(path), ".pdf") {
			text, err = agent.ReadWorkspacePDF(ctx, req, root, path, extractPDF)
		} else {
			text, err = agent.ReadWorkspaceFile(ctx, req, root, path)
		}
		if err != nil {
			return nil, err
		}
		base := folder
		if root > 1 {
			base = others[root-2]
		}
		return agent.Material{Path: filepath.Join(base, path), Name: filepath.Base(path), Text: text}, nil
	}
	var entries []string
	var more bool
	if strings.TrimSpace(query) != "" {
		entries, more, err = agent.SearchWorkspace(ctx, req, root, path, query)
	} else {
		entries, more, err = agent.BrowseWorkspace(ctx, req, root, path)
	}
	if err != nil {
		return nil, err
	}
	items := []data{}
	for _, entry := range entries {
		name := strings.TrimSuffix(entry, "/")
		items = append(items, data{"name": filepath.Base(name), "path": filepath.Join(path, name), "directory": name != entry})
	}
	return data{"items": items, "more": more}, nil
}
