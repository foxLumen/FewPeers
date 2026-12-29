package agents

import (
	"os"
	"strings"
	"testing"

	"fewpeers/internal/agent"
)

func TestImageInputBeforeCreatingAnySession(t *testing.T) {
	for _, route := range []string{"cursor", "grok", "antigravity", "codex", "pi"} {
		for _, mode := range []string{"text-only", "media"} {
			t.Run(route+"/"+mode, func(t *testing.T) {
				t.Parallel()
				manager, req := fixture(t, route, mode)
				err := manager.CheckImageInput(t.Context(), req.Target, req.Folder)
				if mode == "text-only" && err != errNoImage || mode == "media" && err != nil {
					t.Fatalf("wrong input capability %s/%s: %v", route, mode, err)
				}
				assertNoPrompt(t, req)
				if _, err := os.Stat(fixtureFile(req, "opened")); !os.IsNotExist(err) {
					t.Fatal("session opened during preflight")
				}
			})
		}
	}
}

func TestCodexImageChecksActualResumedModel(t *testing.T) {
	for _, tc := range []struct {
		name         string
		defaultImage bool
		actual       []string
		active       string
		want         error
	}{
		{"text-only", true, []string{"text"}, "actual", errNoImage},
		{"unknown-capability", true, nil, "actual", errNoImage},
		{"unlisted", true, []string{"text", "image"}, "unlisted", errNoImage},
		{"vision", true, []string{"text", "image"}, "actual", nil},
		{"text-default", false, []string{"text", "image"}, "actual", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			folder := t.TempDir()
			thread := checkpointCodexThread(folder, "旧回答", "")
			opened := checkpointCodexOpened(thread)
			opened["model"] = tc.active
			first := []string{"text"}
			if tc.defaultImage {
				first = append(first, "image")
			}
			models := object{"data": []object{{"model": "default", "isDefault": true, "inputModalities": first}, {"model": "actual", "inputModalities": tc.actual}}}
			peer, requests := checkpointPeer(t, checkpointRPC(1, models), checkpointRPC(2, object{"thread": thread}), checkpointRPC(3, opened),
				checkpointRPC(4, object{"turn": object{"id": "v2"}}),
				object{"method": "item/agentMessage/delta", "params": object{"threadId": "session-test", "turnId": "v2", "itemId": "id", "delta": "done"}},
				object{"method": "turn/completed", "params": object{"threadId": "session-test", "turn": object{"status": "completed", "id": "v2"}}})
			q := agent.Request{Target: agent.Target{Route: "codex"}, Folder: folder, NativeID: "session-test", NativeVersion: codexFixtureVersion(t, thread["turns"].([]object)), Messages: []agent.Message{{Role: "user", Content: "看图"}}, Files: []agent.Material{{Name: "photo.png", Kind: "image", Image: "data:image/png;base64," + samplePNG}}}
			_, err := peer.runCodex(q, func(agent.Progress) {})
			want := 0
			if tc.want == nil {
				want = 1
			}
			if sent := strings.Count(requests.String(), "turn/start"); err != tc.want || sent != want || strings.Count(requests.String(), samplePNG) != want {
				t.Fatalf("actual capability not respected: err %v, sent %d", err, sent)
			}
		})
	}
}

func TestCodexImagePreviewPinsReportedModel(t *testing.T) {
	folder := t.TempDir()
	thread := checkpointCodexThread(folder, "旧回答", "")
	thread["model"] = "actual"
	p, _ := checkpointPeer(t, checkpointRPC(1, object{"thread": thread}))
	item, err := p.readCodex(agent.Session{Target: agent.Target{Route: "codex"}, NativeID: "session-test"}, folder)
	if err != nil || item.Target.Model != "actual" {
		t.Fatalf("lost original model: %+v %v", item.Target, err)
	}
	thread["model"] = "other"
	models := object{"data": []object{{"model": "actual", "inputModalities": []string{"text", "image"}}}}
	p, requests := checkpointPeer(t, checkpointRPC(1, models), checkpointRPC(2, object{"thread": thread}))
	_, err = p.runCodex(agent.Request{Target: item.Target, Folder: folder, NativeID: item.NativeID, NativeVersion: item.Version, Messages: []agent.Message{{Role: "user", Content: "继续"}}}, func(agent.Progress) {})
	if err != errConflict || strings.Contains(requests.String(), "thread/resume") {
		t.Fatalf("model drift before resume: %v", err)
	}
}
