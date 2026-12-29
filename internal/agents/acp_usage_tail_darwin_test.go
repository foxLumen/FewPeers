package agents

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"fewpeers/internal/agent"
)

type imageTailWire struct {
	*os.File
	trailing []object
	methods  []string
	rejected object
}

func (w *imageTailWire) Write(data []byte) (int, error) {
	var msg object
	if err := json.Unmarshal(data, &msg); err != nil {
		return 0, err
	}
	method := str(msg["method"])
	w.methods = append(w.methods, method)
	const id = "session-test"
	var frames []object
	switch method {
	case "session/new":
		frames = []object{checkpointRPC(1, object{"sessionId": id, "currentModelId": "selected"})}
	case "session/prompt":
		frames = []object{
			resumeACPEvent(id, object{"sessionUpdate": "agent_message_chunk", "content": object{"type": "image", "mimeType": "image/png", "data": "AAAA"}}),
			resumeACPEvent(id, object{"sessionUpdate": "agent_message_chunk", "content": object{"type": "text", "text": "discard"}}),
			{"id": 98, "method": "session/request_permission", "params": object{"sessionId": id}},
			checkpointRPC(42, object{"usage": object{"inputTokens": 999}}),
		}
		if w.rejected != nil {
			frames[0] = resumeACPEvent(id, w.rejected)
		}
		frames = append(frames, w.trailing...)
	default:
		return 0, fmt.Errorf("unexpected call %s", method)
	}
	return len(data), writeResumeACPFrames(w.File, frames...)
}

func TestACPRejectedImageKeepsUsage(t *testing.T) {
	for _, scenario := range []string{"grok", "cursor", "antigravity", "stalled", "failed", "other-session", "excess-lines", "wrong-id"} {
		t.Run(scenario, func(t *testing.T) {
			t.Parallel()
			reader, writer, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer reader.Close()
			defer writer.Close()
			usage := object{"inputTokens": 100, "outputTokens": 21, "cachedReadTokens": 40, "cachedWriteTokens": 10, "modelCalls": 2, "apiDurationMs": 310}
			response := object{"stopReason": "end_turn", "usage": usage}
			route := "cursor"
			switch scenario {
			case "grok":
				route = "grok"
				delete(response, "usage")
				response["_meta"] = object{"usage": usage}
			case "antigravity":
				route = scenario
			case "other-session":
				response["sessionId"] = "another"
			}
			wire := &imageTailWire{File: writer}
			ack := checkpointRPC(2, response)
			switch scenario {
			case "stalled":
			case "wrong-id":
				ack["id"] = 2.1
				wire.trailing = []object{ack}
			case "failed":
				ack["error"] = object{"code": 400}
				wire.trailing = []object{ack}
			case "excess-lines":
				for range 17 {
					wire.trailing = append(wire.trailing, checkpointRPC(11, object{}))
				}
				wire.trailing = append(wire.trailing, ack)
			default:
				wire.trailing = []object{ack}
			}
			p, _ := checkpointPeer(t)
			p.in = wire
			p.setOutput(reader)
			q := agent.Request{Target: agent.Target{Route: route, Model: "selected"}, Folder: t.TempDir(), Messages: []agent.Message{{Role: "user", Content: "图片"}}}
			start := time.Now()
			got, err := p.runACP(q, func(agent.Progress) { t.Error("rendered content after an invalid image") })
			if err != errReturnedImage || time.Since(start) > 1500*time.Millisecond || strings.Join(wire.methods, ",") != "session/new,session/prompt" || got.NativeVersion != "" {
				t.Fatalf("changed failure or dispatched after rejection: %v %v", err, wire.methods)
			}
			if scenario != route {
				if got.Metrics.InputKnown || got.Metrics.RequestsKnown {
					t.Fatalf("unverified receipt: %+v", got)
				}
				return
			}
			expected := 150
			if route == "grok" {
				expected = 100
				if got.Metrics.Requests != 2 || !got.Metrics.ModelMSKnown || got.Metrics.ModelMS != 310 {
					t.Errorf("lost Grok breakdown: %+v", got)
				}
			}
			if got.InputTokens != expected || got.OutputTokens != 21 || got.Metrics.CacheRead == nil || *got.Metrics.CacheRead != 40 {
				t.Errorf("lost valid tail: %+v", got)
			}
		})
	}
}

func TestACPRejectedUpdateKeepsUsage(t *testing.T) {
	for _, tc := range []struct {
		name   string
		update object
	}{
		{"model", object{"sessionUpdate": "current_model_update", "currentModelId": "other"}},
		{"mode", object{"sessionUpdate": "current_mode_update", "currentModeId": "edit"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reader, writer, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer reader.Close()
			defer writer.Close()
			usage := object{"modelCalls": 2, "apiDurationMs": 310, "inputTokens": 100, "outputTokens": 21}
			ack := checkpointRPC(2, object{"_meta": object{"usage": usage}})
			wire := &imageTailWire{File: writer, rejected: tc.update, trailing: []object{ack}}
			p, _ := checkpointPeer(t)
			p.in = wire
			p.setOutput(reader)
			q := agent.Request{Target: agent.Target{Route: "grok", Model: "selected"}, Folder: t.TempDir(), Messages: []agent.Message{{Role: "user", Content: "提问"}}}
			got, err := p.runACP(q, func(agent.Progress) { t.Error("unexpected content after client changed settings") })
			if err == nil || tc.name == "model" && err != errRerouted || got.NativeVersion != "" || strings.Join(wire.methods, ",") != "session/new,session/prompt" {
				t.Fatalf("unexpected dispatch %v: %v", wire.methods, err)
			}
			if got.InputTokens != 100 || got.OutputTokens != 21 || got.Metrics.Requests != 2 || got.Metrics.ModelMS != 310 {
				t.Errorf("lost final usage on rejected update: %+v", got)
			}
		})
	}
}
