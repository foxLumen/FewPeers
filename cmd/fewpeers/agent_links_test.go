package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"testing"

	"fewpeers/internal/agent"
	"fewpeers/internal/workbench"
)

type subscriptionProbe struct {
	simulated
	requests []agent.Request
	fail     bool
}

func (s *subscriptionProbe) Run(_ context.Context, req agent.Request, emit func(agent.Progress)) (agent.Result, error) {
	s.requests = append(s.requests, req)
	if s.fail {
		return agent.Result{}, errors.New("login expired")
	}
	emit(agent.Progress{Delta: "first reply"})
	return agent.Result{NativeID: "external", NativeVersion: "hidden"}, nil
}
func TestFewPeersSubscriptionOwnsConversation(t *testing.T) {
	for _, route := range []string{"codex", "antigravity"} {
		t.Run(route, func(t *testing.T) {
			store, err := workbench.Open(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			channel := &subscriptionProbe{}
			b := newBridge(store, channel, io.Discard)
			defer b.close()
			target := agent.Target{Route: route, Executor: "fewpeers", Model: "test"}
			id := store.State().Projects[0].ID
			listed, err := b.models(id, "", target)
			if err != nil || len(listed.Models) == 0 || listed.LoginID == "" {
				t.Fatal("no list", err)
			}
			target.LoginID = listed.LoginID
			q := workbench.Send{ProjectID: id, Targets: []agent.Target{target}, Prompt: "hello"}
			for i := range 3 {
				channel.fail = i == 2
				q.ChatID = invoke(t, b, "chat.send", q)["id"].(string)
				b.service.Wait()
				if len(channel.requests) != i+1 {
					t.Fatalf("unexpected dispatch %d", len(channel.requests))
				}
				req := channel.requests[i]
				if req.Target.Route != route || req.Target.LoginID != listed.LoginID || req.Target.Executor != "" || req.APIKey != "" || req.NativeID != "" || len(req.Messages) != 1+2*i {
					t.Fatalf("identity, continuity or isolation: %+v", req)
				}
				r := store.State().Chats[0].Turns[i].Replies[0]
				if r.Target != target || r.NativeID != "" || r.NativeVersion != "" || (r.Status == "failed") != channel.fail {
					t.Fatalf("wrong owner %+v", r)
				}
			}
		})
	}
}

func TestAgentAccountsScopeAndReopen(t *testing.T) {
	b, _, dir := newTestBridge(t)
	invoke(t, b, "agents.save", data{"platform": "fewpeers", "accounts": []string{"codex"}})
	for _, bad := range []data{{"platform": "fewpeers", "accounts": []string{"pi"}}, {"platform": "fewpeers", "accounts": []string{"codex", "codex"}}, {"platform": "codex", "accounts": []string{"codex/does-not-exist"}}, {"platform": "pi", "accounts": []string{"gemini"}}} {
		raw, _ := json.Marshal(bad)
		if _, err := b.dispatch("agents.save", raw); err == nil {
			t.Fatal("invalid link accepted")
		}
	}
	b.store.Close()
	reopened, err := workbench.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	state, _ := json.Marshal(reopened.State())
	var snap struct{ AgentLinks map[string][]string }
	if json.Unmarshal(state, &snap) != nil || len(snap.AgentLinks["fewpeers"]) != 1 || snap.AgentLinks["fewpeers"][0] != "codex" {
		t.Fatal("lost assignment")
	}
}

func TestDetachedAgentCannotBecomeDefault(t *testing.T) {
	b, _, _ := newTestBridge(t)
	if err := b.store.SaveAgentLinks("codex", []string{}, false); err != nil {
		t.Fatal(err)
	}
	target := agent.Target{Route: "codex", Model: "test"}
	if err := b.store.SaveModelRule(workbench.ModelRule{Target: target}, true); err == nil {
		t.Fatal("disabled route became default")
	}
	if err := b.store.SaveTarget(target, true); err == nil {
		t.Fatal("legacy default ignored disabled connection")
	}
	if err := b.store.SaveAgentLinks("not-real", nil, true); err == nil {
		t.Fatal("unknown agent reset")
	}
	if b.store.State().Default != nil {
		t.Fatal("default should remain empty")
	}
}

func TestDetachCancelsOnlyMatchingLink(t *testing.T) {
	b, _, _ := newTestBridge(t)
	subscription := agent.Target{Route: "codex", Executor: "fewpeers"}
	direct := agent.Target{Route: "codex"}
	ctx := b.PinAuthorization(t.Context())
	active, stop, err := b.auth.watch(ctx, "codex", nil, linkSubject(subscription))
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	separate, release, err := b.auth.watch(ctx, "codex", nil, linkSubject(direct))
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	invoke(t, b, "agents.save", data{"platform": "fewpeers", "accounts": []string{}})
	invoke(t, b, "agents.save", data{"platform": "fewpeers", "reset": true})
	if separate.Err() != nil || !errors.Is(context.Cause(active), agent.ErrAuthorizationChanged) {
		t.Fatal("wrong subject cancelled")
	}
	if err := b.AccountReady(ctx, subscription); !errors.Is(err, agent.ErrAuthorizationChanged) {
		t.Fatal("old request regained permission")
	}
	if err := b.AccountReady(b.PinAuthorization(t.Context()), subscription); err != nil {
		t.Fatal("new request should work", err)
	}
}
