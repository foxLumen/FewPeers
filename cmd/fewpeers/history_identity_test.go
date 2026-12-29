package main

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"fewpeers/internal/agent"
	"fewpeers/internal/workbench"
)

func TestHistoryPreviewUsesTheResolvedAccountThroughOpen(t *testing.T) {
	b, _, _ := newTestBridge(t)
	fixture := &localHistory{version: "latest"}
	b.local = fixture
	project := b.store.State().Projects[0].ID
	anonymous := agent.Target{Route: "codex", LoginID: workID}
	named := agent.Target{Route: "codex", AccountID: workID}
	if err := b.store.SaveAccount(named, "账号甲", false); err != nil {
		t.Fatal(err)
	}
	if err := b.saveAgentLinks("codex", []string{anonymous.CredentialSlot(), named.CredentialSlot()}, false); err != nil {
		t.Fatal(err)
	}
	list := invoke(t, b, "history.list", data{"projectID": project, "route": "codex"})
	key := list["items"].([]any)[0].(data)["key"]
	pick := data{"projectID": project, "key": key}
	preview := invoke(t, b, "history.preview", pick)
	if target := preview["target"].(data); preview["resumeIssue"] != nil || target["loginID"] != workID || target["accountID"] != nil {
		t.Fatal("preview did not keep the enabled current-login slot", preview)
	}
	if err := b.saveAgentLinks("codex", []string{named.CredentialSlot()}, false); err != nil {
		t.Fatal(err)
	}
	before := b.store.State()
	raw, _ := json.Marshal(pick)
	if _, err := b.dispatch("history.open", raw); err == nil || !strings.Contains(err.Error(), "刷新预览") || !reflect.DeepEqual(before, b.store.State()) {
		t.Fatal("stale preview could silently open a different slot", err)
	}

	preview = invoke(t, b, "history.preview", pick)
	if target := preview["target"].(data); preview["resumeIssue"] != nil || target["accountID"] != workID || target["loginID"] != nil {
		t.Fatal("fresh preview did not name the enabled account", preview)
	}
	id := invoke(t, b, "history.open", pick)["id"].(string)
	send := workbench.Send{ProjectID: project, ChatID: id, Prompt: "请继续", Targets: []agent.Target{named}}
	invoke(t, b, "chat.send", send)
	b.service.Wait()
	opened := b.store.State().Chats[0]
	if opened.ID != id || opened.Origin == nil || opened.Origin.Target != named || len(opened.Turns) != 1 ||
		len(opened.Turns[0].Replies) != 1 || opened.Turns[0].Replies[0].Target != named ||
		opened.Turns[0].Replies[0].Status != "done" {
		t.Fatal("history did not continue once with the previewed account", opened)
	}

	if err := b.saveAgentLinks("codex", []string{anonymous.CredentialSlot(), named.CredentialSlot()}, false); err != nil {
		t.Fatal(err)
	}
	if err := b.removeAccount(named); err != nil {
		t.Fatal(err)
	}
	fixture.version = "version"
	preview = invoke(t, b, "history.preview", pick)
	if issue, _ := preview["resumeIssue"].(string); !strings.Contains(issue, "原会话的账号") || preview["preview"] != "用户可见内容" {
		t.Fatal("revoked account lost its readable preview or appeared resumable", preview)
	}
	unchanged := b.store.State()
	if _, err := b.dispatch("history.open", raw); err == nil || !reflect.DeepEqual(unchanged, b.store.State()) {
		t.Fatal("reading history revived a removed connection", err)
	}
}

type pendingLoginProbe struct {
	recorder
	entered chan struct{}
	runs    atomic.Int32
}

func (f *pendingLoginProbe) ProbeIdentity(ctx context.Context, _, _ string) (string, string, error) {
	close(f.entered)
	<-ctx.Done()
	return workID, "", nil
}

func (f *pendingLoginProbe) Run(context.Context, agent.Request, func(agent.Progress)) (agent.Result, error) {
	f.runs.Add(1)
	return agent.Result{}, errors.New("unexpected send")
}

func TestFreshNativeDispatchStopsIfTheLinkIsRevokedDuringVerification(t *testing.T) {
	b, _, _ := newTestBridge(t)
	probe := &pendingLoginProbe{entered: make(chan struct{})}
	b.local = probe
	project := b.store.State().Projects[0].ID
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	if err := b.saveAgentLinks("codex", []string{"codex"}, false); err != nil {
		t.Fatal(err)
	}
	result := make(chan error, 1)
	go func() {
		_, err := b.service.Start(ctx, workbench.Send{ProjectID: project, Prompt: "本次问题", Targets: []agent.Target{{Route: "codex"}}})
		result <- err
	}()
	select {
	case <-probe.entered:
	case <-ctx.Done():
		t.Fatal("fresh request did not verify the selected login")
	}
	if err := b.saveAgentLinks("codex", []string{}, false); err != nil {
		t.Fatal(err)
	}
	if err := b.saveAgentLinks("codex", []string{"codex"}, false); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-result:
		if !errors.Is(err, agent.ErrAuthorizationChanged) {
			t.Fatalf("revocation did not cancel the outstanding proof: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("revocation did not release the probe")
	}
	b.service.Wait()
	if probe.runs.Load() != 0 || len(b.store.State().Chats) != 0 {
		t.Fatal("re-enabling the slot revived a revoked send")
	}
}
