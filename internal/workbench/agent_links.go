package workbench

import (
	"errors"
	"slices"
	"strings"

	"fewpeers/internal/agent"
)

func validPlatform(name string) bool {
	return slices.Contains([]string{"fewpeers", "codex", "antigravity", "grok", "cursor", "pi"}, name)
}

// A missing entry follows compatible connections. An explicit list is
// ordered, can be empty, and never grants access to an unbound credential.
func (st *State) validLinks() bool {
	for platform, slots := range st.AgentLinks {
		if !validPlatform(platform) || slots == nil {
			return false
		}
		seen := map[string]bool{}
		for _, slot := range slots {
			route, id, _ := strings.Cut(slot, "/")
			t := agent.Target{Route: route, AccountID: id}
			if t.Platform() != platform {
				t.Executor = platform
			}
			if agent.IsAPI(route) {
				t.Model = "binding"
			}
			if seen[slot] || slot != t.CredentialSlot() || !st.HasAccount(t) || checkTarget(t) != nil || t.Platform() != platform {
				return false
			}
			seen[slot] = true
		}
	}
	return true
}

func (st *State) Linked(t agent.Target) bool {
	slots, configured := st.AgentLinks[t.Platform()]
	return !configured || slices.Contains(slots, t.CredentialSlot())
}

func (s *Store) SaveAgentLinks(platform string, accounts []string, reset bool) error {
	return s.change(func(st *State) error {
		if !validPlatform(platform) || (reset && len(accounts) > 0) {
			return errors.New("请选择有效的 Agent")
		}
		if reset {
			delete(st.AgentLinks, platform)
			return nil
		}
		if st.AgentLinks == nil {
			st.AgentLinks = map[string][]string{}
		}
		st.AgentLinks[platform] = slices.Clone(accounts)
		if !st.validLinks() {
			return errors.New("请为这个 Agent 选择可用的账号或 API")
		}
		if st.Default != nil && !st.Linked(*st.Default) {
			st.Default = nil
		}
		return nil
	})
}
