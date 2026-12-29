package agent

import (
	"encoding/json"
	"testing"
)

func TestHistoryMessagesSurviveRoundTrip(t *testing.T) {
	var item Session
	if err := json.Unmarshal([]byte(`{"messages":[{"role":"user","content":"question"},{"role":"assistant","content":"answer"}],"truncated":true}`), &item); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(item)
	var got struct {
		Messages  []Message
		Truncated bool
	}
	if err := json.Unmarshal(data, &got); err != nil || !got.Truncated || len(got.Messages) != 2 || got.Messages[1].Role != "assistant" {
		t.Fatalf("lost history %s", data)
	}
}
