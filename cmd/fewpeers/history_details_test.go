package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"fewpeers/internal/agent"
)

type historyWithDetails struct {
	recorder
	step     string
	pictures []agent.Material
}

func (h *historyWithDetails) Read(_ context.Context, item agent.Session, _ string) (agent.Session, error) {
	item.Version = fixtureNativeVersion(item.Target.Route, "unchanged")
	item.Messages = []agent.Message{{Role: "assistant", Content: "结果"}}
	item.Preview = "结果"
	item.Details = []agent.HistoryDetail{{Index: 0, Steps: []string{h.step}, Pictures: h.pictures}}
	return item, nil
}

func TestPreviewRechecksHistoryDetails(t *testing.T) {
	b, _, _ := newTestBridge(t)
	h := &historyWithDetails{step: "读取文件"}
	b.local = h
	project := b.store.State().Projects[0].ID
	item := invoke(t, b, "history.list", data{"projectID": project, "route": "codex"})["items"].([]any)[0].(data)
	if item["details"] != nil {
		t.Fatal("listing leaked details")
	}
	pick := data{"projectID": project, "key": item["key"]}
	preview := invoke(t, b, "history.preview", pick)
	if preview["details"] == nil || preview["preview"] != "结果" {
		t.Fatal("details not separated from quoted text")
	}
	cached, err := b.catalog.get(project, "", item["key"].(string), true)
	if err != nil || len(cached.session.Details) != 0 {
		t.Fatal("cached full history details", err)
	}
	h.step = "已改动"
	raw, _ := json.Marshal(pick)
	if _, err := b.dispatch("history.open", raw); err == nil || len(b.store.State().Chats) > 0 {
		t.Fatal("detail changed after preview")
	}
	invoke(t, b, "history.preview", pick)
	invoke(t, b, "history.open", pick)
	if b.store.State().Chats[0].Origin.Details[0].Steps[0] != "已改动" {
		t.Fatal("detail lost after open")
	}
}

func TestPreviewRejectsBorrowedImageHandles(t *testing.T) {
	b, _, _ := newTestBridge(t)
	h := &historyWithDetails{step: "读取文件", pictures: []agent.Material{{Kind: "image", Name: "外部", ImageID: strings.Repeat("a", 64)}}}
	b.local = h
	project := b.store.State().Projects[0].ID
	item := invoke(t, b, "history.list", data{"projectID": project, "route": "codex"})["items"].([]any)[0].(data)
	raw, _ := json.Marshal(data{"projectID": project, "key": item["key"]})
	if _, err := b.dispatch("history.preview", raw); err == nil {
		t.Fatal("an external preview can invoke pictures.read on a local handle")
	}
	if _, err := b.dispatch("history.open", raw); err == nil || len(b.store.State().Chats) > 0 {
		t.Fatal("invalid preview led to persisted content")
	}
}
