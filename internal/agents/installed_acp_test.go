package agents

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"fewpeers/internal/agent"
)

// Explicit opt-in: a native client can record an empty session. Only create
// one in a fresh scratch folder. Never forward session/prompt, send a user
// message, load past conversations or print identifiers.
func TestInstalledACPOptions(t *testing.T) {
	if os.Getenv("FEWPEERS_CHECK_ACP_OPTIONS") != "1" {
		t.Skip("optional empty-session check")
	}
	for _, route := range []string{"cursor", "grok"} {
		t.Run(route, func(t *testing.T) {
			t.Parallel()
			dir, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			manager := New(dir)
			if !manager.Available(route) {
				t.Skip("not installed")
			}
			ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
			defer cancel()
			target := agent.Target{Route: route}
			models, err := manager.Catalog(ctx, target, dir)
			if err != nil {
				t.Fatal("model list", err)
			}
			for _, candidate := range models.Models {
				if target.Model == "" || candidate.Default {
					target.Model = candidate.ID
					target.Effort = candidate.DefaultEffort
				}
			}
			if route == "grok" && os.Getenv("FEWPEERS_CHECK_GROK_CHOICE") == "alternate" {
				current := target.Model
				for _, model := range models.Models {
					if model.ID == current || !strings.HasPrefix(model.ID, "grok-") || !slices.Contains(model.Efforts, "low") {
						continue
					}
					target.Model, target.Effort = model.ID, "low"
					break
				}
				if target.Model == current {
					t.Skip("no alternative Grok model with a low reasoning option")
				}
			}
			if choice := os.Getenv("FEWPEERS_CHECK_CURSOR_CHOICE"); route == "cursor" && choice == "off" {
				target.Effort = ""
				for _, model := range models.Models {
					if slices.Contains(model.Efforts, "off") && slices.Contains(model.Efforts, "high") {
						target.Model, target.Effort = model.ID, "off"
						break
					}
				}
				if target.Effort != "off" {
					t.Skip("no models with an explicit off and high setting")
				}
			} else if route == "cursor" && choice != "" {
				target.Model = "grok-4.7"
				target.Effort = "low"
				if choice == "fast" {
					target.ServiceTier = "fast"
				}
			}
			t.Logf("catalog=%d, requires per-request consent=%t", len(models.Models), models.ConfirmBilling)
			peer, err := manager.connectScoped(ctx, target, dir, "", route == "cursor")
			if err != nil {
				t.Fatal("connect", err)
			}
			defer func() {
				peer.close()
				if _, err := os.Stat(peer.scratch); !os.IsNotExist(err) {
					t.Error("temporary profile was not removed")
				}
			}()
			t.Logf("initialized with model=%t, metadata=%t, image=%t, list=%t, load=%t", target.Model != "", peer.modelState != nil, peer.canImage, peer.canList, peer.canLoad)
			if os.Getenv("FEWPEERS_CHECK_ACP_PREWRITE") == "1" {
				checkInstalledBeforeWrite(t, ctx, manager, peer, dir, target, models.LoginID)
				return
			}
			id, state, err := peer.openACP("", dir, nil)
			if err != nil {
				t.Fatal("open", err)
			}
			if route == "cursor" {
				files, _ := filepath.Glob(filepath.Join(peer.scratch, "projects", "*", ".workspace-trusted"))
				if len(files) != 1 {
					t.Errorf("expected a single temporary trust marker, found %d", len(files))
				}
			}
			t.Logf("opened, model=%t, match=%t, modes=%t, options=%d", acpModel(state) != "", acpModel(state) == target.Model, state["modes"] != nil, len(arr(state["configOptions"])))
			state, err = peer.readOnlyACP(id, state)
			if err != nil {
				t.Fatal("read-only", err)
			}
			var ack acpConfirmation
			if err := ack.add(state); err != nil {
				t.Fatal("confirmation", err)
			}
			if selected, err := peer.selectACP(id, state, target); err != nil || selected != target.Model {
				t.Fatal("model", err)
			}
			if err := peer.confirmIdentity(models.LoginID); err != nil {
				t.Fatal("identity", err)
			}
			t.Log("read-only configuration, selected model and login confirmed; no prompt")
		})
	}
}
