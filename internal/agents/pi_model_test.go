package agents

import (
	"context"
	"testing"
	"time"

	"fewpeers/internal/agent"
)

func TestPiChecksEachReportedModelField(t *testing.T) {
	for _, test := range []struct {
		name, fields, actual string
		wantErr              error
	}{
		{"provider-only", `{"provider":"a"}`, "a/test-model", nil},
		{"model-only", `{"model":"test-model"}`, "a/test-model", nil},
		{"matching-pair", `{"provider":"a","model":"test-model"}`, "a/test-model", nil},
		{"changed-provider", `{"provider":"b"}`, "", errRerouted},
		{"changed-model", `{"model":"other"}`, "", errRerouted},
		{"invalid-provider", `{"provider":null,"model":"test-model"}`, "", errRerouted},
		{"invalid-model", `{"provider":"a","model":17}`, "", errRerouted},
		{"changed-pair", `{"provider":"b","model":"other"}`, "b/other", errRerouted},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			manager, req := fixture(t, "pi", "pi-final:"+test.fields)
			req.Target.Model = "a/test-model"
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			result, err := manager.Run(ctx, req, func(agent.Progress) {})
			if err != test.wantErr || result.Model != test.actual || (result.NativeVersion == "") != (test.wantErr != nil) {
				t.Errorf("incorrect model or completion: %+v, %v", result, err)
			}
			usage := result.Metrics
			if usage.Requests != 1 || !usage.InputKnown || result.InputTokens != 14 || !usage.OutputKnown || result.OutputTokens != 4 ||
				usage.CacheRead == nil || *usage.CacheRead != 2 || usage.CostUSD == nil || *usage.CostUSD != 0.02 {
				t.Errorf("lost provider usage: %+v", result)
			}
		})
	}
}
