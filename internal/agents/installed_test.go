package agents

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"fewpeers/internal/agent"
)

// Explicit opt-in only. No session creation, prompts, private folders or account
// identifiers. For session listings the working directory is a fresh empty one.
func TestInstalled(t *testing.T) {
	if os.Getenv("FEWPEERS_CHECK_INSTALLED") != "1" {
		t.Skip("optional local handshake")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m := New(dir)
	for _, route := range []string{"codex", "antigravity", "grok", "cursor", "pi"} {
		t.Run(route, func(t *testing.T) {
			t.Parallel()
			if !m.Available(route) {
				t.Skip("not installed")
			}
			ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
			defer cancel()
			accountID, hint, err := m.ProbeIdentity(ctx, route, dir)
			if err != nil {
				t.Fatal("initialize", err)
			}
			if (accountID == "") != (hint == "") || (accountID != "" && len(accountID) != 32) {
				t.Fatal("invalid identity metadata")
			}
			t.Log("initialized, bindable identity:", accountID != "")
			items, _, err := m.List(ctx, route, dir)
			if err != nil {
				t.Fatal("list", err)
			}
			if len(items) != 0 {
				t.Fatal("foreign session in fresh folder")
			}
			t.Log("empty directory scoped correctly")
		})
	}
}

// Read only public capability metadata using each program's current login.
// The log contains counts, never installed account details or model names.
func TestInstalledCatalog(t *testing.T) {
	if os.Getenv("FEWPEERS_CHECK_INSTALLED") != "1" {
		t.Skip("optional local catalogs")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	manager := New(dir)
	for _, route := range []string{"codex", "antigravity", "grok", "cursor", "pi"} {
		t.Run(route, func(t *testing.T) {
			t.Parallel()
			if !manager.Available(route) {
				t.Skip("not installed")
			}
			catalog, err := manager.Catalog(t.Context(), agent.Target{Route: route}, dir)
			if err != nil {
				t.Fatal(err)
			}
			efforts, fast, images, noImages := 0, 0, 0, 0
			for _, model := range catalog.Models {
				if model.ID == "" || model.Name == "" {
					t.Fatal("empty model details")
				}
				if len(model.Efforts) != 0 {
					efforts++
				}
				if model.ImageInput != nil {
					if *model.ImageInput {
						images++
					} else {
						noImages++
					}
				}
				if model.FastTier != "" {
					fast++
				}
			}
			t.Logf("models=%d effort-capable=%d fast-capable=%d limits=%d verified=%t images=%d no-images=%d consent=%t", len(catalog.Models), efforts, fast, len(catalog.Limits), agent.ValidAccountID(catalog.LoginID), images, noImages, catalog.ConfirmBilling)
		})
	}
}

// Inspect subscription acknowledgements independently from the loopback
// Responses transport. These threads are ephemeral. No turn or prompt is sent.
func TestInstalledCodexOptions(t *testing.T) {
	if os.Getenv("FEWPEERS_CHECK_INSTALLED") != "1" {
		t.Skip("optional Codex session handshake")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	manager := New(dir)
	if !manager.Available("codex") {
		t.Skip("not installed")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	peer, err := manager.connect(ctx, agent.Target{Route: "codex"}, dir, "")
	if err != nil {
		t.Fatal(err)
	}
	defer peer.close()
	models, err := peer.codexModels()
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, model := range models {
		for _, effort := range model.Efforts {
			if seen[effort] {
				continue
			}
			seen[effort] = true
			config := object{"model_reasoning_effort": effort, "web_search": "disabled", "features.shell_tool": false, "features.plugins": false, "features.hooks": false, "features.apps": false, "mcp_servers": object{}}
			params := object{"cwd": dir, "model": model.ID, "modelProvider": "openai", "allowProviderModelFallback": false, "approvalPolicy": "never", "approvalsReviewer": "user", "sandbox": "read-only", "config": config}
			if model.FastTier != "" {
				params["serviceTier"] = model.FastTier
			}
			isolateCodex(params, agent.Request{Permission: "readonly"})
			reply, err := peer.call("thread/start", params, nil)
			if err != nil {
				t.Fatalf("open %s: %v", effort, err)
			}
			if obj(reply["thread"])["ephemeral"] != true || reply["isolatedDynamicTools"] != true || reply["modelProvider"] != "openai" || reply["model"] != model.ID {
				t.Fatal("subscription did not acknowledge an isolated thread")
			}
			t.Logf("effort=%s, echoed=%s, requested fast=%t, tier confirmed=%t", effort, str(reply["reasoningEffort"]), model.FastTier != "", reply["serviceTier"] == model.FastTier)
			if reply["reasoningEffort"] != effort || model.FastTier != "" && reply["serviceTier"] != model.FastTier {
				t.Errorf("subscription option %s was not confirmed", effort)
			}
		}
	}
	if len(seen) == 0 {
		t.Fatal("no subscription effort choices")
	}
}

// Read-only diagnostic. Never log or store the identity or any balance.
func TestInstalledAccountDetails(t *testing.T) {
	if os.Getenv("FEWPEERS_CHECK_INSTALLED") != "1" {
		t.Skip("optional local account metadata")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	manager := New(dir)
	for _, route := range []string{"codex", "antigravity", "grok", "cursor", "pi"} {
		t.Run(route, func(t *testing.T) {
			t.Parallel()
			if !manager.Available(route) {
				t.Skip("not installed")
			}
			ctx, cancel := context.WithTimeout(t.Context(), 35*time.Second)
			defer cancel()
			d, err := manager.AccountDetails(ctx, agent.Target{Route: route}, dir)
			if err != nil {
				t.Fatal("unable to verify account details")
			}
			if route != "pi" && !agent.ValidAccountID(d.LoginID) {
				t.Fatal("profile not verified")
			}
			t.Logf("verified=%t email=%t quota-windows=%d credits-reported=%t billing-notice=%t", d.LoginID != "", d.Email != "", len(d.Limits), d.Credits != nil, d.BillingNotice != "")
		})
	}
}
