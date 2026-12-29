package agent

import "testing"

func TestFewPeersUsesExplicitSubscriptionOnly(t *testing.T) {
	for _, route := range []string{"codex", "antigravity", "pi", "cursor", "deepseek", "glm", "gemini", "grok"} {
		selected := Target{Route: route, Executor: "fewpeers", Model: "demo"}
		if (selected.ValidateOptions() == nil) != (route == "codex" || route == "antigravity") {
			t.Errorf("wrong subscription mapping: %s", route)
		}
		e := NewEngine(func(string) string { t.Fatal("must not read API key"); return "" })
		if _, err := e.apiCredential(selected); err == nil {
			t.Fatal("accepted an API fallback")
		}
	}
}
