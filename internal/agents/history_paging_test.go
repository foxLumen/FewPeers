package agents

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"fewpeers/internal/agent"
)

const (
	pagedACPFixtureID     = "example-80"
	pagedACPFixtureAnswer = "第二页已有回答"
)

func TestHistoryReadsPastFirstPageAndDeduplicates(t *testing.T) {
	for _, route := range []string{"codex", "antigravity", "pi"} {
		t.Run(route, func(t *testing.T) {
			t.Parallel()
			manager, req := fixture(t, route, "history-pages")
			if route == "pi" {
				for i := 0; i < 81; i++ {
					id := fmt.Sprintf("example-%d", i)
					if err := writePiSession(fixturePiPath(manager.home, req.Folder, id), req.Folder, id, "step"); err != nil {
						t.Fatal(err)
					}
				}
			}
			items, limited, err := manager.List(t.Context(), route, req.Folder)
			if err != nil || limited || len(items) != 81 {
				t.Fatalf("expected 81, got %d (%v)", len(items), err)
			}
			if route != "pi" && (items[80].Title != "example-80" || items[80].Target.LoginID == "") {
				t.Fatal("missing older title or identity")
			}
			assertNoPrompt(t, req)
		})
	}
}

func TestHistoryReportsTruncationOnRepeatedCursor(t *testing.T) {
	for _, route := range []string{"codex", "antigravity"} {
		t.Run(route, func(t *testing.T) {
			manager, req := fixture(t, route, "history-pages-cycle")
			items, limited, err := manager.List(t.Context(), route, req.Folder)
			if err != nil || !limited || len(items) != 81 {
				t.Fatalf("unexpected partial page: %d %v %v", len(items), limited, err)
			}
			assertNoPrompt(t, req)
		})
	}
}

func pagedACPFixtureVersion() string {
	prior := advance("", "user_message_chunk", "问题")
	prior = advance(prior, "agent_message_chunk", pagedACPFixtureAnswer)
	return (acpSelection{model: "test-model"}).checkpoint(prior)
}

func TestACPSecondPagePreviewAndResume(t *testing.T) {
	manager, req := fixture(t, "antigravity", "history-pages")
	items, limited, err := manager.List(t.Context(), req.Target.Route, req.Folder)
	if err != nil || limited || len(items) != 81 || items[80].NativeID != pagedACPFixtureID {
		t.Fatalf("did not find the unique second-page session: count=%d limited=%v err=%v", len(items), limited, err)
	}
	item := items[80]
	req.Target, req.NativeID = item.Target, item.NativeID
	// Seed a valid checkpoint so the resume subtest can run even if preview fails.
	req.Target.Model, req.NativeVersion = "test-model", pagedACPFixtureVersion()
	t.Run("preview", func(t *testing.T) {
		opened, err := manager.Read(t.Context(), item, req.Folder)
		assertNoPrompt(t, req)
		if err != nil || opened.NativeID != item.NativeID || opened.Target != req.Target ||
			opened.Version != req.NativeVersion || len(opened.Messages) != 2 || opened.Messages[1].Content != pagedACPFixtureAnswer {
			t.Fatalf("did not replay the second-page session: %+v, %v", opened, err)
		}
		req.Target, req.NativeVersion = opened.Target, opened.Version
	})
	t.Run("resume", func(t *testing.T) {
		var answer strings.Builder
		result, err := manager.Run(t.Context(), req, func(progress agent.Progress) { answer.WriteString(progress.Delta) })
		if err != nil || result.NativeID != item.NativeID || result.NativeVersion == "" ||
			result.NativeVersion == req.NativeVersion || answer.String() != "流式回答" {
			t.Fatalf("did not continue the second-page session: %s, %+v, %v", answer.String(), result, err)
		}
	})
}

func TestACPSecondPageRejectsUnsafeSession(t *testing.T) {
	for _, tc := range []struct {
		name string
		want error
	}{
		{"wrong-folder", errResume},
		{"busy", errConflict},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manager, req := fixture(t, "antigravity", "history-pages-"+tc.name)
			req.Target.Model = "test-model"
			req.NativeID, req.NativeVersion = pagedACPFixtureID, pagedACPFixtureVersion()
			for _, operation := range []string{"preview", "resume"} {
				t.Run(operation, func(t *testing.T) {
					var err error
					if operation == "preview" {
						_, err = manager.Read(t.Context(), agent.Session{Target: req.Target, NativeID: req.NativeID}, req.Folder)
					} else {
						_, err = manager.Run(t.Context(), req, func(agent.Progress) {})
					}
					if err != tc.want {
						t.Errorf("expected %v after checking the second page, got %v", tc.want, err)
					}
					if err := os.Remove(fixtureFile(req, "history-page-two")); err != nil {
						t.Error("did not request the second page")
					}
					if _, err := os.Stat(fixtureFile(req, "opened")); !os.IsNotExist(err) {
						t.Error("attempted to load an unsafe session")
					}
					assertNoPrompt(t, req)
				})
			}
		})
	}
}

func TestACPHistoryLookupStopsAtPaginationBounds(t *testing.T) {
	for _, tc := range []struct {
		name     string
		pages    int
		repeated bool
	}{
		{"repeated cursor", 2, true},
		{"page limit", 10, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			folder := t.TempDir()
			var replies []object
			for i := 1; i <= tc.pages; i++ {
				cursor := "repeat"
				if !tc.repeated {
					cursor = fmt.Sprintf("page-%d", i+1)
				}
				replies = append(replies, checkpointRPC(i, object{"sessions": []object{}, "nextCursor": cursor}))
			}
			replies = append(replies, checkpointRPC(tc.pages+1, object{"sessions": []object{{"sessionId": pagedACPFixtureID, "cwd": folder}}}))
			peer, sent := checkpointPeer(t, replies...)
			peer.canList, peer.canLoad = true, true
			err := peer.checkACPFolder(pagedACPFixtureID, folder)
			if count := strings.Count(sent.String(), `"method":"session/list"`); err != errResume || count != tc.pages {
				t.Fatalf("expected to stop after %d requests, got %d requests and %v", tc.pages, count, err)
			}
		})
	}
}

func TestPiHistoryReportsUnreadableOversizedSessions(t *testing.T) {
	manager, req := fixture(t, "pi", "")
	name := fixturePiPath(manager.home, req.Folder, "example")
	if err := writePiSession(name, req.Folder, "example", "step"); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(name, maxPiSessionBytes+1); err != nil {
		t.Fatal(err)
	}
	items, limited, err := manager.List(t.Context(), "pi", req.Folder)
	if err != nil || !limited || len(items) != 0 {
		t.Fatalf("missing limit: %d %v %v", len(items), limited, err)
	}
}
