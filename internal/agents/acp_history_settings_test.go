package agents

import (
	"strings"
	"testing"

	"fewpeers/internal/agent"
)

func TestACPHistoryPinsModelWithoutRewritingIt(t *testing.T) {
	const id = "session-test"
	folder := t.TempDir()
	for _, live := range []struct {
		name, model, effort, fast string
	}{
		{"only-model", "changed", "low", "false"},
		{"only-effort", "expected", "high", "false"},
		{"only-fast", "expected", "low", "true"},
	} {
		t.Run(live.name, func(t *testing.T) {
			peer, _ := pinnedACPFixture(t, folder, id, "expected", "low", "false")
			listed := agent.Session{Target: agent.Target{Route: "cursor"}, NativeID: id, Title: "原会话"}
			preview, err := peer.readACP(listed, folder)
			if err != nil || preview.Target.Model != "expected" || preview.Target.Effort != "low" || preview.Version == "" {
				t.Errorf("preview did not bind the reported model and effort: %v", err)
			}
			peer, _ = pinnedACPFixture(t, folder, id, live.model, live.effort, live.fast)
			opened, err := peer.readACP(preview, folder)
			if err != nil || opened.Version == "" || opened.Version == preview.Version || opened.Target == preview.Target {
				t.Errorf("reopened preview failed to distinguish the changed option: %v", err)
			}
			peer, sent := pinnedACPFixture(t, folder, id, live.model, live.effort, live.fast)
			request := agent.Request{Target: preview.Target, NativeID: id, NativeVersion: preview.Version,
				Folder: folder, Messages: []agent.Message{{Role: "user", Content: "新问题"}}}
			if _, err := peer.runACP(request, func(agent.Progress) {}); err != errConflict ||
				strings.Contains(sent.String(), "session/prompt") || strings.Contains(sent.String(), "session/set_") {
				t.Errorf("changed options were accepted or overwritten: %v, requests=%s", err, sent.String())
			}
		})
	}
}

func TestACPHistoryWithoutVerifiedSelectionCanOnlyBeQuoted(t *testing.T) {
	const id = "session-test"
	folder := t.TempDir()
	for _, tc := range []struct {
		name, route, model, fast string
	}{
		{"missing-model", "grok", "", ""},
		{"missing-advertised-effort", "grok", "expected", ""},
		{"invalid-fast", "cursor", "expected", "unconfirmed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			peer, _ := pinnedACPFixture(t, folder, id, tc.model, "", tc.fast)
			if tc.name == "missing-advertised-effort" {
				peer.modelState = object{"availableModels": []any{object{"modelId": "expected", "_meta": object{"supportsReasoningEffort": true}}}}
			}
			item, err := peer.readACP(agent.Session{Target: agent.Target{Route: tc.route}, NativeID: id, Title: "可引用"}, folder)
			if err != nil || item.Version != "" || len(item.Messages) != 2 || item.Messages[0].Content != "旧问题" {
				t.Fatalf("insufficient model confirmation should keep a quote with no checkpoint: %v, got %v", err, item.Version)
			}
		})
	}
}

func TestCursorResumeRequiresCheckpointBoundToModelAndSpeed(t *testing.T) {
	const id = "session-test"
	folder := t.TempDir()
	transcript := advance(advance("", "user_message_chunk", "旧问题"), "agent_message_chunk", "旧答复")
	verified := acpSelection{model: "expected", effort: "low", level: "low", fast: "true"}.checkpoint(transcript)
	literal := acpSelection{model: "expected-fast", effort: "low", level: "low"}.checkpoint(transcript)
	for _, tc := range []struct {
		name, version, savedEffort, savedTier string
		model, effort, fast                   string
		allow                                 bool
	}{
		{"verified literal", literal, "low", "", "expected-fast", "low", "", true},
		{"old literal checkpoint", transcript, "low", "", "expected-fast", "low", "", false},
		{"transcript only", transcript, "low", "", "expected", "low", "true", false},
		{"verified selection", verified, "low", "", "expected", "low", "true", true},
		{"changed pinned controls", literal, "low", "", "expected", "low", "true", false},
		{"wrong model", verified, "low", "", "other", "low", "true", false},
		{"different effort", verified, "low", "", "expected", "high", "true", false},
		{"missing effort", verified, "low", "", "expected", "", "true", false},
		{"unspecified original effort", verified, "", "", "expected", "low", "true", false},
		{"standard speed", verified, "low", "", "expected", "low", "false", false},
		{"unknown speed", verified, "low", "", "expected", "low", "", false},
		{"additional tier", verified, "low", "fast", "expected", "low", "true", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			peer, sent := pinnedACPFixture(t, folder, id, tc.model, tc.effort, tc.fast)
			target := agent.Target{Route: "cursor", Model: "expected-fast", Effort: tc.savedEffort, ServiceTier: tc.savedTier}
			req := agent.Request{Target: target, NativeID: id, NativeVersion: tc.version, Folder: folder,
				Messages: []agent.Message{{Role: "user", Content: "新问题"}}}
			_, err := peer.runACP(req, func(agent.Progress) {})
			if strings.Contains(sent.String(), "session/set_") {
				t.Fatal("attempted to rewrite native options")
			}
			prompts := strings.Count(sent.String(), "session/prompt")
			if tc.allow && (err != nil || prompts != 1) || !tc.allow && (err != errConflict || prompts != 0) {
				t.Fatalf("allow=%v, prompt count=%d, err=%v", tc.allow, prompts, err)
			}
		})
	}
}

func TestACPFirstAnswerAndResumeUseTheSameCheckpoint(t *testing.T) {
	const id = "session-test"
	for _, route := range []string{"grok", "antigravity"} {
		t.Run(route, func(t *testing.T) {
			folder := t.TempDir()
			state := object{"currentModelId": "expected", "configOptions": []object{{"id": "thought_level", "currentValue": "low"}}}
			openModel := "expected"
			if route == "antigravity" {
				openModel = "original"
			}
			frames := []object{checkpointRPC(1, object{"sessionId": id, "currentModelId": openModel,
				"configOptions": state["configOptions"]})}
			if route == "antigravity" {
				frames = append(frames, checkpointRPC(2, state))
			}
			lastID := len(frames) + 1
			frames = append(frames, object{"method": "session/update", "params": object{"sessionId": id,
				"update": object{"sessionUpdate": "agent_message_chunk", "content": object{"type": "text", "text": "旧答复"}}}},
				checkpointRPC(lastID, object{"stopReason": "end_turn"}))
			peer, _ := checkpointPeer(t, frames...)
			request := agent.Request{Target: agent.Target{Route: route, Model: "expected", Effort: "low"}, Folder: folder,
				Messages: []agent.Message{{Role: "user", Content: "旧问题"}}}
			first, err := peer.runACP(request, func(agent.Progress) {})
			if err != nil || first.NativeID != id || first.NativeVersion == "" {
				t.Fatalf("first reply lacks a durable model checkpoint: %v", err)
			}
			peer, _ = pinnedACPFixture(t, folder, id, "expected", "low", "")
			preview, err := peer.readACP(agent.Session{Target: agent.Target{Route: route}, NativeID: id}, folder)
			if err != nil || preview.Version != first.NativeVersion || preview.Target != request.Target {
				t.Fatalf("first answer and replay attest different choices: %v", err)
			}
			peer, sent := pinnedACPFixture(t, folder, id, "expected", "low", "")
			request.NativeID, request.NativeVersion = first.NativeID, first.NativeVersion
			request.Messages[0].Content = "新问题"
			if _, err := peer.runACP(request, func(agent.Progress) {}); err != nil ||
				strings.Count(sent.String(), "session/prompt") != 1 || strings.Contains(sent.String(), "session/set_") {
				t.Fatalf("matching checkpoint could not continue unchanged: %v", err)
			}
		})
	}
}

func pinnedACPFixture(t *testing.T, folder, id, model, effort, fast string) (*peerProcess, *checkpointWire) {
	t.Helper()
	state := object{"sessionId": id}
	if model != "" {
		state["currentModelId"] = model
	}
	var options []object
	if effort != "" {
		options = append(options, object{"id": "thought_level", "currentValue": effort})
	}
	if fast != "" {
		options = append(options, object{"id": "fast", "currentValue": fast})
	}
	state["configOptions"] = options
	peer, sent := checkpointPeer(t,
		checkpointRPC(1, object{"sessions": []object{{"sessionId": id, "cwd": folder}}}),
		object{"method": "session/update", "params": object{"sessionId": id, "update": object{"sessionUpdate": "user_message_chunk", "content": object{"type": "text", "text": "旧问题"}}}},
		object{"method": "session/update", "params": object{"sessionId": id, "update": object{"sessionUpdate": "agent_message_chunk", "content": object{"type": "text", "text": "旧答复"}}}},
		checkpointRPC(2, state),
		checkpointRPC(3, object{"stopReason": "end_turn", "currentModelId": "expected"}),
		checkpointRPC(4, object{"stopReason": "end_turn"}),
	)
	peer.canList, peer.canLoad = true, true
	return peer, sent
}
