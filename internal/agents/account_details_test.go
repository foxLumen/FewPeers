package agents

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"fewpeers/internal/agent"
)

func TestAccountDetailsDoNotNeedAModelOrStartSessions(t *testing.T) {
	for _, tc := range []struct {
		route     string
		limits    int
		remaining float64
	}{
		{"codex", 2, 86}, {"antigravity", 1, 50}, {"grok", 1, 84.5}, {"cursor", 1, 84.5},
	} {
		t.Run(tc.route, func(t *testing.T) {
			t.Parallel()
			m, q := fixture(t, tc.route, "catalog-empty")
			info, err := m.AccountDetails(t.Context(), q.Target, q.Folder)
			if err != nil || info.Email != "member@example.invalid" || len(info.Limits) != tc.limits || info.Limits[0].RemainingPercent == nil || *info.Limits[0].RemainingPercent != tc.remaining {
				t.Fatalf("missing login or allowance: %+v, %v", info, err)
			}
			assertNoPrompt(t, q)
			if _, err := os.Stat(fixtureFile(q, "opened")); !os.IsNotExist(err) {
				t.Fatalf("opened a session to get account info: %v", err)
			}
			id, hint, err := m.ProbeIdentity(t.Context(), tc.route, q.Folder)
			if err != nil || !agent.ValidAccountID(id) || strings.Contains(hint, "member@") {
				t.Fatal("probe must keep its original masked identity")
			}
			q.Target.AccountID = id
			if err := os.WriteFile(fixtureFile(q, "case"), []byte("other"), 0600); err != nil {
				t.Fatal(err)
			}
			info, err = m.AccountDetails(t.Context(), q.Target, q.Folder)
			if err == nil || info.Email != "" || info.Limits != nil {
				t.Fatal("exposed another account's information")
			}
		})
	}
}

func TestAccountDetailsRecheckAndIsolation(t *testing.T) {
	for _, tc := range []struct{ route, mode string }{
		{"codex", "switch-after-start"}, {"codex", "unidentified"}, {"grok", "unidentified"}, {"antigravity", "key"}, {"cursor", "negative"},
	} {
		m, q := fixture(t, tc.route, tc.mode)
		info, err := m.AccountDetails(t.Context(), q.Target, q.Folder)
		if err == nil || info.Email != "" || info.Limits != nil {
			t.Errorf("%+v leaked account details", tc)
		}
	}
	m, q := fixture(t, "grok", "billing-capped")
	info, err := m.AccountDetails(t.Context(), q.Target, q.Folder)
	if err != nil || len(info.Limits) != 1 || info.BillingNotice == "" {
		t.Fatal("lost visible quota or billing warning")
	}
	if _, err = m.AccountDetails(t.Context(), agent.Target{Route: "deepseek", Executor: "codex"}, q.Folder); err == nil {
		t.Fatal("used a subscription for an API key")
	}
	if _, err := m.Run(t.Context(), q, func(agent.Progress) {}); err == nil {
		t.Fatal("read-only view enabled overage")
	}
	assertNoPrompt(t, q)
}

func TestCursorStructuredStatusAndLegacyLines(t *testing.T) {
	user := "member@example.invalid"
	old := identify("cursor", "", "", user)
	profile := object{"status": "authenticated", "isAuthenticated": true, "hasAccessToken": true, "hasRefreshToken": true, "userInfo": object{"email": user}}
	raw, _ := json.Marshal(profile)
	for _, response := range []string{string(raw), "✓ Logged in as " + user + "\nSession key: protected", "Logged in as " + user} {
		got, err := cursorIdentity(response)
		if err != nil || got.id != old.id || got.email != user || strings.Contains(got.hint, "member@") {
			t.Errorf("lost established identity: %v", err)
		}
	}
	for _, line := range []string{"Not logged in as " + user, "✓ Logged in as " + user + "\nLogged in as someone@example.invalid", "✓ Logged in as " + user + "\nAPI Key", "{broken"} {
		if login, err := cursorIdentity(line); err == nil || login.id != "" {
			t.Error("ambiguous text login accepted")
		}
	}
	for field, value := range map[string]any{"status": "unauthenticated", "isAuthenticated": false, "hasAccessToken": false, "hasRefreshToken": false, "authType": "apiKey"} {
		prior := profile[field]
		profile[field] = value
		raw, _ := json.Marshal(profile)
		if login, err := cursorIdentity(string(raw)); err == nil || login.id != "" {
			t.Errorf("ambiguous %s accepted", field)
		}
		profile[field] = prior
	}
}

func TestAccountDetailsCodexCredits(t *testing.T) {
	for _, tc := range []struct {
		value     object
		want      string
		unlimited bool
	}{
		{object{"hasCredits": true, "unlimited": false, "balance": "16.9600"}, "16.9600", false},
		{object{"hasCredits": false, "unlimited": false, "balance": "0"}, "0", false},
		{object{"hasCredits": true, "unlimited": true}, "", true},
		{object{"hasCredits": false, "unlimited": false, "balance": "5.00"}, "", false},
		{object{"hasCredits": false, "unlimited": false}, "", false},
		{object{"hasCredits": true, "unlimited": false, "balance": "not a number"}, "", false},
		{object{"unlimited": false, "balance": "13"}, "", false},
	} {
		got := codexCredits(object{"rateLimits": object{"credits": tc.value}})
		if tc.want == "" && !tc.unlimited {
			if got != nil {
				t.Fatalf("unverified credits shown: %+v", got)
			}
		} else if got == nil || got.Amount != tc.want || got.Unlimited != tc.unlimited {
			t.Fatalf("missing credit snapshot: %+v", got)
		}
	}
}
