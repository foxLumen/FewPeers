package main

import (
	"context"
	"encoding/json"
	"fewpeers/internal/agent"
	"strings"
	"testing"

	"fewpeers/internal/workbench"
)

type offlineRecorder struct{ recorder }

func (offlineRecorder) Run(context.Context, agent.Request, func(agent.Progress)) (agent.Result, error) {
	return agent.Result{}, context.Canceled
}

func TestDelayedCallsStayInTheirOriginalDirectories(t *testing.T) {
	b, _, _ := newTestBridge(t)
	p, err := b.store.SaveProject(workbench.Project{Name: "计划", Folder: t.TempDir(), Related: []string{t.TempDir(), t.TempDir()}})
	if err != nil {
		t.Fatal(err)
	}
	target := data{"route": "codex", "model": "first"}
	stable := data{"projectID": p.ID, "workspaceID": "", "folder": p.Folder, "related": p.Related}
	stale := []data{
		{"projectID": p.ID, "folder": p.Folder, "related": []string{p.Related[1], p.Related[0]}},
		{"projectID": p.ID, "folder": p.Folder, "related": []string{}},
		{"projectID": p.ID, "folder": "", "related": p.Related},
		{"projectID": p.ID, "workspaceID": "moved", "folder": p.Folder, "related": p.Related},
		{"projectID": "different", "folder": p.Folder, "related": p.Related},
	}
	rejected := func(action string, payload data) {
		t.Helper()
		old := b.store.State().Revision
		raw, _ := json.Marshal(payload)
		_, err := b.dispatch(action, raw)
		b.service.Wait()
		if err == nil || !strings.Contains(err.Error(), "工作目录") || b.store.State().Revision != old {
			t.Fatalf("stale %s allowed or persisted: %v", action, err)
		}
	}
	for _, s := range stale {
		rejected("chat.send", data{"projectID": p.ID, "targets": []data{target}, "permission": "smart", "prompt": "不要换目录", "expectedLocation": s})
	}
	opened := invoke(t, b, "chat.send", data{"projectID": p.ID, "targets": []data{target}, "permission": "readonly", "prompt": "位置已核对", "expectedLocation": stable})
	b.service.Wait()
	chat := b.store.State().Chats[0]
	review := data{"target": data{"route": "codex", "model": "second", "loginID": workID},
		"chatID": opened["id"], "turnID": chat.Turns[0].ID, "expectedReplies": []string{chat.Turns[0].Replies[0].ID}}
	for _, s := range stale {
		review["expectedLocation"] = s
		rejected("chat.review", review)
	}
	review["expectedLocation"] = stable
	invoke(t, b, "chat.review", review)
	b.service.Wait()
	if b.store.State().Chats[0].Turns[0].Judge.Status != "done" {
		t.Fatal("same location review failed")
	}
	b.local = &offlineRecorder{}
	attempt := invoke(t, b, "chat.send", data{"projectID": p.ID, "targets": []data{target}, "permission": "readonly", "prompt": "重试也要核对", "expectedLocation": stable})
	b.service.Wait()
	b.local = &recorder{}
	for _, c := range b.store.State().Chats {
		if c.ID != attempt["id"] {
			continue
		}
		retry := data{"chatID": c.ID, "replyID": c.Turns[0].Replies[0].ID}
		for _, s := range stale {
			retry["expectedLocation"] = s
			rejected("chat.retry", retry)
		}
		retry["expectedLocation"] = stable
		invoke(t, b, "chat.retry", retry)
		b.service.Wait()
		return
	}
	t.Fatal("missing interrupted chat")
}
