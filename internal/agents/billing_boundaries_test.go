package agents

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"fewpeers/internal/agent"
)

func TestSubscriptionRejectsInvalidCapsAndPartialAbout(t *testing.T) {
	grok := func(mode string) object {
		return object{"status": "ok", "plan": "test-plan", "usedPercent": 15.5,
			"payAsYouGo": object{"mode": mode, "usedCents": 0}}
	}
	cursor := func() object {
		return object{"cliVersion": "2026.12.15", "userEmail": "member@example.invalid", "subscriptionTier": "premium"}
	}
	limited := grok("limited")
	capFixture(0)(limited)
	for _, tc := range []struct {
		name, route string
		initial     object
		patch       func(object)
		want        error
		after       bool
	}{
		{"off-positive", "grok", grok("off"), capFixture(15), errOverage, false},
		{"disabled-invalid", "grok", grok("disabled"), capFixture("0"), errBillingUnknown, false},
		{"unlimited-positive", "grok", grok("unlimited"), capFixture(15), errOverage, false},
		{"no-personal-limit-invalid", "grok", grok("noPersonalLimit"), capFixture(nil), errBillingUnknown, false},
		{"unlimited-positive-after-confirmation", "grok", grok("unlimited"), capFixture(15), errOverage, true},
		{"no-personal-limit-fraction-after-confirmation", "grok", grok("noPersonalLimit"), capFixture(0.5), errBillingUnknown, true},
		{"limited-zero", "grok", limited, func(object) {}, nil, true},
		{"unlimited-absent", "grok", grok("unlimited"), func(object) {}, nil, true},
		{"cursor-status-null", "cursor", cursor(), nullFixture("status"), errCursorBilling, false},
		{"cursor-percentage-null", "cursor", cursor(), nullFixture("usedPercent"), errCursorBilling, false},
		{"cursor-extra-null-after-confirmation", "cursor", cursor(), nullFixture("payAsYouGo"), errCursorBilling, true},
		{"cursor-compact", "cursor", cursor(), func(object) {}, nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			manager, request := fixture(t, tc.route, "client")
			if tc.route == "cursor" {
				request.Target.Model, request.Target.Effort = "grok-4.7", "low"
			}
			// Use the normal test peer for ACP and a local JSON fixture for
			// both standalone billing probes. No installed CLI runs here.
			bin := filepath.Join(manager.home, "billing-bin")
			if err := os.Mkdir(bin, 0700); err != nil {
				t.Fatal(err)
			}
			wrapper := `#!/bin/sh
case "$*" in
  'about --format json'|'--no-auto-update usage --json') exec /bin/cat "$HOME/test-billing.json" ;;
esac
exec "$HOME/workspace/` + tc.route + `" "$@"
`
			manager.paths[tc.route] = filepath.Join(bin, tc.route)
			if err := os.WriteFile(manager.paths[tc.route], []byte(wrapper), 0700); err != nil {
				t.Fatal(err)
			}
			write := func() {
				t.Helper()
				raw, err := json.Marshal(tc.initial)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(manager.home, "test-billing.json"), raw, 0600); err != nil {
					t.Fatal(err)
				}
			}
			if !tc.after {
				tc.patch(tc.initial)
			}
			write()
			approvals := 0
			request.Approve = func(context.Context, agent.Approval) bool {
				approvals++
				if tc.after {
					tc.patch(tc.initial)
					write()
				}
				return true
			}
			_, err := manager.Run(t.Context(), request, func(agent.Progress) {})
			if err != tc.want || tc.after != (approvals == 1) {
				t.Errorf("outcome=%v, want=%v, approvals=%d", err, tc.want, approvals)
			}
			if tc.want != nil {
				assertNoPrompt(t, request)
			} else if _, err := os.Stat(fixtureFile(request, "prompt")); err != nil {
				t.Fatalf("valid subscription did not send: %v", err)
			}
		})
	}
}

func capFixture(value any) func(object) {
	return func(info object) { obj(info["payAsYouGo"])["limitCents"] = value }
}

func nullFixture(field string) func(object) {
	return func(info object) { info[field] = nil }
}
