package agents

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"fewpeers/internal/agent"
)

// Inspect the actual wire representation consumed by previews and snapshots.
type historyDetailWire struct {
	Index    int
	Steps    []string
	Pictures []agent.Material
	Missing  int
}

func inspectHistory(t *testing.T, item agent.Session) []historyDetailWire {
	t.Helper()
	raw, err := json.Marshal(item)
	if err != nil || bytes.Contains(raw, []byte("private-fixture")) || strings.Contains(item.Preview, samplePNG) {
		t.Fatal("exposed a private field or carried image bytes in a quotation")
	}
	var wire struct{ Details []historyDetailWire }
	if json.Unmarshal(raw, &wire) != nil {
		t.Fatal("invalid history")
	}
	return wire.Details
}

func TestCodexHistoryShowsAnswersWithPublicSteps(t *testing.T) {
	folder := t.TempDir()
	thread := checkpointCodexThread(folder, "", "")
	thread["turns"].([]object)[0]["items"] = []object{
		{"type": "userMessage", "content": []object{{"type": "text", "text": "问题"}}},
		{"type": "agentMessage", "phase": "commentary", "text": "核对项目"},
		{"type": "reasoning", "summary": []string{"选取公开资料"}, "content": []string{"private-fixture"}, "text": "private-fixture"},
		{"type": "commandExecution", "command": "private-fixture", "aggregatedOutput": "private-fixture", "status": "completed"},
		{"type": "mcpToolCall", "tool": "search_files", "arguments": "private-fixture", "result": "private-fixture", "status": "failed"},
		{"type": "agentMessage", "phase": "partial_answer", "text": "中间结论"},
		{"type": "agentMessage", "phase": "commentary", "text": "private-fixture", "moderation": object{"display": object{"mode": "hide"}}},
		{"type": "agentMessage", "phase": "final_answer", "text": "private-fixture", "moderation": object{"display": object{"mode": "block"}}},
		{"type": "agentMessage", "phase": "final_answer", "text": "完整回答"},
		{"type": "userMessage", "content": []object{{"type": "text", "text": "下一问"}}},
		{"type": "agentMessage", "text": "无标记的段落"},
		{"type": "agentMessage", "text": "仍是答案"},
	}
	peer, _ := checkpointPeer(t, checkpointRPC(1, object{"thread": thread}))
	item, err := peer.readCodex(agent.Session{Target: agent.Target{Route: "codex"}, NativeID: "session-test"}, folder)
	if err != nil {
		t.Fatal(err)
	}
	want := []agent.Message{{Role: "user", Content: "问题"}, {Role: "assistant", Content: "完整回答"}, {Role: "user", Content: "下一问"}, {Role: "assistant", Content: "无标记的段落\n\n仍是答案"}}
	if !slices.Equal(item.Messages, want) || strings.Contains(item.Preview, "核对项目") || strings.Contains(item.Preview, "中间结论") || !strings.Contains(item.Preview, "完整回答") {
		t.Fatalf("progress was treated as a reply or an untagged answer was lost: %d messages", len(item.Messages))
	}
	details := inspectHistory(t, item)
	if len(details) != 1 || details[0].Index != 1 {
		t.Fatal("steps did not belong to the first answer")
	}
	steps := strings.Join(details[0].Steps, " ")
	for _, text := range []string{"核对项目", "选取公开资料", "命令", "已完成", "search_files", "失败", "中间结论"} {
		if !strings.Contains(steps, text) || strings.Contains(item.Preview, text) {
			t.Fatal("missing or quoted public step", text)
		}
	}
}

func TestCodexHistoryWithoutTerminalAnswer(t *testing.T) {
	folder := t.TempDir()
	thread := checkpointCodexThread(folder, "", "")
	thread["turns"].([]object)[0]["items"] = []object{
		{"type": "userMessage", "content": []object{{"type": "text", "text": "问题"}}},
		{"type": "agentMessage", "phase": "commentary", "text": "进行中"},
		{"type": "agentMessage", "phase": "partial_answer", "text": "未完的回答"},
		{"type": "userMessage", "content": []object{{"type": "text", "text": "下一问"}}},
		{"type": "agentMessage", "phase": "commentary", "text": "正在查阅"},
	}
	peer, _ := checkpointPeer(t, checkpointRPC(1, object{"thread": thread}))
	item, err := peer.readCodex(agent.Session{Target: agent.Target{Route: "codex"}, NativeID: "session-test"}, folder)
	if err != nil {
		t.Fatal(err)
	}
	parts := inspectHistory(t, item)
	if len(item.Messages) != 3 || item.Messages[1].Content != "未完的回答" || len(parts) != 2 || parts[1].Index != 2 ||
		!strings.Contains(strings.Join(parts[1].Steps, ""), "正在查阅") || strings.Contains(item.Preview, "正在查阅") {
		t.Fatal("lost partial content or fabricated a final answer for an unfinished turn")
	}
}

func TestCodexHistoryValidatedInlineAndDeferredPictures(t *testing.T) {
	folder := t.TempDir()
	thread := checkpointCodexThread(folder, "", "")
	url := "data:image/png;base64," + samplePNG
	thread["turns"].([]object)[0]["items"] = []object{
		{"type": "userMessage", "id": "question", "content": []object{
			{"type": "text", "text": "比较图片"}, {"type": "image", "url": url}, {"type": "image", "fileId": "private-fixture"},
			{"type": "image", "url": "https://private-fixture.invalid/test"}, {"type": "localImage", "path": "private-fixture"},
		}},
		{"type": "imageGeneration", "id": "generated", "status": "completed", "fileId": "private-fixture", "savedPath": "private-fixture"},
		{"type": "imageGeneration", "id": "broken", "status": "completed", "result": "AAAA"},
		{"type": "agentMessage", "phase": "final_answer", "text": "已对照"},
	}
	peer, requests := checkpointPeer(t, checkpointRPC(1, object{"thread": thread}), checkpointRPC(2, object{"result": samplePNG}), checkpointRPC(3, object{"url": url}))
	item, err := peer.readCodex(agent.Session{Target: agent.Target{Route: "codex"}, NativeID: "session-test"}, folder)
	if err != nil {
		t.Fatal(err)
	}
	details := inspectHistory(t, item)
	if len(details) != 2 || details[0].Index != 0 || details[0].Missing != 2 || len(details[0].Pictures) != 2 || details[1].Index != 1 || details[1].Missing != 1 || len(details[1].Pictures) != 1 {
		t.Fatal("missing pictures or attached an untrusted source")
	}
	for _, d := range details {
		for _, picture := range d.Pictures {
			if picture.Kind != "image" || picture.Image != url || picture.Path != "" {
				t.Fatal("unsafe picture")
			}
		}
	}
	commands := requests.String()
	if strings.Count(commands, "thread/images/read") != 2 || !strings.Contains(commands, `"index":2,"itemId":"question","threadId":"session-test","turnId":"v1"`) ||
		!strings.Contains(commands, `"index":0,"itemId":"generated","threadId":"session-test","turnId":"v1"`) || strings.Contains(commands, "private-fixture") {
		t.Fatal("unexpected history lookup")
	}
}

func TestACPHistoryStepsAndPicturesPreserveCheckpoint(t *testing.T) {
	replay := transcript{id: "sample"}
	picture := object{"type": "image", "data": samplePNG, "mimeType": "image/png"}
	updates := []object{
		{"sessionUpdate": "user_message_chunk", "content": picture},
		{"sessionUpdate": "agent_thought_chunk", "content": object{"type": "text", "text": "private-fixture"}},
		{"sessionUpdate": "tool_call", "toolCallId": "read-1", "kind": "read", "rawInput": "private-fixture", "title": "private-fixture", "status": "pending"},
		{"sessionUpdate": "tool_call_update", "toolCallId": "read-1", "status": "completed", "rawOutput": "private-fixture"},
		{"sessionUpdate": "agent_message_chunk", "content": object{"type": "text", "text": "看到"}},
		{"sessionUpdate": "agent_message_chunk", "content": picture},
	}
	for _, update := range updates {
		if err := replay.update("session/update", object{"sessionId": replay.id, "update": update}); err != nil {
			t.Fatal(err)
		}
	}
	want := advance(advance("", "user_message_chunk", imageMarker(picture)), "agent_message_chunk", "看到"+imageMarker(picture))
	if replay.checkpoint() != want {
		t.Fatal("display details changed the replay checkpoint")
	}
	var item agent.Session
	replay.history.store(&item, "AI")
	details := inspectHistory(t, item)
	if len(details) != 2 || details[0].Index != 0 || len(details[0].Pictures) != 1 || details[1].Index != 1 || len(details[1].Pictures) != 1 ||
		!strings.Contains(strings.Join(details[1].Steps, ""), "读取文件 · 已完成") || strings.Contains(item.Preview, "读取") {
		t.Fatal("missing ACP public action or picture")
	}
}

func TestPiHistoryToolPhaseAndInlinePictures(t *testing.T) {
	manager, req := fixture(t, "pi", "")
	path := fixturePiPath(manager.home, req.Folder, "session-test")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	picture := object{"type": "image", "data": samplePNG, "mimeType": "image/png"}
	var body bytes.Buffer
	enc := json.NewEncoder(&body)
	for _, row := range []object{
		{"type": "session", "version": 3, "id": "session-test", "cwd": req.Folder},
		{"type": "message", "id": "q", "message": object{"role": "user", "content": []object{picture}}},
		{"type": "message", "id": "a", "parentId": "q", "message": object{"role": "assistant", "stopReason": "toolUse", "content": []object{
			{"type": "text", "text": "让我查看"}, {"type": "toolCall", "name": "read_notes", "arguments": "private-fixture"}, {"type": "thinking", "thinking": "private-fixture"},
		}}},
		{"type": "message", "id": "r", "parentId": "a", "message": object{"role": "toolResult", "content": "private-fixture"}},
		{"type": "message", "id": "z", "parentId": "r", "message": object{"role": "assistant", "provider": "a", "model": "test-model", "stopReason": "stop", "content": []object{picture, {"type": "text", "text": "图片说明"}}}},
	} {
		if err := enc.Encode(row); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(path, body.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	list, _, err := manager.List(t.Context(), "pi", req.Folder)
	if err != nil || len(list) != 1 || len(inspectHistory(t, list[0])) != 0 {
		t.Fatal("Pi list exposed a transcript", err)
	}
	item, err := manager.Read(t.Context(), list[0], req.Folder)
	if err != nil {
		t.Fatal(err)
	}
	details := inspectHistory(t, item)
	if len(item.Messages) != 2 || strings.Contains(item.Preview, "让我查看") || len(details) != 2 || len(details[0].Pictures) != 1 || len(details[1].Pictures) != 1 ||
		!strings.Contains(strings.Join(details[1].Steps, ""), "read_notes") || !strings.Contains(strings.Join(details[1].Steps, ""), "让我查看") {
		t.Fatal("Pi tool progress became an answer, lost pictures or missing steps")
	}
}

func TestHistoryDetailBoundsAndIndices(t *testing.T) {
	folder := t.TempDir()
	thread := checkpointCodexThread(folder, "", "")
	items := []object{}
	for i := 0; i < 270; i++ {
		rows := []object{
			{"type": "userMessage", "content": []object{{"type": "text", "text": fmt.Sprintf("问题 %d", i)}}},
			{"type": "agentMessage", "phase": "commentary", "text": fmt.Sprintf("步骤 %d ", i) + strings.Repeat("字", 1800)},
			{"type": "agentMessage", "phase": "final_answer", "text": fmt.Sprintf("答案 %d", i)},
			{"type": "imageGeneration", "status": "completed", "result": samplePNG},
		}
		items = append(items, rows...)
	}
	thread["turns"].([]object)[0]["items"] = items
	peer, _ := checkpointPeer(t, checkpointRPC(1, object{"thread": thread}))
	peer.out.Buffer(make([]byte, 1024), 4<<20)
	item, err := peer.readCodex(agent.Session{Target: agent.Target{Route: "codex"}, NativeID: "session-test"}, folder)
	if err != nil {
		t.Fatal(err)
	}
	details := inspectHistory(t, item)
	pictures, stepRunes := 0, 0
	for _, d := range details {
		if d.Index < 0 || d.Index >= len(item.Messages) || item.Messages[d.Index].Role != "assistant" {
			t.Fatal("misaligned detail after clipping")
		}
		pictures += len(d.Pictures)
		stepRunes += len([]rune(strings.Join(d.Steps, "")))
	}
	if len(item.Messages) != 512 || !item.Truncated || len(details) == 0 || pictures != agent.MaxFiles || stepRunes > 24000 || stepRunes == 0 ||
		!strings.Contains(strings.Join(details[len(details)-1].Steps, ""), "步骤 269 ") || details[len(details)-1].Index != 511 {
		t.Fatal("invalid display bounds or stale index after clipping")
	}
}

func TestHistoryPictureLimitsCountOnlyAvailableImages(t *testing.T) {
	var h visibleHistory
	var row []historyImage
	// Unsupported URLs and malformed data should not displace a usable
	// picture in this same answer. A broken provider is bounded as well.
	for range agent.MaxFiles {
		row = append(row, historyImage{}, historyImage{data: "not-base64"})
	}
	row = append(row, historyImage{data: samplePNG})
	reads := 0
	for range 30 {
		row = append(row, historyImage{read: func() string { reads++; return "" }})
	}
	h.add("assistant", strings.Repeat("〔图片〕", len(row)), row...)
	var item agent.Session
	h.store(&item, "Codex")
	if len(item.Details) != 1 || len(item.Details[0].Pictures) != 1 || item.Details[0].Missing != len(row)-1 || reads > agent.MaxFiles*2 {
		t.Fatalf("lost a valid picture or made too many requests, reads=%d", reads)
	}
}

func TestHistoryPictureByteBudget(t *testing.T) {
	var large bytes.Buffer
	encoder := png.Encoder{CompressionLevel: png.NoCompression}
	if err := encoder.Encode(&large, image.NewGray(image.Rect(0, 0, 3072, 1024))); err != nil {
		t.Fatal(err)
	}
	data := base64.StdEncoding.EncodeToString(large.Bytes())
	if large.Len() > agent.MaxImageBytes || large.Len()*3 < agent.MaxImageBatch {
		t.Fatal("invalid fixture")
	}
	var h visibleHistory
	photo := historyImage{data: data}
	h.add("user", "两张", photo, photo)
	h.add("assistant", "一张", photo)
	var item agent.Session
	h.store(&item, "Codex")
	if len(item.Details) != 2 || len(item.Details[1].Pictures) != 1 || len(item.Details[0].Pictures) != 1 || item.Details[0].Missing != 1 {
		t.Fatal("the two latest pictures must fit with one earlier picture omitted")
	}
}

func TestImportedMessagePrioritizesNewestInlinePictures(t *testing.T) {
	for _, route := range []string{"pi", "codex"} {
		for _, damaged := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/damaged=%v", route, damaged), func(t *testing.T) {
				var parts []any
				var valid []string
				add := func(data string) {
					url := "data:image/png;base64," + data
					if route == "pi" {
						parts = append(parts, object{"type": "image", "data": data, "mimeType": "image/png"})
					} else {
						parts = append(parts, object{"type": "image", "url": url})
					}
				}
				if damaged {
					for range maxHistoryImageAttempts {
						add("AAAA")
					}
				}
				n := agent.MaxFiles + 1
				if damaged {
					n = 1
				}
				for i := range n {
					data := acpHistoryTestPNG(t, i+1, 1)
					add(data)
					valid = append(valid, "data:image/png;base64,"+data)
				}
				var item agent.Session
				if route == "pi" {
					folder := t.TempDir()
					var data bytes.Buffer
					enc := json.NewEncoder(&data)
					if err := enc.Encode(object{"type": "session", "version": 3, "id": "fixture", "cwd": folder}); err != nil {
						t.Fatal(err)
					}
					if err := enc.Encode(object{"type": "message", "id": "q", "message": object{"role": "user", "content": parts}}); err != nil {
						t.Fatal(err)
					}
					var err error
					item, err = decodePiSession(t.Context(), &data, folder, "test_fixture.jsonl", "", true)
					if err != nil {
						t.Fatal(err)
					}
				} else {
					var h visibleHistory
					var peer peerProcess
					peer.codexHistory(&h, "thread", "turn", []any{object{"type": "userMessage", "content": parts}})
					h.store(&item, "Codex")
				}
				want := valid[max(0, len(valid)-agent.MaxFiles):]
				if len(item.Details) != 1 || len(item.Details[0].Pictures) != len(want) || item.Details[0].Missing != len(parts)-len(want) {
					t.Fatalf("lost recent picture or omitted a missing marker (%d parts)", len(parts))
				}
				for i, pic := range item.Details[0].Pictures {
					if pic.Image != want[i] {
						t.Fatalf("picture %d is not in the latest sequence", i)
					}
				}
			})
		}
	}
}
