package workbench

import (
	"errors"
	"slices"
)

// A failed terminal write must not turn a successful remote reply into a new
// network request. Hold the final result in memory until the user saves again.
type pendingReply struct {
	chatID   string
	terminal Reply
}

func cloneMetric[T int | float64](value *T) *T {
	if value == nil {
		return nil
	}
	cloned := *value
	return &cloned
}

// Notifications and pending snapshots cannot mutate a later manual save.
func visibleReply(reply Reply) Reply {
	reply.Backup = nil
	reply.Actions = slices.Clone(reply.Actions)
	reply.Documents = slices.Clone(reply.Documents)
	reply.Metrics.CacheRead = cloneMetric(reply.Metrics.CacheRead)
	reply.Metrics.CacheWrite = cloneMetric(reply.Metrics.CacheWrite)
	reply.Metrics.Uncached = cloneMetric(reply.Metrics.Uncached)
	reply.Metrics.CostUSD = cloneMetric(reply.Metrics.CostUSD)
	return reply
}

func notSaved(reply Reply) Reply {
	reply.Status = "unsaved"
	reply.Error = "回复还未保存。请先复制内容，检查磁盘后重新保存。退出应用可能丢失这部分内容。"
	return visibleReply(reply)
}

func (s *Service) State() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	current := s.store.State()
	if len(s.pending) == 0 {
		return current
	}
	for i := range current.Chats {
		c := &current.Chats[i]
		for j := range c.Turns {
			for _, r := range c.Turns[j].replies() {
				if saved, ok := s.pending[r.ID]; ok && saved.chatID == c.ID {
					*r = notSaved(saved.terminal)
				}
			}
		}
	}
	return current
}

func (s *Service) SavePending(id, replyID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	item, ok := s.pending[replyID]
	if !ok || item.chatID != id {
		return errors.New("找不到待保存的回答")
	}
	if !s.persist(id, &item.terminal) {
		return errors.New("仍然无法保存，请检查可用空间和访问权限")
	}
	delete(s.pending, replyID)
	return nil
}
