package agents

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fewpeers/internal/agent"
)

func TestCodexScopedWrites(t *testing.T) {
	for _, tc := range []struct {
		mode, permission                 string
		review, parallel, allow, success bool
		approvals                        int
	}{
		{"tool-write", "auto", false, false, false, true, 0},
		{"tool-write", "ask", false, false, true, true, 1},
		{"tool-write", "ask", false, false, false, false, 1},
		{"tool-write", "smart", false, false, false, true, 0},
		{"tool-write", "full", false, false, true, true, 1},
		{"tool-write", "readonly", false, false, true, false, 0},
		{"tool-write", "full", true, false, true, false, 0},
		{"tool-write", "auto", false, true, true, false, 0},
		{"tool-foreign", "auto", false, false, true, false, 0},
		{"tool-scope", "auto", false, false, true, false, 0},
		{"tool-malformed", "auto", false, false, true, false, 0},
		{"tool-no-ack", "auto", false, false, true, false, 0},
	} {
		t.Run(tc.mode+"-"+tc.permission, func(t *testing.T) {
			t.Parallel()
			manager, req := fixture(t, "codex", tc.mode)
			req.Permission, req.Review, req.Parallel = tc.permission, tc.review, tc.parallel
			approvals := 0
			req.Approve = func(_ context.Context, approval agent.Approval) bool {
				approvals++
				if !strings.Contains(approval.Detail, "out.md") || !strings.Contains(approval.Detail, "fixture-content") {
					t.Error("incomplete approval")
				}
				return tc.allow
			}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			result, err := manager.Run(ctx, req, func(agent.Progress) {})
			if ctx.Err() != nil || (err == nil) != tc.success || approvals != tc.approvals || result.NativeID != "" || result.NativeVersion != "" {
				t.Fatalf("incorrect completion %+v err=%v approvals=%d", result, err, approvals)
			}
			if tc.mode == "tool-no-ack" {
				assertNoPrompt(t, req)
			}
			raw, fileErr := os.ReadFile(filepath.Join(req.Folder, "out.md"))
			if tc.success && (fileErr != nil || string(raw) != "fixture-content") || !tc.success && !os.IsNotExist(fileErr) {
				t.Fatal("incorrect workspace write")
			}
		})
	}
}
