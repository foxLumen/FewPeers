package agents

import (
	"slices"
	"strings"
	"testing"

	"fewpeers/internal/agent"
)

func TestCodexCommentaryDoesNotBecomeAnAnswer(t *testing.T) {
	folder := t.TempDir()
	event := func(method string, params object) object {
		params["threadId"] = "session-test"
		params["turnId"] = "v2"
		return object{"method": method, "params": params}
	}
	message := func(method, id, phase, text string) object {
		return event("item/"+method, object{"item": object{"id": id, "type": "agentMessage", "phase": phase, "text": text}})
	}
	delta := func(id, text string) object {
		return event("item/agentMessage/delta", object{"itemId": id, "delta": text})
	}
	other := message("started", "final", "commentary", "")
	obj(other["params"])["turnId"] = "v1"
	hidden := message("started", "private", "commentary", "")
	obj(obj(hidden["params"])["item"])["moderation"] = object{"display": object{"mode": "hide"}}
	peer, _ := checkpointPeer(t,
		checkpointRPC(1, checkpointCodexOpened(checkpointCodexThread(folder, "", ""))),
		message("started", "progress", "commentary", ""),
		delta("progress", "查看"),
		checkpointRPC(2, object{"turn": object{"id": "v2"}}),
		delta("progress", "资料"),
		hidden,
		delta("private", "private-fixture"),
		message("completed", "private", "commentary", "private-fixture"),
		message("completed", "progress", "commentary", "查看资料"),
		message("completed", "progress", "commentary", "查看资料"),
		message("completed", "complete", "commentary", "开始核算"),
		message("completed", "complete", "commentary", "开始核算"),
		event("thread/tokenUsage/updated", object{"tokenUsage": object{"last": object{"inputTokens": 70, "outputTokens": 42, "cachedInputTokens": 50}, "total": object{"totalTokens": 112}}}),
		other,
		delta("final", "未标记"),
		message("completed", "final", "", "未标记"),
		message("started", "final2", "final_answer", ""),
		delta("final2", "答"),
		delta("final2", "案"),
		message("completed", "final2", "final_answer", "答案"),
		event("turn/completed", object{"turn": object{"id": "v2", "status": "completed"}}),
	)
	var answer, actions []string
	q := agent.Request{Target: agent.Target{Route: "codex"}, Folder: folder, Messages: []agent.Message{{Role: "user", Content: "问题"}}}
	result, err := peer.runCodex(q, func(progress agent.Progress) {
		if progress.Delta != "" {
			answer = append(answer, progress.Delta)
		}
		if progress.Action != "" {
			actions = append(actions, progress.Action)
		}
	})
	if err != nil || !slices.Equal(answer, []string{"未标记", "答", "案"}) || len(actions) != 2 ||
		!strings.Contains(actions[0], "查看资料") || !strings.Contains(actions[1], "开始核算") {
		t.Fatalf("commentary was streamed or duplicated, or answer was buffered: answer=%q actions=%q err=%v", answer, actions, err)
	}
	if result.InputTokens != 70 || result.OutputTokens != 42 || result.Metrics.Requests != 1 || result.Metrics.CacheRead == nil || *result.Metrics.CacheRead != 50 {
		t.Fatal("classifying content changed token usage")
	}
}
