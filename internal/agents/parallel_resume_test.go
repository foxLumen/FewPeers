package agents

import (
	"context"
	"crypto/sha256"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fewpeers/internal/agent"
)

func TestParallelResumeKeepsOriginalSession(t *testing.T) {
	for _, test := range []struct{ route, prior, next, actual string }{
		{"codex", "v2", "v3", "test-model"},
		{"pi", "step-1", "step-2", "a/test-model"},
	} {
		t.Run(test.route, func(t *testing.T) {
			t.Parallel()
			manager, req := fixture(t, test.route, "resume")
			req.Parallel, req.Permission = true, "full"
			req.NativeID, req.Target.Model = "session-test", test.actual
			if test.route == "pi" {
				path := fixturePiPath(manager.home, req.Folder, req.NativeID)
				if err := writePiSession(path, req.Folder, req.NativeID, test.prior); err != nil {
					t.Fatal(err)
				}
				req.NativeVersion = piFixtureVersion(t, manager, req)
			} else {
				req.NativeVersion = codexFixtureVersion(t, fixtureCodexTurns(test.prior))
			}
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			var text strings.Builder
			result, err := manager.Run(ctx, req, func(p agent.Progress) { text.WriteString(p.Delta) })
			if err != nil || result.NativeID != req.NativeID || result.NativeVersion == test.next || agent.NativeCheckpointID(result.NativeVersion) != test.next ||
				result.Model != test.actual || text.String() != "流式回答" {
				t.Fatalf("lost original thread or model: %+v, %v", result, err)
			}
		})
	}
}

func TestParallelCodexResumeStopsBeforePrompt(t *testing.T) {
	for _, mode := range []string{"busy", "stale", "review", "foreign-history", "can-write", "network", "provider", "unidentified"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			manager, req := fixture(t, "codex", mode)
			req.NativeID, req.Parallel = "session-test", true
			req.NativeVersion = codexFixtureVersion(t, fixtureCodexTurns("v1"))
			switch mode {
			case "review":
				req.Review = true
			case "stale":
				req.NativeVersion = codexFixtureVersion(t, fixtureCodexTurns("old"))
			case "foreign-history":
				req.Messages = append([]agent.Message{{Role: "assistant", Content: "other candidate"}}, req.Messages...)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			if _, err := manager.Run(ctx, req, func(agent.Progress) {}); err == nil || ctx.Err() != nil {
				t.Fatalf("unsafe parallel continuation: %v", err)
			}
			assertNoPrompt(t, req)
		})
	}
}

func TestPiResumeNeedsUniqueMatchingHistory(t *testing.T) {
	for _, mode := range []string{
		"stale", "no-version", "wrong-model", "wrong-provider", "duplicate", "wrong-cwd", "review", "foreign-history",
		"changed-session", "changed-path", "changed-provider", "changed-file", "changed",
	} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			manager, req := fixture(t, "pi", mode)
			req.NativeID, req.Target.Model = "session-test", "a/test-model"
			path := fixturePiPath(manager.home, req.Folder, req.NativeID)
			if err := writePiSession(path, req.Folder, req.NativeID, "step-1"); err != nil {
				t.Fatal(err)
			}
			req.NativeVersion = piFixtureVersion(t, manager, req)
			want := errResume
			switch mode {
			case "stale":
				req.NativeVersion, want = agent.NativeCheckpoint("step-0", sha256.Sum256(nil)), errConflict
			case "no-version":
				req.NativeVersion = ""
			case "wrong-model":
				req.Target.Model, want = "other", errProvider
			case "wrong-provider":
				req.Target.Model, want = "b/test-model", errProvider
			case "wrong-cwd":
				if err := writePiSession(path, manager.home, req.NativeID, "step-1"); err != nil {
					t.Fatal(err)
				}
			case "review":
				req.Review = true
			case "foreign-history":
				req.Parallel = true
				req.Messages[0].Role = "assistant"
			case "duplicate":
				if err := writePiSession(filepath.Join(filepath.Dir(path), "other_session-test.jsonl"), req.Folder, req.NativeID, "step-1"); err != nil {
					t.Fatal(err)
				}
			case "changed-provider":
				want = errModel
			case "changed", "changed-file":
				want = errConflict
			}
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			if _, err := manager.Run(ctx, req, func(agent.Progress) {}); err != want {
				t.Fatalf("got %v, want %v", err, want)
			}
			assertNoPrompt(t, req)
		})
	}
}
