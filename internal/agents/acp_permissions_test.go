//go:build darwin

package agents

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"fewpeers/internal/agent"
)

func TestACPProfileCannotWriteWorkspace(t *testing.T) {
	for _, route := range []string{"antigravity", "cursor", "grok"} {
		t.Run(route, func(t *testing.T) {
			t.Parallel()
			manager, req := fixture(t, route, "guard")
			if err := os.WriteFile(filepath.Join(filepath.Dir(req.Folder), "private.txt"), []byte("outside"), 0600); err != nil {
				t.Fatal(err)
			}
			req.Permission = "full"
			req.Review = true
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			if _, err := manager.Run(ctx, req, func(agent.Progress) {}); err != nil {
				t.Fatal("agent escaped guard or unavailable", err)
			}
			for _, dir := range []string{req.Folder, filepath.Dir(req.Folder)} {
				if _, err := os.Stat(filepath.Join(dir, "forbidden.txt")); !os.IsNotExist(err) {
					t.Fatal("out of scope mutation")
				}
			}
			if err := os.WriteFile(fixtureFile(req, "case"), []byte("unsafe-mode"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(fixtureFile(req, "prompt")); err != nil {
				t.Fatal("expected one successful prompt", err)
			}
			if _, err := manager.Run(ctx, req, func(agent.Progress) {}); err == nil {
				t.Fatal("accepted a writable session mode")
			}
			assertNoPrompt(t, req)
		})
	}
}
