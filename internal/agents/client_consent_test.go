package agents

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"fewpeers/internal/agent"
)

// Capture the public *shapes* of the installed clients. Never include an
// account, real conversation or credential when validating a billable route.
func TestNativeClientConsent(t *testing.T) {
	for _, route := range []string{"cursor", "grok"} {
		for _, step := range []string{"allow", "refuse", "switch", "exhaust", "cancel", "missing"} {
			t.Run(route+"-"+step, func(t *testing.T) {
				t.Parallel()
				m, q := fixture(t, route, "client")
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				c, err := m.Catalog(ctx, q.Target, q.Folder)
				if err != nil || c.BillingNotice == "" || !strings.Contains(c.BillingNotice, "确认") {
					t.Fatalf("no accurate consent guidance: %v %q", err, c.BillingNotice)
				}
				calls := 0
				if route == "cursor" {
					if len(c.Models) != 2 || c.Models[0].ID != "default" || c.Models[1].ID != "grok-4.7" || c.Models[1].FastTier != "fast" || c.Models[1].DefaultEffort != "high" {
						t.Fatal("missing native parameters")
					}
					q.Target.Model = "grok-4.7"
					q.Target.Effort = "low"
				} else {
					q.Target.Model = "test-model"
				}
				if step != "missing" {
					q.Approve = func(_ context.Context, a agent.Approval) bool {
						calls++
						if !strings.Contains(a.Detail, "额外") || !strings.Contains(a.Detail, q.Target.Model) || !strings.Contains(a.Detail, q.Folder) || strings.Contains(a.Detail, "原材料") {
							t.Errorf("unclear confirmation: %s", a.Detail)
						}
						if step == "switch" || step == "exhaust" {
							mode := "other"
							if step == "exhaust" {
								mode = "billing-limit"
							}
							if err := os.WriteFile(fixtureFile(q, "case"), []byte(mode), 0600); err != nil {
								t.Fatal(err)
							}
						}
						if step == "cancel" {
							cancel()
						}
						return step != "refuse"
					}
				}
				result, err := m.Run(ctx, q, func(agent.Progress) {})
				if step == "allow" {
					if route == "cursor" && (result.NativeID != "" || result.NativeVersion != "") {
						t.Fatal("temporary Cursor profile cannot seed a durable resume")
					}
					if err != nil || result.Model != q.Target.Model || calls != 1 {
						t.Fatalf("approved request failed %d %s %v", calls, result.Model, err)
					}
				} else {
					if err == nil || step != "missing" && calls != 1 {
						t.Fatalf("unexpected approval count %d or error %v", calls, err)
					}
					assertNoPrompt(t, q)
				}
			})
		}
	}
}
func TestCursorResumePreservesProfile(t *testing.T) {
	t.Parallel()
	m, q := fixture(t, "cursor", "profile-resume")
	items, _, err := m.List(t.Context(), "cursor", q.Folder)
	if err != nil || len(items) != 1 {
		t.Fatalf("expected one local session: %v", err)
	}
	preview, err := m.Read(t.Context(), items[0], q.Folder)
	if err != nil || len(preview.Messages) != 2 || preview.Version == "" {
		t.Fatalf("preview lost the original profile: %v", err)
	}
	q.NativeID, q.NativeVersion, q.Target = preview.NativeID, preview.Version, preview.Target
	calls := 0
	q.Approve = func(_ context.Context, a agent.Approval) bool {
		calls++
		return a.Kind == "clientBilling" && strings.Contains(a.Detail, q.Folder) && strings.Contains(a.Detail, q.Target.Model)
	}
	out, err := m.Run(t.Context(), q, func(agent.Progress) {})
	if err != nil || calls != 1 || out.NativeID != q.NativeID || out.NativeVersion == "" || out.NativeVersion == q.NativeVersion {
		t.Fatalf("could not continue same profile after confirmation: confirmations=%d error=%v", calls, err)
	}
}

func TestCappedOrIncompleteStillBlocks(t *testing.T) {
	for _, mode := range []string{"billing-limit", "billing-capped", "billing-broken", "billing-missing", "billing-partial", "billing-known-enabled", "billing-invalid-percent"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			m, q := fixture(t, "grok", mode)
			q.Approve = func(context.Context, agent.Approval) bool {
				t.Error("offered approval with unavailable or unsafe subscription")
				return true
			}
			if _, err := m.Run(t.Context(), q, func(agent.Progress) {}); err == nil {
				t.Fatal("failed to enforce billing guard")
			}
			assertNoPrompt(t, q)
		})
	}
}

func cursorParams(level, fast string) []object {
	selectOption := func(id, category, value string, values ...string) object {
		var options []object
		for _, value := range values {
			options = append(options, object{"value": value, "name": value})
		}
		return object{"type": "select", "id": id, "category": category, "currentValue": value, "options": options}
	}
	return []object{
		selectOption("context", "model_config", "256k", "256k", "500k"),
		selectOption("reasoning_effort", "thought_level", level, "low", "high"),
		selectOption("fast", "model_config", fast, "false", "true"),
	}
}

func TestCursorDualThoughtControls(t *testing.T) {
	controls := append([]object{{"id": "thinking", "category": "thought_level", "type": "select", "currentValue": "true", "options": []object{{"value": "false"}, {"value": "true"}}}}, cursorParams("high", "true")...)
	rows := object{"value": "chat-1", "name": "Chat 1", "configOptions": controls}
	// Mirror JSON decoding (slices of interfaces rather than slices of maps).
	raw, _ := json.Marshal(rows)
	json.Unmarshal(raw, &rows)
	model, ok := parseCursorModel(rows)
	if !ok || !slices.Equal(model.info.Efforts, []string{"off", "low", "high"}) || model.info.DefaultEffort != "high" {
		t.Fatalf("two distinct controls collapsed incorrectly: %+v", model)
	}
	choice, err := model.choice(agent.Target{Route: "cursor", Model: "chat-1", Effort: "low", ServiceTier: "fast"})
	if err != nil || choice.argument != "chat-1[thinking=true,context=256k,reasoning_effort=low,fast=true]" {
		t.Fatal(choice, err)
	}
	opts := arr(rows["configOptions"])
	obj(opts[2])["currentValue"] = "low"
	state := object{"currentModelId": "chat-1", "configOptions": opts}
	var confirm acpConfirmation
	if err := confirm.add(state); err != nil {
		t.Fatal("incompatible acknowledgement", err)
	}
	if err := choice.verify(state, true); err != nil {
		t.Fatal(err)
	}
	if choice.verify(object{"currentModelId": "chat-1", "configOptions": opts[:3]}, true) == nil {
		t.Fatal("unconfirmed speed allowed")
	}
	obj(opts[3])["currentValue"] = "false"
	if choice.verify(state, false) == nil {
		t.Fatal("unexpected speed change allowed")
	}
	off, err := model.choice(agent.Target{Route: "cursor", Model: "chat-1", Effort: "off"})
	if err != nil || !strings.Contains(off.argument, "thinking=false,") || !strings.Contains(off.argument, "fast=false]") {
		t.Fatal(off, err)
	}
	obj(opts[1])["currentValue"] = "256k,fast=true"
	if _, ok := parseCursorModel(rows); ok {
		t.Fatal("untrusted config parameter passed")
	}
}

func TestCursorSingleOffEffortUsesSelectedLevel(t *testing.T) {
	raw := object{}
	if err := json.Unmarshal([]byte(`{"name":"Full 4","value":"full-4","configOptions":[{"type":"select","id":"reasoning_effort","category":"thought_level","currentValue":"high","options":[{"value":"off"},{"value":"high"}]}]}`), &raw); err != nil {
		t.Fatal(err)
	}
	model, ok := parseCursorModel(raw)
	if !ok {
		t.Fatal("valid selection missing")
	}
	choice, err := model.choice(agent.Target{Route: "cursor", Model: "full-4", Effort: "off"})
	if err != nil || choice.argument != "full-4[reasoning_effort=off]" {
		t.Fatalf("unexpected selection %+v %v", choice, err)
	}
	ack := object{"models": object{"currentModelId": "full-4"}, "configOptions": raw["configOptions"]}
	if choice.verify(ack, true) == nil {
		t.Fatal("higher effort accepted")
	}
	obj(arr(ack["configOptions"])[0])["currentValue"] = "off"
	if err := choice.verify(ack, true); err != nil {
		t.Fatal("matched effort rejected", err)
	}
}

func TestCursorRequiresSameIdentityForQuota(t *testing.T) {
	for _, mode := range []string{"missing-billing-login", "different-billing-login"} {
		t.Run(mode, func(t *testing.T) {
			m, q := fixture(t, "cursor", mode)
			login, err := m.checkLogin(t.Context(), "cursor", q.Folder)
			if err != nil || login.email == "" {
				t.Fatal("missing fixture identity", err)
			}
			if state, err := m.subscription(t.Context(), "cursor", q.Folder, login); err != errAccount || state.catalog.Plan != "" {
				t.Fatal("accepted unrelated quota", err, state.catalog.Plan)
			}
			assertNoPrompt(t, q)
		})
	}
}

func TestClientInfoMatchesDesktop(t *testing.T) {
	data, err := os.ReadFile("../../package.json")
	if err != nil {
		t.Fatal(err)
	}
	var manifest struct{ Version string }
	if err := json.Unmarshal(data, &manifest); err != nil || manifest.Version == "" {
		t.Fatal("missing desktop version")
	}
	if info := nativeClientInfo(); info["name"] != "fewpeers" || info["version"] != manifest.Version {
		t.Fatalf("desktop %q but client reports %v", manifest.Version, info)
	}
}
