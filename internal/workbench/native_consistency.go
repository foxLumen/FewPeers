package workbench

import (
	"errors"

	"fewpeers/internal/agent"
)

var errNativeBinding = errors.New("原会话归属不一致，已保留原文件。")

// A session has one owner in the entire workspace. Within a conversation,
// each responder follows its own chain. Reviews always start independently.
func (s *State) validateNativeBindings() error {
	type nativeKey struct{ route, id string }
	type owner struct {
		chat   string
		target agent.Target
		review string
	}
	owners := make(map[nativeKey]owner)
	for _, c := range s.Chats {
		bound := make(map[agent.Target]string)
		claim := func(target agent.Target, id, review string) bool {
			if review == "" {
				if prior, ok := bound[target]; ok && prior != id {
					return false
				}
				if id != "" {
					bound[target] = id
				}
			}
			if id == "" {
				return true
			}
			key := nativeKey{target.Route, id}
			next := owner{c.ID, target, review}
			if prev, ok := owners[key]; ok && prev != next {
				return false
			}
			owners[key] = next
			return true
		}
		if c.Origin != nil && !claim(c.Origin.Target, c.Origin.NativeID, "") {
			return errNativeBinding
		}
		for i := range c.Turns {
			t := &c.Turns[i]
			for _, r := range t.replies() {
				if r.Status != "done" {
					if r.NativeID != "" {
						return errNativeBinding
					}
					continue
				}
				review := ""
				if t.isJudge(r) {
					review = r.ID
				}
				if !claim(r.Target, r.NativeID, review) {
					return errNativeBinding
				}
			}
		}
	}
	return nil
}
