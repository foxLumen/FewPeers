package agents

import (
	"os"
	"reflect"
	"testing"

	"fewpeers/internal/agent"
)

func TestHistoryDiscardsResultsOnLoginChange(t *testing.T) {
	for _, route := range []string{"codex", "antigravity", "grok", "cursor"} {
		t.Run(route, func(t *testing.T) {
			t.Parallel()
			m, q := fixture(t, route, "")
			list, _, err := m.List(t.Context(), route, q.Folder)
			if err != nil || len(list) != 1 || list[0].Target.LoginID == "" {
				t.Fatal("stable list did not pin the login", err)
			}
			preview, err := m.Read(t.Context(), list[0], q.Folder)
			expected := list[0].Target
			// The detailed session read identifies the current model.
			expected.Model = "test-model"
			if err != nil || preview.Target != expected || len(preview.Messages) == 0 {
				t.Fatal("stable preview lost the login or messages", err)
			}
			setMode := func(mode string) {
				t.Helper()
				if err := os.WriteFile(fixtureFile(q, "case"), []byte(mode), 0600); err != nil {
					t.Fatal(err)
				}
			}
			// The fixture changes Codex workspace under the same user, or
			// switches the ACP login after the first identity check.
			setMode("switch-after-start")
			if got, _, err := m.List(t.Context(), route, q.Folder); err != errAccount || len(got) != 0 {
				t.Error("listed another login's titles", err)
			}
			for _, mode := range []string{"switch-after-start", "other"} {
				setMode(mode)
				if got, err := m.Read(t.Context(), preview, q.Folder); err != errAccount || !reflect.DeepEqual(got, agent.Session{}) {
					t.Errorf("%s: read returned a new or cached preview despite a login change: %v", mode, err)
				}
			}
			assertNoPrompt(t, q)
		})
	}
}
