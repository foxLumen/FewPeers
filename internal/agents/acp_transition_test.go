package agents

import (
	"bufio"
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"fewpeers/internal/agent"
)

type acpWire struct{ bytes.Buffer }

func (w *acpWire) Close() error { return nil }

func TestACPAcknowledgementPreservesEachSetting(t *testing.T) {
	mode := func(value string) object {
		return object{"currentModeId": value, "availableModes": []object{{"id": "ask"}}}
	}
	setting := func(name, value string) object { return object{"id": name, "category": name, "currentValue": value} }
	config := func(opts ...object) object { return object{"configOptions": opts} }
	event := func(id, kind string, state object) object {
		state["sessionUpdate"] = kind
		return object{"method": "session/update", "params": object{"sessionId": id, "update": state}}
	}
	result := func(id int, state object) object { return object{"id": id, "result": state} }
	selectModel := func() object {
		return object{"sessionId": "s", "modes": mode("ask"), "configOptions": []object{setting("model", "basic")}}
	}
	selectMode := func() object {
		return object{"sessionId": "s", "modes": mode("edit"), "models": object{"currentModelId": "selected"}}
	}
	changed := func() object { return event("s", "current_model_update", object{"currentModelId": "other"}) }
	edited := func() object { return event("s", "current_mode_update", mode("edit")) }
	ok := func() object { return config(setting("model", "selected")) }
	for _, tc := range []struct {
		name    string
		open    object
		updates []object
		ack     object
		effort  string
		pass    bool
	}{
		{"mode before model reply", selectModel(), []object{edited()}, ok(), "", false},
		{"first notification cannot be lost", selectModel(), []object{edited(), event("s", "config_option_update", ok())}, object{}, "", false},
		{"other model before mode reply", selectMode(), []object{changed()}, mode("ask"), "", false},
		{"mode reply contains different model", selectMode(), nil, object{"modes": mode("ask"), "models": object{"currentModelId": "other"}}, "", false},
		{"conflicting model acknowledgement", selectModel(), []object{changed()}, ok(), "", false},
		{"conflicting mode in config array", selectModel(), nil, config(setting("model", "selected"), setting("mode", "ask"), setting("mode", "edit")), "", false},
		{"conflicting model representations", selectModel(), nil, object{"currentModelId": "other", "configOptions": []object{setting("model", "selected")}}, "", false},
		{"earlier effort changed by mode", object{"sessionId": "s", "modes": mode("edit"), "configOptions": []object{setting("model", "selected"), setting("thought_level", "high")}}, []object{event("s", "config_option_update", config(setting("thought_level", "low")))}, mode("ask"), "high", false},
		{"mode only acknowledgement", selectMode(), nil, mode("ask"), "", true},
		{"different session ignored", selectModel(), []object{event("elsewhere", "current_mode_update", mode("edit"))}, ok(), "", true},
		{"previous effort echoed before transition", object{"sessionId": "s", "modes": mode("ask"), "configOptions": []object{setting("model", "selected"), setting("thought_level", "low")}}, []object{event("s", "config_option_update", config(setting("model", "selected"), setting("thought_level", "low")))}, config(setting("model", "selected"), setting("thought_level", "high")), "high", true},
		{"unexpected intermediate effort", object{"sessionId": "s", "modes": mode("ask"), "configOptions": []object{setting("model", "selected"), setting("thought_level", "low")}}, []object{event("s", "config_option_update", config(setting("model", "selected"), setting("thought_level", "medium")))}, config(setting("model", "selected"), setting("thought_level", "high")), "high", false},
		{"effort changed back", object{"sessionId": "s", "modes": mode("ask"), "configOptions": []object{setting("model", "selected"), setting("thought_level", "low")}}, []object{event("s", "config_option_update", config(setting("model", "selected"), setting("thought_level", "high"))), event("s", "config_option_update", config(setting("thought_level", "low")))}, config(setting("model", "selected"), setting("thought_level", "high")), "high", false},
		{"split option acknowledgements", selectModel(), []object{event("s", "config_option_update", ok())}, config(setting("thought_level", "high")), "high", true},
		{"model update followed by empty ack", selectModel(), []object{event("s", "current_model_update", object{"currentModelId": "selected"})}, object{}, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var incoming bytes.Buffer
			encoder := json.NewEncoder(&incoming)
			_ = encoder.Encode(result(1, tc.open))
			for _, v := range tc.updates {
				_ = encoder.Encode(v)
			}
			_ = encoder.Encode(result(2, tc.ack))
			_ = encoder.Encode(result(3, object{"stopReason": "end_turn"}))
			outgoing := &acpWire{}
			identity := loginIdentity{id: "expected"}
			p := peerProcess{ctx: t.Context(), in: outgoing, out: bufio.NewScanner(&incoming), login: identity, recheck: func() (loginIdentity, error) { return identity, nil }}
			q := agent.Request{Target: agent.Target{Route: "antigravity", Model: "selected", Effort: tc.effort}, Review: true, Messages: []agent.Message{{Role: "user", Content: "核算活动开支"}}}
			confirmed, err := p.runACP(q, func(agent.Progress) {})
			sent := strings.Contains(outgoing.String(), "session/prompt")
			if tc.pass {
				if err != nil || !sent || confirmed.Model != "selected" {
					t.Fatalf("valid selection not confirmed: sent=%v result=%v error=%v", sent, confirmed.Model, err)
				}
			} else if err == nil || sent || strings.Contains(outgoing.String(), "核算活动开支") {
				t.Fatalf("unsafe acknowledgement: sent=%v error=%v", sent, err)
			}
		})
	}
}

func TestACPOpenHandshake(t *testing.T) {
	for _, resume := range []bool{false, true} {
		for _, tc := range []struct {
			name, origin, mode, combined string
			pass                         bool
		}{
			{"combined", "s", "plan", "selected-high", true},
			{"contradiction", "s", "plan", "selected-low", false},
			{"changed-before-open", "s", "edit", "selected", false},
			{"other-session", "x", "edit", "selected", true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				var incoming bytes.Buffer
				encoder := json.NewEncoder(&incoming)
				notify := func(session, kind string, data object) {
					data["sessionUpdate"] = kind
					_ = encoder.Encode(object{"method": "session/update", "params": object{"sessionId": session, "update": data}})
				}
				i := 0
				reply := func(data object) {
					i++
					_ = encoder.Encode(object{"id": i, "result": data})
				}
				q := agent.Request{Folder: t.TempDir(), Target: agent.Target{Route: "antigravity", Model: "selected", Effort: "high"}, Review: true, Messages: []agent.Message{{Role: "user", Content: "新问题"}}}
				if resume {
					q.NativeID = "s"
					reply(object{"sessions": []object{{"sessionId": "s", "cwd": q.Folder}}})
					for _, kind := range []string{"user_message_chunk", "agent_message_chunk"} {
						notify("s", kind, object{"content": object{"type": "text", "text": "history"}})
						q.NativeVersion = advance(q.NativeVersion, kind, "history")
					}
					q.NativeVersion = (acpSelection{model: "selected", effort: "high", level: "high"}).checkpoint(q.NativeVersion)
				}
				notify(tc.origin, "current_mode_update", object{"currentModeId": tc.mode})
				reply(object{"sessionId": "s", "models": object{"currentModelId": tc.combined}, "configOptions": []object{{"id": "model", "currentValue": "selected"}, {"id": "thought_level", "currentValue": "high"}}})
				reply(object{"stopReason": "end_turn"})
				out := &acpWire{}
				login := loginIdentity{id: "test"}
				p := peerProcess{ctx: t.Context(), in: out, out: bufio.NewScanner(&incoming), canList: true, canLoad: true, login: login, recheck: func() (loginIdentity, error) { return login, nil }}
				result, err := p.runACP(q, func(agent.Progress) {})
				sent := strings.Contains(out.String(), "session/prompt")
				if tc.pass != sent || tc.pass != (err == nil) || tc.pass && result.Model != "selected" {
					t.Fatalf("resume=%t pass=%t sent=%t error=%v", resume, tc.pass, sent, err)
				}
			})
		}
	}
}

func TestACPDoesNotInferModelCallsFromExecutorStatus(t *testing.T) {
	for _, tc := range []struct {
		name  string
		usage object
	}{
		{"cancelled", nil}, {"refusal", object{}}, {"end_turn", object{"totalTokens": "unknown"}},
		{"cancelled", object{"inputTokens": 9}}, {"end_turn", object{"inputTokens": 9, "outputTokens": 12}},
		{"end_turn", object{"inputTokens": 0, "outputTokens": 0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var incoming bytes.Buffer
			encoder := json.NewEncoder(&incoming)
			_ = encoder.Encode(object{"id": 1, "result": object{"sessionId": "s", "currentModelId": "selected"}})
			_ = encoder.Encode(object{"id": 2, "result": object{"stopReason": tc.name, "usage": tc.usage}})
			out := &acpWire{}
			login := loginIdentity{id: "test"}
			p := peerProcess{ctx: t.Context(), in: out, out: bufio.NewScanner(&incoming), login: login, recheck: func() (loginIdentity, error) { return login, nil }}
			q := agent.Request{Target: agent.Target{Route: "antigravity", Model: "selected"}, Permission: "readonly", Messages: []agent.Message{{Role: "user", Content: "商品说明"}}}
			result, err := p.runACP(q, func(agent.Progress) {})
			input, inputKnown := tc.usage["inputTokens"].(int)
			output, outputKnown := tc.usage["outputTokens"].(int)
			if !strings.Contains(out.String(), "session/prompt") || (tc.name == "end_turn") != (err == nil) ||
				result.Metrics.RequestsKnown || result.Metrics.Requests != 0 ||
				result.InputTokens != input || result.Metrics.InputKnown != inputKnown ||
				result.OutputTokens != output || result.Metrics.OutputKnown != outputKnown {
				t.Fatalf("status=%v result=%+v", err, result)
			}
		})
	}
}

func TestACPLoadRequiresObjectAfterEarlyEvent(t *testing.T) {
	for _, tc := range []struct {
		name  string
		value any
		valid bool
	}{
		{"object", object{}, true}, {"nil", nil, false}, {"array", []string{"ignored"}, false}, {"text", "ok", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var incoming bytes.Buffer
			enc := json.NewEncoder(&incoming)
			_ = enc.Encode(object{"method": "session/update", "params": object{"sessionId": "s", "update": object{"sessionUpdate": "current_mode_update", "currentModeId": "plan"}}})
			_ = enc.Encode(object{"id": 1, "result": tc.value})
			out := &acpWire{}
			p := peerProcess{ctx: t.Context(), in: out, out: bufio.NewScanner(&incoming), canLoad: true}
			id, state, err := p.openACP("s", t.TempDir(), nil)
			if tc.valid {
				if err != nil || id != "s" || state["currentModeId"] != "plan" {
					t.Fatal("valid state dropped", state, err)
				}
			} else if err != errProtocol || state != nil || id != "" {
				t.Fatal("non-object result accepted", state, err)
			}
		})
	}
}
