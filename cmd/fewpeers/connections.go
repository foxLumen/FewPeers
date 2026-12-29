package main

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"sync"
	"unicode"

	"fewpeers/internal/agent"
	"fewpeers/internal/workbench"
)

type credential struct {
	key        string
	remembered bool
}
type keyStore struct {
	mu       sync.RWMutex
	entries  map[string]credential
	onChange func(slot string, replacing bool)
}

func (s *keyStore) set(route, id, key string, remembered bool) error {
	if !agent.IsAPI(route) || (id != "" && !agent.ValidAccountID(id)) {
		return errors.New("该连接不能使用 API 密钥")
	}
	slot := agent.Target{Route: route, AccountID: id}.CredentialSlot()
	if key != "" && strings.TrimSpace(key) == "" {
		return errInput
	}
	key = strings.TrimSpace(key)
	if len(key) > 4096 || strings.IndexFunc(key, func(r rune) bool { return r < 33 || r > 126 || unicode.IsSpace(r) }) >= 0 {
		return errors.New("请检查密钥内容")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.entries == nil {
		s.entries = map[string]credential{}
	}
	if s.onChange != nil && s.entries[slot].key != key {
		// Invalidate readers of the old grant before publishing a new value.
		s.onChange(slot, s.entries[slot].key != "")
	}
	if key == "" {
		delete(s.entries, slot)
	} else {
		s.entries[slot] = credential{key, remembered}
	}
	return nil
}
func (s *keyStore) get(route string) string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.entries[route].key
}

func (b *bridge) EffectiveTarget(t agent.Target) (agent.Target, error) {
	return b.core.EffectiveTarget(t)
}

// Called while preparing a transaction. Only check local availability here,
// never start processes or touch the workspace lock.
func (b *bridge) AccountReady(ctx context.Context, t agent.Target) error {
	if err := t.ValidateOptions(); err != nil {
		return err
	}
	if t.Executor != "" && t.Executor != "fewpeers" && !b.local.Available(t.Executor) {
		return errors.New("这台电脑没有安装所选助手")
	}
	if agent.IsAPI(t.Route) {
		if b.keys.get(t.CredentialSlot()) == "" {
			return errors.New("这个账号缺少密钥，请在连接与设置中补充后重试")
		}
	} else if !b.local.Available(t.Route) {
		return errors.New("未找到这个账号对应的本机助手")
	}
	if err := b.auth.check(ctx, t.CredentialSlot()); err != nil {
		return err
	}
	return b.auth.check(ctx, linkSubject(t))
}

// CurrentLogin verifies a new unnamed selection without passing it the question
// or any attachments. The request is pinned to this result before dispatch.
func (b *bridge) CurrentLogin(ctx context.Context, t agent.Target, projectID, root string) (string, error) {
	ctx, release, err := b.auth.watch(ctx, t.CredentialSlot(), nil, linkSubject(t))
	if err != nil {
		return "", err
	}
	defer release()
	folder, err := b.local.Folder(projectID, root)
	if err != nil {
		return "", err
	}
	id, _, err := b.local.ProbeIdentity(ctx, t.Route, folder)
	if ctx.Err() != nil {
		return "", context.Cause(ctx)
	}
	return id, err
}

func scrub(reply *workbench.Reply) {
	reply.NativeID, reply.NativeVersion, reply.NativeModel = "", "", ""
	reply.Backup = nil
}

func (b *bridge) snapshot() data {
	state := b.service.State()
	for i := range state.Chats {
		chat := &state.Chats[i]
		if chat.Origin != nil {
			chat.Origin.NativeID = ""
			chat.Origin.Version = ""
		}
		for j := range chat.Turns {
			turn := &chat.Turns[j]
			for k := range turn.Replies {
				scrub(&turn.Replies[k])
			}
			for k := range turn.ExtraJudges {
				scrub(&turn.ExtraJudges[k])
			}
			if turn.Judge != nil {
				scrub(turn.Judge)
			}
		}
	}
	b.keys.mu.RLock()
	defer b.keys.mu.RUnlock()
	routes := data{}
	for _, route := range []string{"codex", "antigravity", "grok", "cursor", "pi", "deepseek", "glm", "gemini"} {
		c, hasKey := b.keys.entries[route]
		routes[route] = data{"available": hasKey || b.local.Available(route), "remembered": c.remembered}
	}
	accounts := data{}
	for _, account := range state.Accounts {
		t := account.Target
		c, available := b.keys.entries[t.CredentialSlot()]
		if !agent.IsAPI(t.Route) {
			available = b.local.Available(t.Route)
		}
		accounts[t.AccountID] = data{"available": available, "remembered": c.remembered}
	}
	extensionKeys := map[string]bool{}
	for _, ext := range state.Extensions {
		extensionKeys[ext.ID] = b.attachToken(ext).Token != ""
	}
	return data{"workspace": state, "connections": routes, "accountStatus": accounts, "extensionKeys": extensionKeys}
}

func (b *bridge) setKey(raw json.RawMessage) error {
	var p struct {
		Route      string
		AccountID  json.RawMessage
		Key        *string
		Remembered bool
	}
	if decode(raw, &p) != nil || p.Key == nil {
		return errInput
	}
	id := ""
	if p.AccountID != nil && (string(p.AccountID) == "null" || json.Unmarshal(p.AccountID, &id) != nil) {
		return errInput
	}
	return b.keys.set(p.Route, id, *p.Key, p.Remembered)
}

type bindingScope struct {
	project, workspace, route string
}

type bindingProbe struct {
	probeID, folder, accountID string
}

type bindingProbes struct {
	mu     sync.Mutex
	nextID uint64
	scopes map[bindingScope]bindingProbe
}

func (b *bridge) probe(project, workspace, route string) (data, error) {
	if agent.IsAPI(route) {
		return nil, errInput
	}
	scope := bindingScope{project, workspace, route}
	var proof bindingProbe
	var identity string
	err := b.withWorkspace(project, workspace, func(ctx context.Context, folder string) error {
		b.verified.mu.Lock()
		if b.verified.scopes == nil {
			b.verified.scopes = make(map[bindingScope]bindingProbe)
		}
		b.verified.nextID++
		proof = bindingProbe{probeID: strconv.FormatUint(b.verified.nextID, 10), folder: folder}
		b.verified.scopes[scope] = proof
		b.verified.mu.Unlock()

		var err error
		proof.accountID, identity, err = b.local.ProbeIdentity(ctx, route, folder)
		return err
	})
	if proof.probeID == "" {
		return nil, err
	}
	b.verified.mu.Lock()
	defer b.verified.mu.Unlock()
	if b.verified.scopes[scope].probeID != proof.probeID {
		return nil, errors.New("账号检查已被更新，请重新确认当前登录")
	}
	if err != nil || !agent.ValidAccountID(proof.accountID) {
		delete(b.verified.scopes, scope)
		if err != nil {
			return nil, err
		}
		return data{"ok": true}, nil
	}
	b.verified.scopes[scope] = proof
	out := data{"ok": true}
	out["accountID"], out["identity"], out["probeID"] = proof.accountID, identity, proof.probeID
	return out, nil
}

func (b *bridge) saveTarget(t agent.Target, name string, makeDefault bool, project, workspace, probeID string) error {
	if t.AccountID == "" {
		if name != "" {
			return errInput
		}
		return b.store.SaveTarget(t, makeDefault)
	}
	if agent.IsAPI(t.Route) {
		if b.keys.get(t.CredentialSlot()) == "" {
			if !makeDefault {
				for _, item := range b.store.State().Accounts {
					if item.Target == t {
						return b.store.SaveAccount(t, name, false)
					}
				}
			}
			return errors.New("请先添加这个账号的 API 密钥")
		}
		return b.store.SaveAccount(t, name, makeDefault)
	}
	// Check and consume the proof under the same lock as removal and a new
	// probe. A pending result has no account ID and cannot authorize a save.
	b.verified.mu.Lock()
	defer b.verified.mu.Unlock()
	st := b.store.State()
	if st.HasAccount(t) {
		return b.store.SaveAccount(t, name, makeDefault)
	}
	scope := bindingScope{project, workspace, t.Route}
	proof := b.verified.scopes[scope]
	if probeID == "" || proof.probeID != probeID || proof.accountID != t.AccountID {
		return errors.New("请先检查并确认当前登录的账号")
	}
	err := b.withWorkspace(project, workspace, func(_ context.Context, folder string) error {
		if proof.folder != folder {
			return errors.New("工作目录已变化，请重新检查当前登录")
		}
		return b.store.SaveAccount(t, name, makeDefault)
	})
	if err == nil {
		delete(b.verified.scopes, scope)
	}
	return err
}

func (b *bridge) removeAccount(t agent.Target) error {
	if t.AccountID == "" {
		return errInput
	}
	if agent.IsAPI(t.Route) && b.keys.get(t.CredentialSlot()) != "" {
		return errors.New("请先移除此账号的密钥")
	}
	b.verified.mu.Lock()
	defer b.verified.mu.Unlock()
	if err := b.store.RemoveAccount(t); err != nil {
		return err
	}
	for scope := range b.verified.scopes {
		if scope.route == t.Route {
			delete(b.verified.scopes, scope)
		}
	}
	b.auth.revoke(t.CredentialSlot())
	return nil
}

func linkSubject(target agent.Target) string {
	return "agent/" + target.Platform() + "/" + target.CredentialSlot()
}

// Revoking a binding invalidates its queued and running requests even if the
// same connection is immediately enabled again. Other agents keep their grant.
func (b *bridge) saveAgentLinks(platform string, accounts []string, reset bool) error {
	before := b.store.State()
	if err := b.store.SaveAgentLinks(platform, accounts, reset); err != nil {
		return err
	}
	if reset {
		return nil
	}
	after := b.store.State()
	revoke := func(t agent.Target) {
		t.Executor = platform
		if before.Linked(t) && !after.Linked(t) {
			b.auth.revoke(linkSubject(t))
		}
	}
	for _, route := range []string{"codex", "antigravity", "cursor", "grok", "pi", "glm", "deepseek", "gemini"} {
		revoke(agent.Target{Route: route})
	}
	for _, a := range before.Accounts {
		revoke(a.Target)
	}
	return nil
}
