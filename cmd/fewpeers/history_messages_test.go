package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"fewpeers/internal/agent"
)

type historyWithRoles struct {
	recorder
	reply string
}

func (h *historyWithRoles) Read(_ context.Context, item agent.Session, _ string) (agent.Session, error) {
	item.Version = fixtureNativeVersion(item.Target.Route, "same-step")
	item.Messages = []agent.Message{{Role: "user", Content: "标题"}, {Role: "assistant", Content: h.reply}}
	item.Preview = "我\n标题\n\nCodex\n" + h.reply
	item.Truncated = true
	return item, nil
}

func TestHistoryMessagesPreviewAndOpen(t *testing.T) {
	b, _, _ := newTestBridge(t)
	h := &historyWithRoles{reply: "历史回答"}
	b.local = h
	project := b.store.State().Projects[0].ID
	list := invoke(t, b, "history.list", data{"projectID": project, "route": "codex"})
	item := list["items"].([]any)[0].(data)
	if item["messages"] != nil {
		t.Fatal("history list should not contain messages")
	}
	pick := data{"projectID": project, "key": item["key"]}
	pre := invoke(t, b, "history.preview", pick)
	messages, _ := pre["messages"].([]any)
	if len(messages) != 2 || messages[0].(data)["role"] != "user" || messages[1].(data)["content"] != h.reply || pre["truncated"] != true {
		t.Fatalf("invalid history preview %+v", pre)
	}
	if len(b.store.State().Chats) != 0 {
		t.Fatal("preview imported the conversation")
	}
	h.reply = "已在其他地方编辑"
	raw, _ := json.Marshal(pick)
	if _, err := b.dispatch("history.open", raw); err == nil || len(b.store.State().Chats) != 0 {
		t.Fatal("changed content was accepted despite an obsolete preview")
	}
	invoke(t, b, "history.preview", pick)
	invoke(t, b, "history.open", pick)
	chat := b.store.State().Chats[0]
	if len(chat.Turns) > 0 || len(chat.Origin.Messages) != 2 || chat.Origin.Messages[1].Content != h.reply {
		t.Fatal("history was lost or counted as local interactions")
	}
	surfaced, _ := json.Marshal([]any{pre, list, invoke(t, b, "snapshot", data{})})
	if strings.Contains(string(surfaced), "native-private") || strings.Contains(string(surfaced), fixtureNativeVersion("codex", "same-step")) {
		t.Fatal("native session metadata leaked")
	}
}
