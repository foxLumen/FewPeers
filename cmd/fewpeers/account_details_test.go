package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fewpeers/internal/agent"
)

func TestAccountDetailsAreCredentialScoped(t *testing.T) {
	b, _, _ := newTestBridge(t)
	project := b.store.State().Projects[0].ID
	wire := new(accountWire)
	previous := http.DefaultTransport
	http.DefaultTransport = wire
	defer func() { http.DefaultTransport = previous }()
	target := agent.Target{Route: "deepseek", AccountID: workID}
	args := data{"projectID": project, "target": target}
	invoke(t, b, "key.set", data{"route": "deepseek", "key": "default-secret"})
	rejectAccount(t, b, "account.details", args)
	invoke(t, b, "key.set", data{"route": "deepseek", "accountID": workID, "key": "named-secret"})
	rejectAccount(t, b, "account.details", args)
	invoke(t, b, "target.save", data{"target": agent.Target{Route: "deepseek", AccountID: workID, Model: "test"}, "name": "示例"})
	info := invoke(t, b, "account.details", args)
	if len(wire.seen) != 1 || wire.seen[0] != "api.deepseek.com Bearer named-secret" || info["balances"] == nil {
		t.Fatal("wrong account balance or extra call")
	}
	invoke(t, b, "key.set", data{"route": "deepseek", "accountID": workID, "key": ""})
	rejectAccount(t, b, "account.details", args)
	if len(wire.seen) != 1 {
		t.Fatal("fallback to default credential")
	}
}

type delayedAccount struct {
	recorder
	pending chan struct{}
	resume  chan struct{}
}

func (d *delayedAccount) AccountDetails(context.Context, agent.Target, string) (agent.AccountDetails, error) {
	close(d.pending)
	<-d.resume
	return agent.AccountDetails{Email: "late@example.invalid"}, nil
}

func TestAccountDetailsDoNotResurrectRevokedLogin(t *testing.T) {
	b, out, _ := newTestBridge(t)
	local := &delayedAccount{pending: make(chan struct{}), resume: make(chan struct{})}
	b.local = local
	target := agent.Target{Route: "codex", AccountID: workID, Model: "test"}
	save := func() {
		if err := b.store.SaveAccount(target, "个人", false); err != nil {
			t.Fatal(err)
		}
	}
	save()
	project := b.store.State().Projects[0].ID
	done := make(chan error, 1)
	go func() {
		m, err := b.accountDetails(project, "", agent.Target{Route: "codex", AccountID: workID})
		if m != nil {
			err = errors.New("late account details")
		}
		done <- err
	}()
	select {
	case <-local.pending:
	case err := <-done:
		t.Fatalf("did not request allowance: %v", err)
	case <-time.After(3 * time.Second):
		t.Fatal("account details blocked")
	}
	invoke(t, b, "account.remove", data{"target": target})
	save()
	close(local.resume)
	if err := <-done; !errors.Is(err, agent.ErrAuthorizationChanged) {
		t.Fatalf("expected authorization change, got %v", err)
	}
	if strings.Contains(out.String(), "late@example.invalid") {
		t.Fatal("leaked stale identity")
	}
}

func TestAccountDetailsReadOnlyInDesktop(t *testing.T) {
	b, out, dir := newTestBridge(t)
	b.local = &simulated{}
	project := b.store.State().Projects[0].ID
	target := agent.Target{Route: "codex", AccountID: workID}
	if err := b.store.SaveAccount(target, "个人", false); err != nil {
		t.Fatal(err)
	}
	info := invoke(t, b, "account.details", data{"projectID": project, "target": target})
	if info["email"] != "codex@example.invalid" || info["limits"] == nil || info["models"] != nil {
		t.Fatal("missing or mixed desktop identity")
	}
	workspace, err := os.ReadFile(filepath.Join(dir, "workspace.json"))
	if err != nil {
		t.Fatal(err)
	}
	snap, _ := json.Marshal(invoke(t, b, "snapshot", data{}))
	if strings.Contains(string(workspace)+string(snap)+out.String(), "codex@example.invalid") {
		t.Fatal("email in persisted data or global event")
	}
	rejectAccount(t, b, "account.details", data{"projectID": project, "workspaceID": "wrong", "target": target})
	target.AccountID = homeID
	rejectAccount(t, b, "account.details", data{"projectID": project, "target": target})
	target.AccountID = workID
	target.Executor = "fewpeers"
	rejectAccount(t, b, "account.details", data{"projectID": project, "target": target})
}

// Used only by the desktop test harness. Never call an installed client.
func (s *simulated) AccountDetails(ctx context.Context, target agent.Target, folder string) (agent.AccountDetails, error) {
	if target.Route == "pi" {
		return agent.AccountDetails{Notice: "账号和余额由 Pi 的模型提供商管理。"}, nil
	}
	id, _, err := s.ProbeIdentity(ctx, target.Route, folder)
	if err != nil || target.AccountID != "" && id != target.AccountID {
		return agent.AccountDetails{}, agent.ErrAuthorizationChanged
	}
	remaining := 73.5
	return agent.AccountDetails{
		Email:  target.Route + "@example.invalid",
		Plan:   "Pro",
		Limits: []agent.Limit{{Label: "每周", RemainingPercent: &remaining}},
	}, nil
}

func TestAccountDetailsDiscardAfterWorkspaceChange(t *testing.T) {
	b, _, _ := newTestBridge(t)
	local := &delayedAccount{pending: make(chan struct{}), resume: make(chan struct{})}
	b.local = local
	project := b.store.State().Projects[0]
	id := project.ID
	done := make(chan error, 1)
	go func() {
		value, err := b.accountDetails(id, "", agent.Target{Route: "codex"})
		if value != nil {
			err = errors.New("login from former workspace")
		}
		done <- err
	}()
	select {
	case <-local.pending:
	case err := <-done:
		t.Fatalf("missing query: %v", err)
	case <-time.After(3 * time.Second):
		t.Fatal("account details blocked")
	}
	project.Folder = t.TempDir()
	_, err := b.store.SaveProject(project)
	close(local.resume)
	if err != nil {
		t.Fatal(err)
	}
	if err := <-done; !errors.Is(err, agent.ErrAuthorizationChanged) {
		t.Fatalf("expected scope change, got %v", err)
	}
}
