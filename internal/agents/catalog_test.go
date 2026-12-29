package agents

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"fewpeers/internal/agent"
)

func TestCatalog(t *testing.T) {
	for _, route := range []string{"codex", "antigravity", "grok", "cursor", "pi"} {
		t.Run(route, func(t *testing.T) {
			t.Parallel()
			manager, request := fixture(t, route, "catalog")
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			got, err := manager.Catalog(ctx, request.Target, request.Folder)
			if err != nil || len(got.Models) != 2 {
				t.Fatalf("unexpected catalog %+v %v", got, err)
			}
			model := got.Models[0]
			switch route {
			case "codex":
				if model.ID != "test-model" || model.Name != "Test" || !model.Default || model.DefaultEffort != "medium" ||
					model.FastTier != "priority" || !slices.Equal(model.Efforts, []string{"medium", "high"}) ||
					got.Models[1].ID != "legacy" || got.Models[1].FastTier != "fast" {
					t.Fatalf("wrong Codex options: %+v", got)
				}
				if got.Plan != "pro" || len(got.Limits) != 2 || got.Limits[0].RemainingPercent == nil ||
					*got.Limits[0].RemainingPercent != 86 || got.Limits[0].ResetsAt != 1735000000000 ||
					got.Limits[1].RemainingPercent == nil || *got.Limits[1].RemainingPercent != 0 {
					t.Fatalf("wrong Codex limits: %+v", got)
				}
			case "antigravity":
				if model.ID != "test-model" || !slices.Equal(model.Efforts, []string{"high", "low"}) ||
					got.Models[1].ID != "special" || len(got.Models[1].Efforts) != 0 ||
					len(got.Limits) != 1 || got.Limits[0].RemainingPercent == nil || *got.Limits[0].RemainingPercent != 50 ||
					got.Limits[0].ResetsAt != 1735689600000 {
					t.Fatalf("wrong Antigravity options: %+v", got)
				}
			case "grok":
				if model.ID != "test-model" || !model.Default || model.DefaultEffort != "high" ||
					!slices.Equal(model.Efforts, []string{"low", "high"}) || got.Models[1].ID != "basic" {
					t.Fatalf("wrong Grok options: %+v", got)
				}
			case "cursor":
				if model.ID != "test-model-high" || model.FastTier != "fast" || !model.Default || got.Models[1].ID != "basic" {
					t.Fatalf("wrong Cursor options: %+v", got)
				}
			case "pi":
				if model.ID != "a/test-model" || !model.Default || model.DefaultEffort != "high" ||
					!slices.Equal(model.Efforts, []string{"off", "low", "high", "xhigh"}) || got.Models[1].ID != "b/test-model" ||
					got.Models[1].Default || len(got.Models[1].Efforts) > 1 {
					t.Fatalf("wrong Pi options: %+v", got)
				}
			}
			assertNoPrompt(t, request)
			if _, err := os.Stat(fixtureFile(request, "opened")); !os.IsNotExist(err) {
				t.Fatal("discovery created a session")
			}
		})
	}
}

func assertNoPrompt(t *testing.T, request agent.Request) {
	t.Helper()
	if _, err := os.Stat(fixtureFile(request, "prompt")); !os.IsNotExist(err) {
		t.Fatal("sent user material")
	}
}

func TestCatalogGuards(t *testing.T) {
	for _, route := range []string{"codex", "antigravity", "grok", "cursor", "pi"} {
		t.Run(route, func(t *testing.T) {
			t.Parallel()
			manager, request := fixture(t, route, "catalog")
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			request.Target.AccountID = strings.Repeat("1", 32)
			if catalog, err := manager.Catalog(ctx, request.Target, request.Folder); err != errAccount || len(catalog.Models) != 0 {
				t.Fatalf("wrong account accepted: %+v %v", catalog, err)
			}
			request.Target.AccountID = ""
			if err := os.WriteFile(fixtureFile(request, "case"), []byte("catalog-empty"), 0600); err != nil {
				t.Fatal(err)
			}
			if catalog, err := manager.Catalog(ctx, request.Target, request.Folder); err == nil || len(catalog.Models) != 0 {
				t.Fatalf("empty catalog accepted: %+v %v", catalog, err)
			}
			assertNoPrompt(t, request)
		})
	}
}

func TestCatalogStopsCursorCycles(t *testing.T) {
	manager, request := fixture(t, "codex", "catalog-cycle")
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	if _, err := manager.Catalog(ctx, request.Target, request.Folder); err != errProtocol {
		t.Fatal("pagination cycle", err)
	}
}

func TestCatalogDoesNotUseLocalSubscriptionForAPI(t *testing.T) {
	manager, request := fixture(t, "codex", "catalog")
	request.Target = agent.Target{Route: "deepseek", Executor: "codex", Model: "test-model"}
	if _, err := manager.Catalog(t.Context(), request.Target, request.Folder); err == nil {
		t.Fatal("used subscription for an API catalog")
	}
	if _, err := os.Stat(fixtureFile(request, "initialized")); !os.IsNotExist(err) {
		t.Fatal("subscription handshake should not have happened")
	}
}

func TestFilterCatalogLimitsExternalOptions(t *testing.T) {
	manager, req := fixture(t, "codex", "")
	target := agent.Target{Route: "deepseek", Executor: "codex"}
	model := agent.ModelInfo{ID: "test-model", Name: "Test", DefaultEffort: "high", Efforts: []string{"none", "low", "medium", "high", "xhigh", "ultra", "max", "enabled"}}
	catalog := agent.Catalog{Models: []agent.ModelInfo{model, {ID: "unusable/name", Name: "Invalid"}}}
	filtered, err := manager.FilterCatalog(t.Context(), target, catalog)
	if err != nil || len(filtered.Models) != 1 || !slices.Equal(filtered.Models[0].Efforts, []string{"low", "medium", "high", "xhigh", "max"}) || filtered.Models[0].DefaultEffort != "high" {
		t.Fatalf("unexpected Codex API options: %+v %v", filtered, err)
	}
	if len(catalog.Models) != 2 || len(catalog.Models[0].Efforts) != 8 {
		t.Error("provider catalog changed")
	}
	if _, err := os.Stat(fixtureFile(req, "initialized")); !os.IsNotExist(err) {
		t.Fatal("used subscription")
	}
	for _, route := range []string{"codex", "gemini"} {
		target.Route = route
		if _, err := manager.FilterCatalog(t.Context(), target, catalog); err == nil {
			t.Fatal("unsupported combination")
		}
	}
}

func TestAdvertisedImageCapability(t *testing.T) {
	for _, route := range []string{"grok", "cursor"} {
		for _, mode := range []string{"catalog", "media"} {
			t.Run(route+"/"+mode, func(t *testing.T) {
				t.Parallel()
				m, req := fixture(t, route, mode)
				list, err := m.Catalog(t.Context(), req.Target, req.Folder)
				if err != nil || len(list.Models) == 0 {
					t.Fatalf("catalog unavailable: %v", err)
				}
				for _, model := range list.Models {
					if model.ImageInput == nil || *model.ImageInput != (mode == "media") {
						t.Errorf("image input on %s did not reflect the ACP client", model.ID)
					}
				}
				assertNoPrompt(t, req)
			})
		}
	}
}
