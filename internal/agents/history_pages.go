package agents

import "fewpeers/internal/agent"

func (p *peerProcess) historyPages(method, field string, params object, decode func(object) agent.Session) ([]agent.Session, bool, error) {
	var sessions []agent.Session
	// Pages can overlap when a conversation is updated during discovery.
	seen := make(map[string]bool)
	limited, err := p.visitHistoryPages(method, field, params, func(entries []any, hasMore bool) bool {
		for _, raw := range entries {
			item := decode(obj(raw))
			if item.NativeID == "" || seen[item.NativeID] {
				continue
			}
			if len(sessions) >= agent.MaxHistoryTitles {
				return false
			}
			seen[item.NativeID] = true
			sessions = append(sessions, item)
		}
		return !hasMore || len(sessions) < agent.MaxHistoryTitles
	})
	if err != nil {
		return nil, false, err
	}
	return sessions, limited, nil
}

// Keep opaque cursors inside the authenticated process. The boolean result
// reports an early stop, whether requested by the visitor or a page limit.
func (p *peerProcess) visitHistoryPages(method, field string, params object, visit func(entries []any, hasMore bool) bool) (bool, error) {
	cursors := make(map[string]bool)
	for range 10 {
		response, err := p.call(method, params, nil)
		if err != nil {
			return false, err
		}
		entries, ok := response[field].([]any)
		if !ok {
			return false, errProtocol
		}
		next := response["nextCursor"]
		cursor, valid := next.(string)
		hasMore := next != nil && (!valid || cursor != "")
		if !visit(entries, hasMore) {
			return true, nil
		}
		if !hasMore {
			return false, nil
		}
		if !valid || cursors[cursor] || len(cursor) > 4096 {
			return true, nil
		}
		cursors[cursor] = true
		params["cursor"] = cursor
	}
	return true, nil
}
