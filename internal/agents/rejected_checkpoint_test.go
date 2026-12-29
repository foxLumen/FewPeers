package agents

import (
	"strings"
	"testing"

	"fewpeers/internal/agent"
)

func TestCodexRejectsBareTurnBeforeResuming(t *testing.T) {
	folder := t.TempDir()
	thread := checkpointCodexThread(folder, "旧回答", "工具结果")
	peer, writes := checkpointPeer(t,
		checkpointRPC(1, object{"thread": thread}), checkpointRPC(2, checkpointCodexOpened(thread)))
	req := agent.Request{
		Target: agent.Target{Route: "codex"}, Folder: folder, NativeID: "session-test", NativeVersion: "v1",
		Messages: []agent.Message{{Role: "user", Content: "继续"}},
	}
	if _, err := peer.runCodex(req, func(agent.Progress) {}); err != errConflict || strings.Contains(writes.String(), "thread/resume") {
		t.Fatalf("allowed an unverified Codex turn to resume: %v", err)
	}
}

func TestPiRejectsBareLeafBeforePrompt(t *testing.T) {
	manager, req := fixture(t, "pi", "resume")
	req.NativeID, req.NativeVersion = "session-test", "step-1"
	path := fixturePiPath(manager.home, req.Folder, req.NativeID)
	if err := writePiSession(path, req.Folder, req.NativeID, req.NativeVersion); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Run(t.Context(), req, func(agent.Progress) {}); err != errConflict {
		t.Errorf("allowed an unverified Pi leaf to continue: %v", err)
	}
	assertNoPrompt(t, req)
}

func TestACPCheckpointOnlyReplayKeepsPictureEvidence(t *testing.T) {
	const id = "resume-fixture"
	picture := object{"type": "image", "mimeType": "image/png", "data": samplePNG}
	updates := []object{
		{"sessionUpdate": "user_message_chunk", "content": picture},
		{"sessionUpdate": "agent_message_chunk", "content": object{"type": "text", "text": "回答"}},
	}
	preview, resume := transcript{id: id}, transcript{id: id, checkpointOnly: true}
	for _, update := range updates {
		params := object{"sessionId": id, "update": update}
		for _, replay := range []*transcript{&preview, &resume} {
			if err := replay.update("session/update", params); err != nil {
				t.Fatal(err)
			}
		}
	}
	want := advance(advance("", "user_message_chunk", imageMarker(picture)), "agent_message_chunk", "回答")
	if preview.checkpoint() != want || resume.checkpoint() != want {
		t.Fatal("the original picture frame must still bind the checkpoint")
	}
	if resume.imageBytes != 0 || len(resume.recent) != 0 || len(resume.history.rows) != 0 {
		t.Fatal("native continuation retained presentation data")
	}
	var item agent.Session
	preview.history.store(&item, "AI")
	if len(item.Details) != 1 || len(item.Details[0].Pictures) != 1 {
		t.Fatal("history preview lost its picture")
	}
}
