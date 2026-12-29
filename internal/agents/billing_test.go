package agents

import (
	"context"
	"strings"
	"testing"
	"time"

	"fewpeers/internal/agent"
)

func TestSubscriptionGuard(t *testing.T) {
	for _, route := range []string{"grok", "cursor"} {
		for _, mode := range []string{"billing-unlimited", "billing-missing", "billing-capped", "billing-partial", "billing-limit", "billing-broken"} {
			t.Run(route+"-"+mode, func(t *testing.T) {
				t.Parallel()
				manager, req := fixture(t, route, mode)
				ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
				defer cancel()
				catalog, err := manager.Catalog(ctx, req.Target, req.Folder)
				if err != nil || len(catalog.Models) == 0 || catalog.BillingNotice == "" || strings.Contains(catalog.BillingNotice, "private") {
					t.Fatalf("missing warning or catalog: %+v %v", catalog, err)
				}
				if _, err = manager.Run(ctx, req, func(agent.Progress) {}); err == nil || !strings.Contains(err.Error(), "订阅") || ctx.Err() != nil {
					t.Fatal("billing uncertainty must block", err)
				}
				assertNoPrompt(t, req)
			})
		}
	}
}

func TestGrokVerifiedUsage(t *testing.T) {
	manager, req := fixture(t, "grok", "catalog")
	catalog, err := manager.Catalog(t.Context(), req.Target, req.Folder)
	if err != nil || catalog.BillingNotice != "" || catalog.Plan != "test-plan" || len(catalog.Limits) != 1 ||
		catalog.Limits[0].RemainingPercent == nil || *catalog.Limits[0].RemainingPercent != 84.5 || catalog.Limits[0].ResetsAt != 1735689600000 {
		t.Fatalf("usage not reconciled: %+v %v", catalog, err)
	}
}
