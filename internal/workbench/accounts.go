package workbench

import (
	"errors"
	"slices"
	"strings"
	"unicode"

	"fewpeers/internal/agent"
)

// Account never contains a token, key, or provider-supplied login string.
// Conversations keep the immutable account ID even if a profile is removed.
type Account struct {
	Target agent.Target `json:"target"`
	Name   string       `json:"name"`
}

func (st *State) accountIndex(t agent.Target) int {
	return slices.IndexFunc(st.Accounts, func(a Account) bool {
		return a.Target.AccountID == t.AccountID && a.Target.Route == t.Route
	})
}

func (st *State) HasAccount(t agent.Target) bool {
	return t.AccountID == "" || st.accountIndex(t) >= 0
}

func validName(name string) bool {
	return required(name, 32) && name == strings.TrimSpace(name) && strings.IndexFunc(name, unicode.IsControl) < 0
}

func (st *State) validAccounts() bool {
	used := map[string]bool{}
	names := map[string]bool{}
	for _, a := range st.Accounts {
		id := a.Target.AccountID
		label := a.Target.Route + "/" + a.Name
		if id == "" || checkTarget(a.Target) != nil || !validName(a.Name) || used[id] || names[label] {
			return false
		}
		used[id], names[label] = true, true
	}
	return true
}

func (s *Store) SaveAccount(t agent.Target, name string, makeDefault bool) error {
	name = strings.TrimSpace(name)
	if t.AccountID == "" || !validName(name) {
		return errors.New("请提供有效的账号和昵称")
	}
	if err := checkTarget(t); err != nil {
		return err
	}
	return s.change(func(st *State) error {
		for _, item := range st.Accounts {
			if item.Target.AccountID == t.AccountID && item.Target.Route != t.Route {
				return errors.New("账号与服务不匹配")
			}
			if item.Target.Route == t.Route && item.Name == name && item.Target.AccountID != t.AccountID {
				return errors.New("这个服务下已有同名账号，请换个昵称")
			}
		}
		a := Account{Target: t, Name: name}
		if i := st.accountIndex(t); i < 0 {
			st.Accounts = append(st.Accounts, a)
		} else {
			st.Accounts[i] = a
		}
		if makeDefault {
			st.Default = &t
		}
		return nil
	})
}

func (s *Store) RemoveAccount(t agent.Target) error {
	return s.change(func(st *State) error {
		i := st.accountIndex(t)
		if t.AccountID == "" || i < 0 {
			return errors.New("没有这个账号")
		}
		st.Accounts = slices.Delete(st.Accounts, i, i+1)
		for platform, slots := range st.AgentLinks {
			st.AgentLinks[platform] = slices.DeleteFunc(slots, func(slot string) bool { return slot == t.CredentialSlot() })
		}
		st.ModelRules = slices.DeleteFunc(st.ModelRules, func(r ModelRule) bool { return r.Target.AccountID == t.AccountID })
		if st.Default != nil && st.Default.AccountID == t.AccountID {
			st.Default = nil
		}
		return nil
	})
}
