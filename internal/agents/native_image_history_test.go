package agents

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"fewpeers/internal/agent"
)

func TestPiImageHistory(t *testing.T) {
	// JSON encodes the PNG bytes as base64. A permitted 3 MiB image alone
	// takes over 4 MiB on the wire, before any text or JSON framing.
	var large bytes.Buffer
	encoder := png.Encoder{CompressionLevel: png.NoCompression}
	if err := encoder.Encode(&large, image.NewGray(image.Rect(0, 0, 3072, 1024))); err != nil {
		t.Fatal(err)
	}
	if large.Len() < 3<<20 || large.Len() > agent.MaxImageBytes {
		t.Fatal("invalid image size fixture")
	}
	pic := object{"type": "image", "mimeType": "image/png", "data": samplePNG}
	for _, tc := range []struct {
		name  string
		input []object
		want  string
	}{
		{"image-only", []object{pic}, "〔图片〕"},
		{"large-mixed", []object{{"type": "text", "text": "看图"}, {"type": "image", "mimeType": "image/png", "data": large.Bytes()}}, "看图〔图片〕"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manager, req := fixture(t, "pi", "resume")
			path := fixturePiPath(manager.home, req.Folder, "session-test")
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			var body bytes.Buffer
			enc := json.NewEncoder(&body)
			for _, row := range []object{
				{"type": "session", "version": 3, "id": "session-test", "cwd": req.Folder},
				{"type": "message", "id": "q", "message": object{"role": "user", "content": tc.input}},
				{"type": "message", "id": "step-1", "parentId": "q", "message": object{"role": "assistant",
					"provider": "a", "model": "test-model", "stopReason": "stop", "content": []object{pic}}},
			} {
				if err := enc.Encode(row); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(path, body.Bytes(), 0600); err != nil {
				t.Fatal(err)
			}
			list, _, err := manager.List(t.Context(), "pi", req.Folder)
			if err != nil || len(list) != 1 || list[0].Title != tc.want || list[0].Preview != "" || list[0].Messages != nil {
				t.Fatalf("missing or unsafe Pi listing: count=%d, err=%v", len(list), err)
			}
			item, err := manager.Read(t.Context(), list[0], req.Folder)
			want := []agent.Message{{Role: "user", Content: tc.want}, {Role: "assistant", Content: "〔图片〕"}}
			if err != nil || !slices.Equal(item.Messages, want) || item.Preview != "我\n"+tc.want+"\n\nPi\n〔图片〕" ||
				agent.NativeCheckpointID(item.Version) != "step-1" {
				t.Fatalf("wrong Pi roles, excerpt or checkpoint: %v", err)
			}
			req.Target, req.NativeID, req.NativeVersion = item.Target, item.NativeID, item.Version
			if tc.name == "image-only" {
				edited := bytes.Replace(body.Bytes(), []byte(samplePNG), bytes.Repeat([]byte("A"), len(samplePNG)), 1)
				if err := os.WriteFile(path, edited, 0600); err != nil {
					t.Fatal(err)
				}
				if _, err := manager.Run(t.Context(), req, func(agent.Progress) {}); err != errConflict {
					t.Fatalf("changed image did not invalidate the checkpoint: %v", err)
				}
				assertNoPrompt(t, req)
				return
			}
			result, err := manager.Run(t.Context(), req, func(agent.Progress) {})
			if err != nil || agent.NativeCheckpointID(result.NativeVersion) != "step-2" {
				t.Fatalf("could not continue a large image session: %v", err)
			}
			// Keep every line valid and individually within the limit so only
			// the session's total size disqualifies this otherwise valid history.
			for _, id := range []string{"a", "b", "c"} {
				if err := enc.Encode(object{"type": "custom", "id": id, "parentId": "step-1", "data": large.Bytes()}); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(path, body.Bytes(), 0600); err != nil {
				t.Fatal(err)
			}
			if list, _, err := manager.List(t.Context(), "pi", req.Folder); err != nil || len(list) != 0 {
				t.Fatal("oversize Pi file accepted", err)
			}
		})
	}
}

func TestCodexImageHistory(t *testing.T) {
	folder := t.TempDir()
	thread := checkpointCodexThread(folder, "", "")
	thread["preview"] = "private fallback"
	remoteImage := object{"type": "image", "url": "https://example.invalid/private"}
	items := []object{
		{"type": "userMessage", "content": []object{remoteImage}},
		{"type": "imageGeneration", "status": "completed", "result": samplePNG},
		{"type": "userMessage", "content": []object{{"type": "text", "text": "本地"}, {"type": "localImage", "path": "private.png"}}},
		{"type": "imageGeneration", "status": "failed"},
		{"type": "agentMessage", "text": "回复"},
	}
	thread["turns"].([]object)[0]["items"] = items
	read, requests := checkpointPeer(t, checkpointRPC(1, object{"thread": thread}))
	item, err := read.readCodex(agent.Session{Target: agent.Target{Route: "codex"}, NativeID: "session-test"}, folder)
	want := []agent.Message{
		{Role: "user", Content: "〔图片〕"}, {Role: "assistant", Content: "〔图片〕"},
		{Role: "user", Content: "本地\n〔图片〕"}, {Role: "assistant", Content: "回复"},
	}
	if err != nil || !slices.Equal(item.Messages, want) ||
		item.Preview != "我\n〔图片〕\n\nCodex\n〔图片〕\n\n我\n本地\n〔图片〕\n\nCodex\n回复" ||
		agent.NativeCheckpointID(item.Version) != "v1" || strings.Count(requests.String(), "\n") != 1 {
		t.Fatalf("wrong Codex preview, unexpected image read or missing checkpoint: %v", err)
	}
	remoteImage["url"] = "https://example.invalid/changed"
	run, requests := checkpointPeer(t, checkpointRPC(1, object{"thread": thread}))
	_, err = run.runCodex(agent.Request{Target: item.Target, Folder: folder, NativeID: item.NativeID,
		NativeVersion: item.Version, Messages: []agent.Message{{Role: "user", Content: "继续"}}}, func(agent.Progress) {})
	if err != errConflict || strings.Contains(requests.String(), "turn/start") {
		t.Fatalf("sent after Codex image changed: %v", err)
	}
}

func TestCodexRejectedImageKeepsUsage(t *testing.T) {
	for _, scenario := range []string{"after-image", "before-ack", "rerouted", "stalled", "too-many", "oversize"} {
		t.Run(scenario, func(t *testing.T) {
			t.Parallel()
			folder := t.TempDir()
			event := func(method string, fields object) object {
				fields["threadId"], fields["turnId"] = "session-test", "v2"
				return object{"method": method, "params": fields}
			}
			image := event("item/completed", object{"item": object{"type": "imageGeneration", "status": "completed", "id": "bad", "result": "AAAA"}})
			usage := event("thread/tokenUsage/updated", object{"tokenUsage": object{
				"last": object{"inputTokens": 100, "outputTokens": 21, "cachedInputTokens": 60}, "total": object{"totalTokens": 121},
			}})
			ack := checkpointRPC(2, object{"turn": object{"id": "v2"}})
			frames := []object{checkpointRPC(1, checkpointCodexOpened(checkpointCodexThread(folder, "", "")))}
			if scenario != "before-ack" {
				frames = append(frames, ack)
			}
			if scenario == "rerouted" {
				frames = append(frames, event("model/rerouted", object{"toModel": "other-model"}))
			} else {
				frames = append(frames, image)
			}
			if scenario == "before-ack" {
				frames = append(frames, usage, ack)
			}
			foreign := event("thread/tokenUsage/updated", object{"tokenUsage": object{"last": object{"inputTokens": 999}}})
			obj(foreign["params"])["turnId"] = "other"
			frames = append(frames, foreign, event("item/agentMessage/delta", object{"delta": "must not display"}),
				object{"id": "tool", "method": "item/tool/call", "params": object{"threadId": "session-test", "turnId": "v2"}})
			switch scenario {
			case "too-many":
				for range 16 {
					frames = append(frames, foreign)
				}
			case "oversize":
				frames = append(frames, event("item/agentMessage/delta", object{"delta": strings.Repeat("x", 33<<10)}))
			}
			if scenario != "before-ack" && scenario != "stalled" {
				frames = append(frames, usage)
			}
			if scenario != "stalled" {
				frames = append(frames, event("turn/completed", object{"turn": object{"id": "v2", "status": "completed"}}))
			}
			reader, writer, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer reader.Close()
			defer writer.Close()
			peer, requests := checkpointPeer(t)
			peer.setOutput(reader)
			go func() {
				encoder := json.NewEncoder(writer)
				for _, frame := range frames {
					if encoder.Encode(frame) != nil {
						return
					}
				}
			}()
			timeout := time.AfterFunc(2*time.Second, func() { writer.Close() })
			defer timeout.Stop()
			start := time.Now()
			req := agent.Request{Target: agent.Target{Route: "codex"}, Folder: folder, Messages: []agent.Message{{Role: "user", Content: "test"}}}
			result, err := peer.runCodex(req, func(agent.Progress) { t.Fatal("published content following invalid image") })
			wantErr := errReturnedImage
			if scenario == "rerouted" {
				wantErr = errRerouted
			}
			if err != wantErr || time.Since(start) >= 1500*time.Millisecond || strings.Count(requests.String(), "\n") != 2 {
				t.Fatalf("error or side effect after invalid image: %v, writes=%d", err, strings.Count(requests.String(), "\n"))
			}
			if scenario == "after-image" || scenario == "before-ack" || scenario == "rerouted" {
				if result.Metrics.Requests != 1 || result.InputTokens != 100 || result.OutputTokens != 21 || result.Metrics.CacheRead == nil || *result.Metrics.CacheRead != 60 {
					t.Fatalf("lost usage: %+v", result)
				}
			} else if result.Metrics.Requests != 0 || result.Metrics.InputKnown || result.Metrics.OutputKnown {
				t.Fatalf("credited a foreign or out-of-bounds receipt: %+v", result)
			}
		})
	}
}
