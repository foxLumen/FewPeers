package workbench

import (
	"context"
	"strings"
	"testing"

	"fewpeers/internal/agent"
)

func TestOldCheckpointCannotQueueNativeFollowup(t *testing.T) {
	for _, target := range []agent.Target{historyCodex, {Route: "pi"}, {Route: "antigravity", LoginID: historyLogin}} {
		t.Run(target.Route, func(t *testing.T) {
			store := mustOpen(t, t.TempDir())
			project := store.State().Projects[0].ID
			version := "old-leaf"
			if target.Route == "antigravity" {
				version = strings.Repeat("a", 64)
			}
			if err := store.change(func(st *State) error {
				st.Chats = []Chat{{ID: "chat", Title: "可读的历史", ProjectID: project, Origin: &agent.Session{
					NativeID: "native-thread", Target: target, Version: version, Title: "原会话",
				}, Turns: []Turn{}}}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			before := store.State().Revision
			calls := 0
			svc := NewService(store, runFunc(func(context.Context, agent.Request, func(agent.Progress)) (agent.Result, error) {
				calls++
				return agent.Result{}, nil
			}), nil)
			_, err := svc.Start(t.Context(), Send{ProjectID: project, ChatID: "chat", Prompt: "继续", Targets: []agent.Target{target}})
			svc.Wait()
			if err == nil || !strings.Contains(err.Error(), "引用") || calls != 0 || store.State().Revision != before {
				t.Fatalf("old checkpoint queued a native followup: %v, calls=%d", err, calls)
			}
		})
	}
}
