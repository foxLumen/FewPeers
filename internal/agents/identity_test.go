package agents

import (
	"context"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"fewpeers/internal/agent"
)

func TestBoundAccount(t *testing.T) {
	for _, route := range []string{"antigravity", "codex", "grok", "cursor"} {
		t.Run(route, func(t *testing.T) {
			t.Parallel()
			m, q := fixture(t, route, "")
			ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
			defer cancel()
			id, label, err := m.ProbeIdentity(ctx, route, q.Folder)
			if err != nil || !regexp.MustCompile("^[0-9a-f]{32}$").MatchString(id) || label == "" ||
				strings.Contains(label, "member") || strings.Contains(label, "example.invalid") {
				t.Fatalf("missing or unmasked identity: %v", err)
			}
			q.Target.AccountID = id
			if _, err := m.Run(ctx, q, func(agent.Progress) {}); err != nil {
				t.Fatal("bound account not usable", err)
			}
			prompt := fixtureFile(q, "prompt")
			if err := os.Remove(prompt); err != nil {
				t.Fatal(err)
			}
			modes := []string{"other", "key", "unidentified"}
			if route == "codex" {
				modes = append(modes, "workspace")
			}
			for _, mode := range modes {
				if err := os.WriteFile(fixtureFile(q, "case"), []byte(mode), 0600); err != nil {
					t.Fatal(err)
				}
				if _, err := m.Run(ctx, q, func(agent.Progress) {}); err == nil {
					t.Errorf("accepted %s", mode)
				}
				if _, err := os.Stat(prompt); !os.IsNotExist(err) {
					t.Fatalf("prompt sent for %s", mode)
				}
			}
		})
	}
}

func TestChangedAccountBeforePrompt(t *testing.T) {
	for _, route := range []string{"codex", "antigravity", "grok", "cursor"} {
		t.Run(route, func(t *testing.T) {
			t.Parallel()
			m, q := fixture(t, route, "")
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			id, _, err := m.ProbeIdentity(ctx, route, q.Folder)
			if err != nil || id == "" {
				t.Fatal("missing identity", err)
			}
			for _, binding := range []string{id, ""} {
				q.Target.AccountID = binding
				if err := os.WriteFile(fixtureFile(q, "case"), []byte("switch-after-start"), 0600); err != nil {
					t.Fatal(err)
				}
				if _, err := m.Run(ctx, q, func(agent.Progress) {}); err != errAccount {
					t.Errorf("bound=%t expected account error after switch, got %v", binding != "", err)
				}
				assertNoPrompt(t, q)
			}
		})
	}
}

func TestUnidentifiableLoginCannotBeNamed(t *testing.T) {
	for _, route := range []string{"codex", "antigravity", "grok", "cursor", "pi"} {
		t.Run(route, func(t *testing.T) {
			t.Parallel()
			m, q := fixture(t, route, "unidentified")
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			id, label, err := m.ProbeIdentity(ctx, route, q.Folder)
			if err != nil || id != "" || label != "" {
				t.Fatal("unknown identity should not be persisted", err)
			}
			q.Target.AccountID = strings.Repeat("b", 32)
			if _, err := m.Run(ctx, q, func(agent.Progress) {}); err == nil {
				t.Fatal("unbound login accepted")
			}
			if _, err := os.Stat(fixtureFile(q, "prompt")); !os.IsNotExist(err) {
				t.Fatal("sent prompt without verifying account")
			}
		})
	}
}

func TestUnknownProfileCannotCreateSharedAccount(t *testing.T) {
	for _, mode := range []string{"empty-id", "unknown-id-schema"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			m, q := fixture(t, "grok", mode)
			id, hint, err := m.ProbeIdentity(t.Context(), q.Target.Route, q.Folder)
			if err != nil || id != "" || hint != "" {
				t.Errorf("valid unbound login should not create a shared identity: %v", err)
			}
		})
	}
}

func TestUnidentifiedSubscriptionCannotReadHistoryOrSend(t *testing.T) {
	for _, route := range []string{"codex", "antigravity", "grok", "cursor"} {
		t.Run(route, func(t *testing.T) {
			t.Parallel()
			m, q := fixture(t, route, "")
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			item := agent.Session{Target: q.Target, NativeID: "session-test"}
			opened, err := m.Read(ctx, item, q.Folder)
			if err != nil || opened.Version == "" || !strings.Contains(opened.Preview, "已有回答") {
				t.Fatal("missing preview under a known login", err)
			}
			if err := os.WriteFile(fixtureFile(q, "case"), []byte("unidentified"), 0600); err != nil {
				t.Fatal(err)
			}
			if list, _, err := m.List(ctx, route, q.Folder); err != errAccount || len(list) != 0 {
				t.Error("unidentified login disclosed history titles", err)
			}
			if got, err := m.Read(ctx, item, q.Folder); err != errAccount || got.Preview != "" || len(got.Messages) != 0 {
				t.Error("unidentified login disclosed history content", err)
			}
			for _, resume := range []bool{true, false} {
				q.NativeID, q.NativeVersion = "", ""
				if resume {
					q.NativeID, q.NativeVersion = opened.NativeID, opened.Version
				}
				if _, err := m.Run(ctx, q, func(agent.Progress) {}); err != errAccount {
					t.Errorf("resume=%v expected an account error, got %v", resume, err)
				}
			}
			assertNoPrompt(t, q)
		})
	}
}

func TestPiUsesOwnLoginWithoutSubscriptionBinding(t *testing.T) {
	m, q := fixture(t, "pi", "unidentified")
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if _, err := m.Run(ctx, q, func(agent.Progress) {}); err != nil {
		t.Fatal("Pi login is managed by Pi", err)
	}
	if _, err := os.Stat(fixtureFile(q, "prompt")); err != nil {
		t.Fatal("prompt missing", err)
	}
}
