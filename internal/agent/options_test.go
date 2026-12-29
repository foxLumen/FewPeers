package agent

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestTargetRoundTripOptions(t *testing.T) {
	for _, raw := range []string{
		`{"route":"codex","model":"gpt-test","effort":"ultra","serviceTier":"priority"}`,
		`{"route":"deepseek","model":"ds","accountID":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","executor":"codex"}`,
		`{"route":"gemini","model":"gem-test","executor":"antigravity"}`,
		`{"route":"glm","model":"glm-test"}`,
	} {
		var target Target
		if err := json.Unmarshal([]byte(raw), &target); err != nil {
			t.Fatal(err)
		}
		enc, err := json.Marshal(target)
		if err != nil || string(enc) != raw {
			t.Fatalf("did not preserve exact route and options: %s", enc)
		}
	}
	for _, raw := range []string{
		`{"route":"gemini","model":"a","executor":"codex"}`,
		`{"route":"codex","model":"a","executor":"antigravity"}`,
		`{"route":"pi","model":"a","serviceTier":"priority"}`,
		`{"route":"codex","model":"a","effort":"x y"}`,
		`{"route":"codex","model":"a","serviceTier":null}`,
		`{"route":"codex","model":"a","effort":"` + strings.Repeat("x", 70) + `"}`,
	} {
		var target Target
		if json.Unmarshal([]byte(raw), &target) == nil {
			t.Fatal("unsafe option accepted", raw)
		}
	}
}
