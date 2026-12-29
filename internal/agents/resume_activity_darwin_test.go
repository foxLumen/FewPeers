package agents

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"fewpeers/internal/agent"
)

func TestACPResumeRejectsProgressBeforePrompt(t *testing.T) {
	img := object{"type": "image", "mimeType": "image/png", "data": samplePNG}
	user := object{"sessionUpdate": "user_message_chunk", "content": object{"type": "text", "text": "并发提问"}}
	assistant := object{"sessionUpdate": "agent_message_chunk", "content": img}
	busy := object{"sessionUpdate": "session_status_update", "status": object{"type": "busy"}}
	for _, tc := range []struct {
		name, route, stage string
		update             object
		other, ack         bool
	}{
		{name: "queued-user", route: "grok", stage: "session/load", update: user},
		{name: "queued-image", route: "antigravity", stage: "session/load", update: assistant},
		{name: "mode-rpc", route: "grok", stage: "session/set_mode", update: busy},
		{name: "model-rpc", route: "antigravity", stage: "session/set_model", update: user},
		{name: "mode-busy-reply", route: "grok", stage: "session/set_mode", update: object{"isRunning": true}, ack: true},
		{name: "billing-recheck", route: "grok", stage: "billing", update: assistant},
		{name: "other-session-during-mode-rpc", route: "grok", stage: "session/set_mode", update: busy, other: true},
		{name: "other-session-queued", route: "antigravity", stage: "session/load", update: assistant, other: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			const nativeID = "resumed-session"
			ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
			defer cancel()
			requests, stdin, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer requests.Close()
			defer stdin.Close()
			stdout, responses, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer stdout.Close()
			defer responses.Close()
			if deadline, ok := ctx.Deadline(); ok {
				if err := requests.SetReadDeadline(deadline); err != nil {
					t.Fatal(err)
				}
			}

			folder := t.TempDir()
			message := func(session, role, text string) object {
				return resumeACPEvent(session, object{"sessionUpdate": role, "content": object{"type": "text", "text": text}})
			}
			updateSession := nativeID
			if tc.other {
				updateSession = "different-session"
			}
			update := resumeACPEvent(updateSession, tc.update)
			var methods []string
			done := make(chan error, 1)
			go func() {
				defer responses.Close()
				decoder := json.NewDecoder(requests)
				for {
					var request object
					if err := decoder.Decode(&request); err != nil {
						done <- err
						return
					}
					method := str(request["method"])
					methods = append(methods, method)
					var result object
					var events []object
					switch method {
					case "session/list":
						result = object{"sessions": []object{{"sessionId": nativeID, "cwd": folder}}}
					case "session/load":
						mode, model := "ask", "requested"
						if tc.stage == "session/set_mode" {
							mode = "edit"
						}
						if tc.stage == "session/set_model" {
							model = "original"
						}
						events = append(events, message(nativeID, "user_message_chunk", "旧问题"), message(nativeID, "agent_message_chunk", "旧答复"))
						result = object{"sessionId": nativeID, "currentModelId": model, "modes": object{
							"currentModeId": mode, "availableModes": []object{{"id": "ask"}},
						}}
					case "session/set_mode":
						result = object{"currentModeId": "ask"}
					case "session/set_model":
						result = object{"currentModelId": "requested"}
					case "session/prompt":
						events = append(events, message(nativeID, "user_message_chunk", "新问题"), message(nativeID, "agent_message_chunk", "新答复"))
						result = object{"stopReason": "end_turn"}
					default:
						done <- fmt.Errorf("unexpected fixture method %s", method)
						return
					}
					if method == tc.stage && tc.ack {
						for key, value := range tc.update {
							result[key] = value
						}
					} else if method == tc.stage && method != "session/load" {
						events = append(events, update)
					}
					events = append(events, object{"jsonrpc": "2.0", "id": request["id"], "result": result})
					if method == tc.stage && method == "session/load" {
						events = append(events, update)
					}
					if err := writeResumeACPFrames(responses, events...); err != nil {
						done <- err
						return
					}
				}
			}()

			login := loginIdentity{id: "expected"}
			p := &peerProcess{ctx: ctx, in: stdin, canList: true, canLoad: true,
				login: login, recheck: func() (loginIdentity, error) { return login, nil }}
			p.setOutput(stdout)
			if tc.route == "grok" {
				p.checkBilling = func() error {
					if tc.stage == "billing" {
						return writeResumeACPFrames(responses, update)
					}
					return nil
				}
			}
			transcript := advance(advance("", "user_message_chunk", "旧问题"), "agent_message_chunk", "旧答复")
			checkpoint := (acpSelection{model: "requested"}).checkpoint(transcript)
			request := agent.Request{Target: agent.Target{Route: tc.route, Model: "requested", AccountID: login.id},
				Folder: folder, NativeID: nativeID, NativeVersion: checkpoint, Messages: []agent.Message{{Role: "user", Content: "新问题"}}}
			var text strings.Builder
			_, err = p.runACP(request, func(progress agent.Progress) { text.WriteString(progress.Delta) })
			stdin.Close()
			if fixtureErr := <-done; !errors.Is(fixtureErr, io.EOF) {
				t.Fatal(fixtureErr)
			}
			sent := strings.Count(strings.Join(methods, " "), "session/prompt")
			if tc.other {
				if err != nil || sent != 1 || text.String() != "新答复" {
					t.Fatalf("unrelated event impaired the live answer: sent=%d reply=%q err=%v", sent, text.String(), err)
				}
			} else if !errors.Is(err, errConflict) || sent != 0 || text.Len() != 0 {
				t.Fatalf("resumed despite changed activity: sent=%d reply=%q err=%v", sent, text.String(), err)
			}
			if tc.stage == "session/set_model" && strings.Contains(strings.Join(methods, " "), "session/set_model") {
				t.Fatal("changed the loaded model to make a stale checkpoint pass")
			}
		})
	}
}

func resumeACPEvent(id string, update object) object {
	return object{"jsonrpc": "2.0", "method": "session/update", "params": object{"sessionId": id, "update": update}}
}

func writeResumeACPFrames(pipe *os.File, frames ...object) error {
	var wire bytes.Buffer
	encoder := json.NewEncoder(&wire)
	for _, frame := range frames {
		if err := encoder.Encode(frame); err != nil {
			return err
		}
	}
	_, err := pipe.Write(wire.Bytes())
	return err
}
