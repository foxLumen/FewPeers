package workbench

import (
	"bytes"
	"encoding/json"
	"testing"

	"fewpeers/internal/agent"
)

func TestCorruptAccountCannotBecomeLegacy(t *testing.T) {
	st := freshState()
	st.Default = &agent.Target{Route: "glm", Model: "model"}
	raw, _ := json.Marshal(st)
	if !decodeDisk(raw, &State{}) {
		t.Fatal("legacy rejected")
	}
	for _, field := range []string{`"accountID":null`, `"accountID":""`, `"account":true`, `"accountID":42`} {
		changed := bytes.Replace(raw, []byte(`"model":"model"`), []byte(`"model":"model",`+field), 1)
		if decodeDisk(changed, &State{}) {
			t.Errorf("invalid field accepted: %s", field)
		}
	}
}

func TestAvoidDuplicatingUnboundLogin(t *testing.T) {
	legacy := agent.Target{Route: "codex", Model: "aaa"}
	bound := legacy
	bound.AccountID = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	other := agent.Target{Route: "antigravity"}
	for _, s := range []Send{
		{Prompt: "test", Targets: []agent.Target{legacy, bound}},
		{Prompt: "test", Targets: []agent.Target{bound, other}, Review: &ReviewPlan{Target: legacy}},
	} {
		if checkSend(s) == nil {
			t.Error("duplicate login permitted")
		}
	}
}
