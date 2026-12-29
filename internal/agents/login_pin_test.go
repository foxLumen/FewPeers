package agents

import (
	"errors"
	"os"
	"strings"
	"testing"

	"fewpeers/internal/agent"
)

func TestCatalogBindsCurrentSubscription(t *testing.T) {
	for _, route := range []string{"codex", "antigravity"} {
		t.Run(route, func(t *testing.T) {
			manager, native := fixture(t, route, "catalog")
			first, _, err := manager.ProbeIdentity(t.Context(), route, native.Folder)
			if err != nil || first == "" {
				t.Fatal("first synthetic identity", err)
			}
			q := native
			q.Target.Executor = "fewpeers"
			catalog, err := manager.Catalog(t.Context(), q.Target, q.Folder)
			if err != nil || len(catalog.Models) == 0 {
				t.Fatal("first identity's catalog", err)
			}
			q.Target.Model = catalog.Models[0].ID
			q.Messages = []agent.Message{
				{Role: "user", Content: "synthetic previous context from account A"},
				{Role: "assistant", Content: "synthetic answer from account A"},
				{Role: "user", Content: "synthetic follow-up"},
			}
			if err := os.WriteFile(fixtureFile(native, "case"), []byte("other"), 0600); err != nil {
				t.Fatal(err)
			}
			second, _, err := manager.ProbeIdentity(t.Context(), route, native.Folder)
			if err != nil || second == "" || first == second {
				t.Fatal("second synthetic identity", err)
			}
			engine := agent.NewEngine(nil)
			q.Target.AccountID = first
			_, err = engine.RunSubscription(t.Context(), q, manager, func(agent.Progress) {})
			if !errors.Is(err, errAccount) {
				t.Fatal("an explicitly pinned old account must be rejected", err)
			}
			assertNoPrompt(t, native)
			q.Target.AccountID = ""
			if catalog.LoginID != first {
				t.Fatal("catalog did not identify its current login")
			}
			q.Target.LoginID = catalog.LoginID
			_, err = engine.RunSubscription(t.Context(), q, manager, func(agent.Progress) {})
			if !errors.Is(err, errAccount) {
				t.Fatal("switched subscription accepted", err)
			}
			assertNoPrompt(t, native)
		})
	}
}
func TestFlowCodexHistorySwitchesLoginBeforeFollowup(t *testing.T) {
	manager, req := fixture(t, "codex", "")
	previous, _, err := manager.ProbeIdentity(t.Context(), "codex", req.Folder)
	if err != nil || previous == "" {
		t.Fatalf("account A: %q, %v", previous, err)
	}
	list, _, err := manager.List(t.Context(), "codex", req.Folder)
	if err != nil || len(list) != 1 {
		t.Fatalf("list: %v", err)
	}
	original, err := manager.Read(t.Context(), list[0], req.Folder)
	if err != nil || original.Version == "" || !strings.Contains(original.Preview, "已有回答") {
		t.Fatalf("preview: %+v, %v", original, err)
	}
	if again, err := manager.Read(t.Context(), original, req.Folder); err != nil || again.Preview != original.Preview {
		t.Fatalf("open: %+v %v", again, err)
	}
	if err := os.WriteFile(fixtureFile(req, "case"), []byte("other"), 0600); err != nil {
		t.Fatal(err)
	}
	current, _, err := manager.ProbeIdentity(t.Context(), "codex", req.Folder)
	if err != nil || current == "" || current == previous {
		t.Fatalf("account B: %q, %v", current, err)
	}
	req.Target, req.NativeID, req.NativeVersion = original.Target, original.NativeID, original.Version
	if original.Target.LoginID != previous {
		t.Fatal("missing original login")
	}
	if _, err := manager.Run(t.Context(), req, func(agent.Progress) {}); err != nil {
		t.Logf("send error: %v", err)
	}
	assertNoPrompt(t, req)
}

func TestLoginPinOnlyBindsUnnamedLocalTargets(t *testing.T) {
	id := strings.Repeat("a", 32)
	for _, target := range []agent.Target{
		{Route: "codex", LoginID: "wrong"},
		{Route: "gemini", Model: "x", LoginID: id},
		{Route: "pi", LoginID: id},
		{Route: "codex", AccountID: id, LoginID: id},
	} {
		if target.ValidateOptions() == nil {
			t.Fatal("accepted mixed login identity")
		}
	}
}
