package main

import (
	"context"
	"encoding/json"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"fewpeers/internal/agent"
	"fewpeers/internal/workbench"
)

type directoryLoginFixture struct {
	recorder
	child string
}

func (f *directoryLoginFixture) ProbeIdentity(_ context.Context, _, folder string) (string, string, error) {
	if folder == f.child {
		return homeID, "合成子工作区登录", nil
	}
	return workID, "合成主工作区登录", nil
}

func (f *directoryLoginFixture) AccountDetails(_ context.Context, target agent.Target, folder string) (agent.AccountDetails, error) {
	if target.Route == "codex" && folder == f.child {
		return agent.AccountDetails{Email: "child@example.invalid"}, nil
	}
	return agent.AccountDetails{Email: "root@example.invalid"}, nil
}

func TestBindingProbeDirectoryIdentity(t *testing.T) {
	b, _, _ := newTestBridge(t)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	child, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	project, err := b.store.SaveProject(workbench.Project{Name: "合成项目", Folder: root})
	if err != nil {
		t.Fatal(err)
	}
	subspace, err := b.store.SaveWorkspace(project.ID, workbench.Workspace{Name: "合成子工作区", Folder: child})
	if err != nil {
		t.Fatal(err)
	}
	b.local = &directoryLoginFixture{child: child}
	details := invoke(t, b, "account.details", data{"projectID": project.ID, "workspaceID": subspace.ID, "target": agent.Target{Route: "codex"}})
	if details["email"] != "child@example.invalid" {
		t.Fatal("account page did not find child fixture")
	}
	got := invoke(t, b, "connection.probe", data{"projectID": project.ID, "workspaceID": subspace.ID, "route": "codex"})
	if got["accountID"] != homeID {
		t.Fatal("identity probe confirmed a different directory")
	}
}

type delayedBindingProbe struct {
	directoryLoginFixture
	started    chan struct{}
	release    chan struct{}
	substitute string
	begun      atomic.Bool
}

func (f *delayedBindingProbe) ProbeIdentity(ctx context.Context, route, folder string) (string, string, error) {
	if folder != f.child {
		if !f.begun.Swap(true) {
			close(f.started)
			select {
			case <-f.release:
			case <-ctx.Done():
				return "", "", ctx.Err()
			}
		} else if f.substitute != "" {
			return f.substitute, "合成替代登录", nil
		}
	}
	return f.directoryLoginFixture.ProbeIdentity(ctx, route, folder)
}

func callDelayedBindingProbe(t *testing.T, b *bridge, fixture *delayedBindingProbe, project string) <-chan error {
	t.Helper()
	fixture.started = make(chan struct{})
	fixture.release = make(chan struct{})
	t.Cleanup(func() {
		select {
		case <-fixture.release:
		default:
			close(fixture.release)
		}
	})
	b.local = fixture
	done := make(chan error, 1)
	raw, _ := json.Marshal(data{"projectID": project, "route": "codex"})
	go func() {
		_, err := b.dispatch("connection.probe", raw)
		done <- err
	}()
	select {
	case <-fixture.started:
	case <-time.After(time.Second):
		t.Fatal("main workspace probe did not start")
	}
	return done
}

func finishDelayedBindingProbe(t *testing.T, fixture *delayedBindingProbe, done <-chan error) error {
	t.Helper()
	close(fixture.release)
	select {
	case err := <-done:
		return err
	case <-time.After(time.Second):
		t.Fatal("main workspace probe did not finish")
		return nil
	}
}

func TestBindingProbeOutOfOrderDirectories(t *testing.T) {
	b, _, _ := newTestBridge(t)
	project := b.store.State().Projects[0]
	child, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	subspace, err := b.store.SaveWorkspace(project.ID, workbench.Workspace{Name: "合成子工作区", Folder: child})
	if err != nil {
		t.Fatal(err)
	}
	fixture := &delayedBindingProbe{directoryLoginFixture: directoryLoginFixture{child: child}}
	done := callDelayedBindingProbe(t, b, fixture, project.ID)
	confirmed := invoke(t, b, "connection.probe", data{"projectID": project.ID, "workspaceID": subspace.ID, "route": "codex"})
	if confirmed["accountID"] != homeID {
		t.Fatal("child workspace did not confirm its own login")
	}
	if err := finishDelayedBindingProbe(t, fixture, done); err != nil {
		t.Fatal(err)
	}
	target := agent.Target{Route: "codex", AccountID: homeID}
	save := data{"projectID": project.ID, "probeID": confirmed["probeID"], "target": target, "name": "子目录登录"}
	rejectAccount(t, b, "target.save", save)
	save["workspaceID"] = subspace.ID
	invoke(t, b, "target.save", save)
}

func TestBindingProbeNewestAndRemoval(t *testing.T) {
	b, _, _ := newTestBridge(t)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	project, err := b.store.SaveProject(workbench.Project{Name: "合成主工作区", Folder: root})
	if err != nil {
		t.Fatal(err)
	}
	fixture := &delayedBindingProbe{substitute: homeID}
	done := callDelayedBindingProbe(t, b, fixture, project.ID)
	query := data{"projectID": project.ID, "route": "codex"}
	confirmed := invoke(t, b, "connection.probe", query)
	if confirmed["accountID"] != homeID {
		t.Fatal("second probe did not confirm the changed login")
	}
	if err := finishDelayedBindingProbe(t, fixture, done); err == nil {
		t.Fatal("superseded probe remained valid")
	}
	target := agent.Target{Route: "codex", AccountID: homeID}
	save := data{"projectID": project.ID, "probeID": confirmed["probeID"], "target": target, "name": "新登录"}
	invoke(t, b, "target.save", save)
	save["probeID"] = invoke(t, b, "connection.probe", query)["probeID"]
	// Remove the account while a separate, unused ticket for it still exists.
	invoke(t, b, "account.remove", data{"target": target})
	rejectAccount(t, b, "target.save", save)
}
