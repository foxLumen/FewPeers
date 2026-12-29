package agents

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"fewpeers/internal/agent"
)

func TestHistoryMessagesFromSources(t *testing.T) {
	for _, route := range []string{"codex", "antigravity", "cursor", "grok", "pi"} {
		t.Run(route, func(t *testing.T) {
			manager, req := fixture(t, route, "")
			question, answer := "问题", "已有回答"
			if route == "pi" {
				path := fixturePiPath(manager.home, req.Folder, "session-test")
				if err := writePiSession(path, req.Folder, "session-test", "step-1"); err != nil {
					t.Fatal(err)
				}
				question, answer = "visible question", "visible answer"
			}
			list, _, err := manager.List(t.Context(), route, req.Folder)
			if err != nil || len(list) != 1 {
				t.Fatal("history list", err)
			}
			listed, _ := json.Marshal(list)
			if strings.Contains(string(listed), answer) || strings.Contains(string(listed), "messages") {
				t.Fatal("history list disclosed body")
			}
			opened, err := manager.Read(t.Context(), list[0], req.Folder)
			if err != nil || opened.Version == "" {
				t.Fatal("read", err)
			}
			want := []agent.Message{{Role: "user", Content: question}, {Role: "assistant", Content: answer}}
			for round := 1; round <= 2; round++ {
				raw, _ := json.Marshal(opened)
				var body struct{ Messages []agent.Message }
				if err := json.Unmarshal(raw, &body); err != nil || !reflect.DeepEqual(body.Messages, want) {
					t.Fatalf("read %d: expected only visible messages in source order, got %+v", round, body.Messages)
				}
				if !strings.Contains(opened.Preview, question) || !strings.Contains(opened.Preview, answer) {
					t.Fatal("missing text for transfer")
				}
				if round == 1 {
					opened, err = manager.Read(t.Context(), opened, req.Folder)
					if err != nil {
						t.Fatal(err)
					}
				}
			}
			assertNoPrompt(t, req)
		})
	}
}

func TestHistoryPreviewBoundaries(t *testing.T) {
	var replay transcript
	replay.id = "sample"
	update := func(role, text string) {
		t.Helper()
		content := object{"type": "text", "text": text}
		params := object{"sessionId": replay.id, "update": object{"sessionUpdate": role, "content": content}}
		if err := replay.update("session/update", params); err != nil {
			t.Fatal(err)
		}
	}
	update("user_message_chunk", "开头")
	update("user_message_chunk", "\n\nAI\n仍是用户文字")
	update("agent_thought_chunk", "不应展示")
	update("agent_message_chunk", "回答")
	update("agent_message_chunk", "续写")
	want := advance(advance("", "user_message_chunk", "开头\n\nAI\n仍是用户文字"), "agent_message_chunk", "回答续写")
	if replay.checkpoint() != want {
		t.Fatal("ACP checkpoint changed when chunks were split")
	}
	var item agent.Session
	replay.history.store(&item, "AI")
	if !reflect.DeepEqual(item.Messages, []agent.Message{{Role: "user", Content: "开头\n\nAI\n仍是用户文字"}, {Role: "assistant", Content: "回答续写"}}) {
		t.Fatalf("unexpected chunk grouping %+v", item.Messages)
	}
	update("user_message_chunk", "中间")
	update("agent_message_chunk", "过早"+strings.Repeat("🍵", 60001)+"最后")
	if replay.checkpoint() == "" {
		t.Fatal("preview clipping should not change the ACP completion status")
	}
	replay.history.store(&item, "AI")
	if !item.Truncated || len(item.Messages) != 1 || item.Messages[0].Role != "assistant" ||
		!strings.HasSuffix(item.Messages[0].Content, "最后") || strings.Contains(item.Messages[0].Content, "过早") ||
		strings.Contains(item.Preview, "中间") || !strings.Contains(item.Preview, "仅展示最近部分") ||
		len([]rune(item.Preview)) > 60020 || strings.Contains(item.Preview, "�") {
		t.Fatal("display clipping lost roles, leaked preceding text or split a Unicode character")
	}
	for i := 0; i < 900; i++ {
		update("user_message_chunk", "短")
		update("agent_message_chunk", "好")
	}
	replay.checkpoint()
	replay.history.store(&item, "AI")
	if !item.Truncated || len(item.Messages) != 512 || item.Messages[511].Content != "好" {
		t.Fatal("very long transcript retained unbounded messages")
	}
}
