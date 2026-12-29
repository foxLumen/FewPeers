package agents

import (
	"encoding/json"
	"testing"
	"time"

	"fewpeers/internal/agent"
)

func TestCursorCombinedCurrentAndDefault(t *testing.T) {
	// Some Cursor versions mark a model with both flags, or omit a
	// display name entirely. Keep exactly the public IDs from that output.
	items := parseCLIModels("cursor", "Available models\nother - Other\n"+
		"model-basic - Model Basic (current, default)\nmodel-basic-fast - Model Basic Fast\n"+
		"no-title (default)\n\nTip: use --model <id> to switch.\n")
	if len(items) != 3 || items[0].Default || !items[1].Default || items[1].Name != "Model Basic" ||
		items[1].FastTier != "fast" || items[2].ID != "no-title" || items[2].Name != "no-title" {
		t.Fatalf("lost model or explicit current marker: %+v", items)
	}
}

func TestFewPeersNativeCatalog(t *testing.T) {
	for _, route := range []string{"codex", "antigravity"} {
		t.Run(route, func(t *testing.T) {
			manager, req := fixture(t, route, "catalog")
			req.Target.Executor = "fewpeers"
			got, err := manager.Catalog(t.Context(), req.Target, req.Folder)
			if err != nil || len(got.Models) != 2 || got.Models[0].ID != "test-model" {
				t.Fatalf("FewPeers must use the installed account's actual catalog: %+v %v", got, err)
			}
			req.Target.AccountID = "11111111111111111111111111111111"
			if got, err := manager.Catalog(t.Context(), req.Target, req.Folder); err != errAccount || len(got.Models) != 0 {
				t.Fatalf("wrong binding yielded a catalog: %+v %v", got, err)
			}
			// Probe files are owned by the channel's CLI profile.
			req.Target.Executor = ""
			assertNoPrompt(t, req)
		})
	}
	manager, req := fixture(t, "cursor", "catalog")
	for _, route := range []string{"cursor", "pi", "deepseek"} {
		if _, err := manager.Catalog(t.Context(), agent.Target{Route: route, Executor: "fewpeers"}, req.Folder); err == nil {
			t.Errorf("unexpected FewPeers route %q", route)
		}
	}
	assertNoPrompt(t, req)
}

func TestCursorCurrentFastListedOnlyOnce(t *testing.T) {
	models := parseCLIModels("cursor", "x - Demo\nx-fast - Demo Fast (current)")
	if len(models) != 2 || models[0].FastTier != "" || !models[1].Default || models[1].ID != "x-fast" {
		t.Fatalf("duplicate speed control for current literal: %+v", models)
	}
}

func TestCursorLegacyFastSelection(t *testing.T) {
	// The old CLI preserves the current fast model verbatim. A saved
	// account or retry can still carry that ID after the ACP upgrade.
	old := parseCLIModels("cursor", "x - Demo\nx-fast - Demo Fast (current)")
	raw := object{"value": "x", "name": "Demo", "configOptions": cursorParams("high", "false")}
	data, err := json.Marshal(raw)
	if err != nil || json.Unmarshal(data, &raw) != nil {
		t.Fatal("invalid fixture")
	}
	base, ok := parseCursorModel(raw)
	if !ok {
		t.Fatal("parameterized catalog rejected")
	}
	literal := cursorModel{info: old[1]}
	basic := cursorModel{info: old[0]}
	withOptions := base
	withOptions.info.ID = "default"
	models := []cursorModel{base}
	both := []cursorModel{base, literal}
	for _, tc := range []struct {
		name                   string
		menu                   []cursorModel
		id, effort, tier, want string
	}{
		{"old current", models, old[1].ID, "", "", "x[context=256k,reasoning_effort=high,fast=true]"},
		{"saved effort", models, old[1].ID, "low", "", "x[context=256k,reasoning_effort=low,fast=true]"},
		{"explicit control", models, "x", "low", "fast", "x[context=256k,reasoning_effort=low,fast=true]"},
		{"standard", models, "x", "low", "", "x[context=256k,reasoning_effort=low,fast=false]"},
		{"literal first", both, old[1].ID, "", "", "x-fast"},
		{"literal disallows effort", both, old[1].ID, "low", "", ""},
		{"no speed option", []cursorModel{basic}, old[1].ID, "", "", ""},
		{"unknown level", models, old[1].ID, "max", "", ""},
		{"unverified suffix", models, "x-low-fast", "", "", ""},
		{"extra tier", models, old[1].ID, "", "fast", ""},
		{"conflicting tier", models, old[1].ID, "", "priority", ""},
		{"default with controls", []cursorModel{withOptions}, "default-fast", "low", "", "default[context=256k,reasoning_effort=low,fast=true]"},
		{"plain default", []cursorModel{{info: modelInfo("default", "Auto")}}, "default", "", "", "auto"},
		{"auto literal", []cursorModel{{info: modelInfo("default", "Auto")}, {info: modelInfo("auto", "Old")}}, "auto", "", "", "auto"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := &Manager{cursor: cursorMenu{at: time.Now(), models: tc.menu}}
			target := agent.Target{Route: "cursor", Model: tc.id, Effort: tc.effort, ServiceTier: tc.tier}
			choice, err := m.cursorSelection(t.Context(), "", "", target)
			if tc.want == "" {
				if err != errModel || choice != nil {
					t.Fatalf("unsupported target accepted: %+v, %v", choice, err)
				}
				return
			}
			if err != nil || choice == nil || choice.argument != tc.want || tc.id == "auto" && choice.id != "auto" {
				t.Fatalf("wanted %s, got %+v, %v", tc.want, choice, err)
			}
			if tc.name == "old current" {
				state := object{"currentModelId": "x", "configOptions": raw["configOptions"]}
				if choice.verify(state, true) == nil {
					t.Fatal("accepted standard speed in place of fast")
				}
				acpOption(state, "fast")["currentValue"] = "true"
				if err := choice.verify(state, true); err != nil {
					t.Fatal("rejected a complete fast acknowledgement", err)
				}
				state["currentModeId"] = "edit"
				if _, err := (&peerProcess{cursor: choice}).selectACP("s", state, target); err != errAccess {
					t.Fatal("accepted a writable mode")
				}
			}
		})
	}
}
