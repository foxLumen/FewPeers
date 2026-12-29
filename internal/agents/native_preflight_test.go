package agents

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fewpeers/internal/agent"
)

func replaceFixtureWorkspace(folder string) error {
	if filepath.Base(folder) != "workspace" {
		return errors.New("unexpected fixture folder")
	}
	if err := os.Rename(folder, folder+"-replaced"); err != nil {
		return err
	}
	return os.Mkdir(folder, 0700)
}

func TestNativeSubscriptionPinsWorkspace(t *testing.T) {
	for _, route := range []string{"cursor", "grok"} {
		for _, duringApproval := range []bool{true, false} {
			mode := "billing-workspace-replaced"
			if duringApproval {
				mode = "client"
			}
			t.Run(route+"/"+mode, func(t *testing.T) {
				t.Parallel()
				manager, request := fixture(t, route, mode)
				// The installed CLI is independent of the project folder.
				binary := filepath.Join(filepath.Dir(request.Folder), route)
				if err := os.Rename(manager.paths[route], binary); err != nil {
					t.Fatal(err)
				}
				manager.paths[route] = binary
				if duringApproval && route == "cursor" {
					request.Target.Model, request.Target.Effort = "grok-4.7", "low"
				}
				request.Approve = func(context.Context, agent.Approval) bool {
					if !duringApproval {
						t.Fatal("approval was not expected")
					}
					if err := replaceFixtureWorkspace(request.Folder); err != nil {
						t.Fatal(err)
					}
					return true
				}
				if _, err := manager.Run(t.Context(), request, func(agent.Progress) {}); err != errNativeWorkspaceChanged {
					t.Errorf("expected workspace identity check to reject replacement: %v", err)
				}
				if _, err := os.Stat(request.Folder + "-replaced"); err != nil {
					t.Fatalf("fixture did not replace the workspace: %v", err)
				}
				assertNoPrompt(t, request)
				if duringApproval {
					if _, err := os.Stat(fixtureFile(request, "opened")); !os.IsNotExist(err) {
						t.Errorf("opened a session in the replacement workspace: %v", err)
					}
				}
			})
		}
	}
}

func TestNativeSubscriptionChecksQueuedSettingsBeforePrompt(t *testing.T) {
	for _, tc := range []struct {
		route, mode, wantError string
	}{
		{"antigravity", "queued-model", errRerouted.Error()},
		{"antigravity", "queued-default-effort", errModel.Error()},
		{"antigravity", "queued-mode", "原应用更改了只读权限"},
		{"antigravity", "queued-same-model", ""},
		{"antigravity", "queued-other-session", ""},
		{"grok", "queued-model", errRerouted.Error()},
		{"grok", "queued-mode", "原应用更改了只读权限"},
		{"grok", "queued-effort", errModel.Error()},
		{"grok", "queued-default-effort", errModel.Error()},
		{"cursor", "queued-cursor-fast", errModel.Error()},
		{"grok", "queued-same-model", ""},
		{"grok", "queued-other-session", ""},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			t.Parallel()
			manager, request := fixture(t, tc.route, tc.mode)
			request.Target.Model, request.Target.Effort = "test-model", "high"
			if tc.route == "cursor" {
				request.Target.Model, request.Target.Effort = "grok-4.7", "low"
			}
			if tc.mode == "queued-default-effort" {
				request.Target.Effort = ""
			}
			request.Approve = func(context.Context, agent.Approval) bool { return true }
			_, err := manager.Run(t.Context(), request, func(agent.Progress) {})
			if (tc.wantError == "" && err != nil) || (tc.wantError != "" && (err == nil || !strings.Contains(err.Error(), tc.wantError))) {
				t.Fatalf("unexpected outcome: %v", err)
			}
			if tc.wantError != "" {
				assertNoPrompt(t, request)
			} else if _, err := os.Stat(fixtureFile(request, "prompt")); err != nil {
				t.Fatalf("verified settings did not send: %v", err)
			}
		})
	}
}

func TestGrokChecksExtraSpendWithOverageOff(t *testing.T) {
	for _, tc := range []struct {
		mode string
		want error
	}{
		{"billing-off-spent", errOverage},
		{"billing-off-spent-after-open", errOverage},
		{"billing-disabled-negative", errBillingUnknown},
		{"billing-off-fraction", errBillingUnknown},
		{"billing-off-text", errBillingUnknown},
		{"billing-off-null", errBillingUnknown},
		{"billing-off-zero", nil},
		{"billing-disabled-omitted", nil},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			t.Parallel()
			manager, request := fixture(t, "grok", tc.mode)
			request.Approve = func(context.Context, agent.Approval) bool {
				t.Error("unexpected approval for a contradictory or explicitly disabled policy")
				return false
			}
			_, err := manager.Run(t.Context(), request, func(agent.Progress) {})
			if err != tc.want {
				t.Errorf("expected %v, got %v", tc.want, err)
			}
			if tc.want != nil {
				assertNoPrompt(t, request)
			} else if _, err := os.Stat(fixtureFile(request, "prompt")); err != nil {
				t.Fatalf("unchanged disabled billing did not send: %v", err)
			}
		})
	}
}

func TestGrokDoesNotAskApprovalForChangedLogin(t *testing.T) {
	manager, request := fixture(t, "grok", "billing-switch-before-consent")
	request.Approve = func(context.Context, agent.Approval) bool {
		t.Error("offered approval for the previous login")
		return false
	}
	if _, err := manager.Run(t.Context(), request, func(agent.Progress) {}); err != errAccount {
		t.Fatalf("expected original login to be checked again: %v", err)
	}
	assertNoPrompt(t, request)
}
