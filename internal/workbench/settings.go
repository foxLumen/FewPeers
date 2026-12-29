package workbench

import (
	"errors"
	"slices"
	"strings"

	"fewpeers/internal/agent"
)

type ModelRule struct {
	Target      agent.Target `json:"target"`
	ProjectID   string       `json:"projectID,omitempty"`
	WorkspaceID string       `json:"workspaceID,omitempty"`
	Visible     []string     `json:"visible,omitempty"`
}

type ruleOwner struct{ platform, slot, project, workspace string }

func (r ModelRule) owner() ruleOwner {
	return ruleOwner{r.Target.Platform(), r.Target.CredentialSlot(), r.ProjectID, r.WorkspaceID}
}
func (st *State) scopeExists(p, w string) bool {
	if p == "" {
		return w == ""
	}
	project := st.project(p)
	return project != nil && (w == "" || project.workspace(w) != nil)
}

func (st *State) validSettings() bool {
	seen := map[ruleOwner]bool{}
	for _, rule := range st.ModelRules {
		if !st.scopeExists(rule.ProjectID, rule.WorkspaceID) || !st.HasAccount(rule.Target) || checkTarget(rule.Target) != nil || rule.Target.Model == "" || seen[rule.owner()] || len(rule.Visible) > 2000 {
			return false
		}
		seen[rule.owner()] = true
		unique := map[string]bool{}
		for _, id := range rule.Visible {
			if !modelID.MatchString(id) || unique[id] {
				return false
			}
			unique[id] = true
		}
		if len(unique) > 0 && !unique[rule.Target.Model] {
			return false
		}
	}
	ids := map[string]bool{}
	for _, ext := range st.Extensions {
		if !agent.ValidAccountID(ext.ID) || ids[ext.ID] || ext.Token != "" || !st.scopeExists(ext.ProjectID, ext.WorkspaceID) || agent.CheckExtension(ext) != nil {
			return false
		}
		ids[ext.ID] = true
	}
	return true
}

func (s *Store) SavePreferences(p Preferences) error {
	return s.UpdatePreferences(func(current *Preferences) error { *current = p; return nil })
}

// Apply the caller's changed fields to the current record in one transaction.
// A settings page can be reopened while an earlier receipt is still in flight.
func (s *Store) UpdatePreferences(apply func(*Preferences) error) error {
	return s.change(func(st *State) error {
		if err := apply(&st.Preferences); err != nil {
			return err
		}
		if !st.Preferences.valid() {
			return errors.New("请检查人数、历史范围和默认权限")
		}
		return nil
	})
}

func (s *Store) SaveModelRule(r ModelRule, makeDefault bool) error {
	return s.change(func(st *State) error {
		if !st.Linked(r.Target) {
			return errors.New("请先在 Agent 中启用这个账号")
		}
		if r.ProjectID != "" && !st.liveScope(r.ProjectID, r.WorkspaceID) {
			return errors.New("该工作区不可用")
		}
		if makeDefault && r.ProjectID != "" {
			return errors.New("请在所有项目的模型设置中选择全局默认")
		}
		i := slices.IndexFunc(st.ModelRules, func(v ModelRule) bool { return v.owner() == r.owner() })
		if i < 0 {
			st.ModelRules = append(st.ModelRules, r)
		} else {
			st.ModelRules[i] = r
		}
		if !st.validSettings() {
			return errors.New("请检查账号和型号，并把默认模型加入可见列表")
		}
		if makeDefault || (r.ProjectID == "" && st.Default != nil && st.Default.Platform() == r.Target.Platform() && st.Default.CredentialSlot() == r.Target.CredentialSlot()) {
			st.Default = &r.Target
		}
		return nil
	})
}
func (s *Store) DeleteModelRule(r ModelRule) error {
	return s.change(func(st *State) error {
		st.ModelRules = slices.DeleteFunc(st.ModelRules, func(v ModelRule) bool { return r.owner() == v.owner() })
		return nil
	})
}

func (s *Store) SaveExtension(ext agent.Extension) (agent.Extension, error) {
	if ext.Token != "" {
		return agent.Extension{}, errors.New("请单独设置访问令牌")
	}
	ext.Name = strings.TrimSpace(ext.Name)
	if err := agent.CheckExtension(ext); err != nil {
		return agent.Extension{}, err
	}
	err := s.change(func(st *State) error {
		if ext.ProjectID != "" && !st.liveScope(ext.ProjectID, ext.WorkspaceID) {
			return errors.New("请选择可用的工作区")
		}
		if ext.ID == "" {
			if len(st.Extensions) >= 100 {
				return errors.New("请先移除不用的技能或工具")
			}
			ext.ID = newID()
			st.Extensions = append(st.Extensions, ext)
			return nil
		}
		for i, entry := range st.Extensions {
			if entry.ID != ext.ID {
				continue
			}
			if ext.Kind != entry.Kind || ext.URL != entry.URL || ext.Path != entry.Path || !slices.Equal(entry.Args, ext.Args) {
				return errors.New("更换工具地址或命令请重新添加，避免沿用旧授权")
			}
			st.Extensions[i] = ext
			return nil
		}
		return errors.New("找不到这项技能或工具")
	})
	return ext, err
}
func (s *Store) RemoveExtension(id string) error {
	return s.change(func(st *State) error {
		count := len(st.Extensions)
		st.Extensions = slices.DeleteFunc(st.Extensions, func(e agent.Extension) bool { return e.ID == id })
		if count == len(st.Extensions) {
			return errors.New("该技能或工具已被移除")
		}
		return nil
	})
}
