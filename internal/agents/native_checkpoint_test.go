package agents

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"fewpeers/internal/agent"
)

func TestPiCheckpointRejectsSameLeafEdit(t *testing.T) {
	for _, edit := range []struct{ before, after string }{
		{"visible answer", "changed answer"},
		{"tool data", "tool edit"},
	} {
		t.Run(edit.before, func(t *testing.T) {
			manager, req := fixture(t, "pi", "resume")
			path := fixturePiPath(manager.home, req.Folder, "session-test")
			if err := writePiSession(path, req.Folder, "session-test", "step-1"); err != nil {
				t.Fatal(err)
			}
			original, err := manager.Read(t.Context(), agent.Session{Target: req.Target, NativeID: "session-test"}, req.Folder)
			if err != nil || len(original.Messages) != 2 {
				t.Fatalf("preview: %+v, %v", original, err)
			}
			opened, err := manager.Read(t.Context(), original, req.Folder)
			if err != nil || opened.Version != original.Version {
				t.Fatalf("open: %+v, %v", opened, err)
			}
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			body, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if len(edit.before) != len(edit.after) || !bytes.Contains(body, []byte(edit.before)) {
				t.Fatal("invalid same-size edit fixture")
			}
			body = bytes.Replace(body, []byte(edit.before), []byte(edit.after), 1)
			if err := os.WriteFile(path, body, 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
				t.Fatal(err)
			}
			req.Target, req.NativeID, req.NativeVersion = opened.Target, opened.NativeID, opened.Version
			_, err = manager.Run(t.Context(), req, func(agent.Progress) {})
			assertNoPrompt(t, req)
			if err != errConflict {
				t.Fatalf("changed leaf accepted: %v", err)
			}
		})
	}
}

func TestPiCheckpointChecksPriorBranchAfterCompletion(t *testing.T) {
	for _, edit := range []struct {
		before, after string
		active        bool
	}{
		{"tool data", "tool edit", true},
		{"abandoned answer", "alternate answer", false},
	} {
		t.Run(edit.before, func(t *testing.T) {
			manager, req := fixture(t, "pi", "resume")
			path := fixturePiPath(manager.home, req.Folder, "session-test")
			if err := writePiSession(path, req.Folder, "session-test", "step-1"); err != nil {
				t.Fatal(err)
			}
			prior, err := manager.Read(t.Context(), agent.Session{Target: req.Target, NativeID: "session-test"}, req.Folder)
			if err != nil {
				t.Fatal(err)
			}
			req.Target, req.NativeID, req.NativeVersion = prior.Target, prior.NativeID, prior.Version
			var answer strings.Builder
			result, err := manager.Run(t.Context(), req, func(progress agent.Progress) {
				if progress.Delta == "" {
					return
				}
				body, err := os.ReadFile(path)
				if err != nil || !bytes.Contains(body, []byte(edit.before)) || !bytes.Contains(body, []byte(`"id":"step-2"`)) {
					t.Fatalf("edit fixture had no completed new turn: %v", err)
				}
				if err := os.WriteFile(path, bytes.Replace(body, []byte(edit.before), []byte(edit.after), 1), 0600); err != nil {
					t.Fatal(err)
				}
				answer.WriteString(progress.Delta)
			})
			if err != nil || result.NativeID != req.NativeID || answer.String() != "流式回答" {
				t.Fatalf("completed answer lost: %q, %v", answer.String(), err)
			}
			if !edit.active {
				if result.NativeVersion == "step-2" || agent.NativeCheckpointID(result.NativeVersion) != "step-2" {
					t.Fatalf("an edit in another branch affected continuation: %q", result.NativeVersion)
				}
				return
			}
			if result.NativeVersion != agent.UnverifiedNativeCheckpoint {
				t.Fatalf("accepted a changed prior transcript: %q", result.NativeVersion)
			}
			if err := os.Remove(fixtureFile(req, "prompt")); err != nil {
				t.Fatal(err)
			}
			req.NativeVersion = result.NativeVersion
			if _, err := manager.Run(t.Context(), req, func(agent.Progress) {}); err != errConflict {
				t.Fatalf("unsafe Pi checkpoint accepted: %v", err)
			}
			assertNoPrompt(t, req)
		})
	}
}

type checkpointWire struct{ bytes.Buffer }

func (w *checkpointWire) Close() error { return nil }

func checkpointPeer(t *testing.T, responses ...object) (*peerProcess, *checkpointWire) {
	t.Helper()
	var replies bytes.Buffer
	enc := json.NewEncoder(&replies)
	for _, response := range responses {
		if err := enc.Encode(response); err != nil {
			t.Fatal(err)
		}
	}
	requests := &checkpointWire{}
	login := identify("codex", "fixture", "", "")
	return &peerProcess{
		ctx: t.Context(), in: requests, out: bufio.NewScanner(&replies), login: login,
		recheck: func() (loginIdentity, error) { return login, nil },
	}, requests
}

func checkpointRPC(request int, result object) object {
	return object{"id": request, "result": result}
}

func checkpointCodexThread(folder, answer, toolOutput string) object {
	return object{
		"id": "session-test", "cwd": folder, "modelProvider": "openai", "status": object{"type": "idle"},
		"turns": []object{{"id": "v1", "status": "completed", "items": []object{
			{"id": "question", "type": "userMessage", "content": []object{{"type": "text", "text": "问题"}}},
			{"id": "tool", "type": "commandExecution", "aggregatedOutput": toolOutput},
			{"id": "answer", "type": "agentMessage", "text": answer},
		}}},
	}
}

func codexFixtureVersion(t *testing.T, turns []object) string {
	t.Helper()
	raw, err := json.Marshal(turns)
	if err != nil {
		t.Fatal(err)
	}
	var wireTurns []any
	if err := json.Unmarshal(raw, &wireTurns); err != nil {
		t.Fatal(err)
	}
	return codexCheckpoint(wireTurns)
}

func checkpointCodexOpened(thread object) object {
	return object{
		"thread": thread, "model": "test-model", "modelProvider": "openai", "approvalPolicy": "never",
		"sandbox": object{"type": "readOnly", "networkAccess": false},
	}
}

func TestCodexCheckpointRejectsSameTurnEdit(t *testing.T) {
	for _, stage := range []string{"read", "resume"} {
		t.Run(stage, func(t *testing.T) {
			folder := t.TempDir()
			original := checkpointCodexThread(folder, "已有回答", "旧工具输出")
			preview, _ := checkpointPeer(t, checkpointRPC(1, object{"thread": original}), checkpointRPC(2, object{"thread": original}))
			item, err := preview.readCodex(agent.Session{Target: agent.Target{Route: "codex"}, NativeID: "session-test"}, folder)
			if err != nil || item.Version == "" || !strings.Contains(item.Preview, "已有回答") {
				t.Fatalf("preview: %+v, %v", item, err)
			}
			opened, err := preview.readCodex(item, folder)
			if err != nil || opened.Version != item.Version {
				t.Fatalf("open: %+v, %v", opened, err)
			}
			current := checkpointCodexThread(folder, "已有回答", "新工具输出")
			read := current
			if stage == "resume" {
				read = original
			}
			run, requests := checkpointPeer(t,
				checkpointRPC(1, object{"thread": read}),
				checkpointRPC(2, checkpointCodexOpened(current)),
				checkpointRPC(3, object{"turn": object{"id": "v2"}}),
				object{"method": "turn/completed", "params": object{"threadId": item.NativeID, "turn": object{"id": "v2", "status": "completed"}}},
			)
			_, err = run.runCodex(agent.Request{
				Target: item.Target, Folder: folder, NativeID: item.NativeID, NativeVersion: item.Version,
				Messages: []agent.Message{{Role: "user", Content: "新问题"}},
			}, func(agent.Progress) {})
			if strings.Contains(requests.String(), `"method":"turn/start"`) || err != errConflict {
				t.Fatalf("sent after same-ID edit or returned the wrong error: %v", err)
			}
		})
	}
}

func TestCodexCheckpointReadbackAndRawImageID(t *testing.T) {
	for _, readback := range []string{"saved", "stale", "changed-prefix", "invalid-picture"} {
		t.Run(readback, func(t *testing.T) {
			folder := t.TempDir()
			original := checkpointCodexThread(folder, "已有回答", "旧工具输出")
			current := checkpointCodexThread(folder, "已有回答", "旧工具输出")
			if readback == "changed-prefix" {
				current = checkpointCodexThread(folder, "已编辑的回答", "旧工具输出")
			}
			if readback != "stale" {
				current["turns"] = append(current["turns"].([]object), object{"id": "v2", "status": "completed", "items": []object{
					{"type": "imageGeneration", "id": "image-item", "status": "completed"},
				}})
			}
			picture := samplePNG
			if readback == "invalid-picture" {
				picture = "iVBORw0KGgo-invalid"
			}
			run, requests := checkpointPeer(t,
				checkpointRPC(1, object{"thread": original}),
				checkpointRPC(2, checkpointCodexOpened(original)),
				checkpointRPC(3, object{"turn": object{"id": "v2"}}),
				object{"method": "item/completed", "params": object{"threadId": "session-test", "turnId": "v2",
					"item": object{"id": "image-item", "type": "imageGeneration", "status": "completed"}}},
				object{"method": "turn/completed", "params": object{"threadId": "session-test", "turn": object{"id": "v2", "status": "completed"}}},
				checkpointRPC(4, object{"result": picture}),
				checkpointRPC(5, object{"thread": current}),
			)
			req := agent.Request{Target: agent.Target{Route: "codex"}, Folder: folder, NativeID: "session-test", NativeVersion: codexFixtureVersion(t, original["turns"].([]object)),
				Messages: []agent.Message{{Role: "user", Content: "生成测试图片"}}}
			images := 0
			result, err := run.runCodex(req, func(progress agent.Progress) {
				if progress.Document != nil {
					images++
				}
			})
			if !strings.Contains(requests.String(), `"method":"thread/images/read","params":{"index":0,"itemId":"image-item","threadId":"session-test","turnId":"v2"}`) {
				t.Fatal("image readback used the wrong native turn ID")
			}
			if readback == "invalid-picture" {
				if err != errReturnedImage || images != 0 {
					t.Fatalf("invalid deferred image was accepted: images=%d, err=%v", images, err)
				}
				return
			}
			if err != nil || images != 1 || result.NativeID != req.NativeID {
				t.Fatalf("completed image was dropped or lost its native turn ID: images=%d, err=%v", images, err)
			}
			if readback == "saved" {
				if result.NativeVersion == "v2" || agent.NativeCheckpointID(result.NativeVersion) != "v2" {
					t.Fatalf("did not retain the confirmed checkpoint: %q", result.NativeVersion)
				}
				return
			}
			if result.NativeVersion != agent.UnverifiedNativeCheckpoint {
				t.Fatalf("accepted unconfirmed readback: %q", result.NativeVersion)
			}
			req.NativeVersion = result.NativeVersion
			next, sent := checkpointPeer(t, checkpointRPC(1, object{"thread": original}))
			if _, err := next.runCodex(req, func(agent.Progress) {}); err != errConflict || strings.Contains(sent.String(), `"method":"turn/start"`) {
				t.Fatalf("unsafe checkpoint sent a follow-up: %v", err)
			}
		})
	}
}

// The simulated app-server sends both frames in one pipe write. The event
// either arrives inside account/read or is already buffered behind its reply.
func writeCodexResumeFrames(scenario string, id any, account object) {
	method := "turn/completed"
	params := object{"threadId": "session-test", "turn": object{"id": "v2", "status": "completed"}}
	switch scenario {
	case "active":
		method, params = "thread/status/changed", object{"threadId": "session-test", "status": object{"type": "active"}}
	case "new-item":
		method, params = "item/agentMessage/delta", object{"threadId": "session-test", "turnId": "v2", "delta": "外部回复"}
	case "other-thread":
		params["threadId"] = "another-thread"
	case "replay":
		params["turn"] = object{"id": "v1", "status": "completed"}
	case "edited-replay":
		params["turn"] = object{"id": "v1", "status": "completed", "items": []object{{"type": "agentMessage", "text": "changed"}}}
	case "changed-status":
		params["turn"] = object{"id": "v1", "status": "interrupted"}
	}
	event := object{"jsonrpc": "2.0", "method": method, "params": params}
	reply := object{"jsonrpc": "2.0", "id": id, "result": account}
	if scenario == "during-account" || scenario == "replay" {
		event, reply = reply, event
	}
	var wire bytes.Buffer
	enc := json.NewEncoder(&wire)
	if enc.Encode(reply) != nil || enc.Encode(event) != nil {
		os.Exit(15)
	}
	if _, err := os.Stdout.Write(wire.Bytes()); err != nil {
		os.Exit(15)
	}
}

func TestCodexResumeGuardsUntilPrompt(t *testing.T) {
	for _, scenario := range []string{"opening", "during-account", "after-account", "active", "new-item", "edited-replay", "changed-status", "other-thread", "replay"} {
		t.Run(scenario, func(t *testing.T) {
			t.Parallel()
			m, q := fixture(t, "codex", "codex-resume-"+scenario)
			q.NativeID, q.NativeVersion = "session-test", codexFixtureVersion(t, fixtureCodexTurns("v1"))
			var text strings.Builder
			got, err := m.Run(t.Context(), q, func(p agent.Progress) { text.WriteString(p.Delta) })
			if scenario == "replay" || scenario == "other-thread" {
				if err != nil || text.String() != "流式回答" || agent.NativeCheckpointID(got.NativeVersion) != "v2" {
					t.Fatalf("blocked valid continuation: text=%q, err=%v", text.String(), err)
				}
				return
			}
			if _, stat := os.Stat(fixtureFile(q, "prompt")); !os.IsNotExist(stat) || err != errConflict || text.Len() != 0 {
				t.Fatalf("stale continuation: sent=%t, text=%q, err=%v", stat == nil, text.String(), err)
			}
		})
	}
}
