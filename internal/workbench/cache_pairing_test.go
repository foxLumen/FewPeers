package workbench

import (
	"encoding/json"
	"testing"

	"fewpeers/internal/agent"
)

func TestCachePairingPersistsWithRetry(t *testing.T) {
	dir := t.TempDir()
	store := mustOpen(t, dir)
	var total agent.Result
	read, extra := 5, 80
	agent.AddUsage(&total, agent.Result{InputTokens: 20, Metrics: agent.Metrics{InputKnown: true, CacheRead: &read}}, false)
	agent.AddUsage(&total, agent.Result{Metrics: agent.Metrics{CacheRead: &extra}}, true)
	total.Metrics.Requests = 2
	err := store.change(func(st *State) error {
		reply := Reply{ID: "a", Target: ds, Status: "done", Text: "ok", InputTokens: total.InputTokens, Metrics: total.Metrics}
		turn := Turn{ID: "t", Prompt: "hi", Replies: []Reply{reply}}
		turn.rememberUsage(&reply, false)
		st.Chats = []Chat{{ID: "c", ProjectID: st.Projects[0].ID, Title: "历史记录", Turns: []Turn{turn}}}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	store.Close()
	turn := mustOpen(t, dir).State().Chats[0].Turns[0]
	for _, metrics := range []agent.Metrics{turn.Replies[0].Metrics, turn.PriorUsage[0].Metrics} {
		if metrics.CacheRead == nil || *metrics.CacheRead != 85 || metrics.PairedInput != 20 || metrics.UnpairedRead != 80 {
			t.Errorf("lost partial usage after restart: %+v", metrics)
		}
	}
	// A partial receipt still needs to explain which counts lack an input.
	if validMetrics(20, 0, agent.Metrics{Partial: true, Requests: 2, CacheRead: &extra}) {
		t.Error("accepted more paired reads than the total input")
	}
}

func TestInvalidCachePairingRejected(t *testing.T) {
	for _, sample := range []string{
		`{"cacheRead":1,"pairedInput":-1}`,
		`{"cacheRead":1,"pairedInput":21}`,
		`{"cacheRead":15,"pairedInput":10}`,
		`{"cacheRead":10,"pairedInput":20,"cacheWrite":15}`,
		`{"pairedInput":10}`,
		`{"cacheRead":3,"pairedInput":10,"pairedRead":4}`,
		`{"cacheRead":3,"pairedInput":2,"pairedRead":3}`,
		`{"cacheRead":3,"pairedInput":10,"pairedRead":3,"unsplitWithRead":18}`,
		`{"cacheWrite":2,"unsplitWithWrite":-1}`,
		`{"cacheRead":10,"unpairedRead":11}`,
		`{"cacheWrite":5,"unpairedWrite":-1}`,
		`{"uncached":5,"unpairedUncached":6}`,
	} {
		var metrics agent.Metrics
		if err := json.Unmarshal([]byte(sample), &metrics); err != nil {
			t.Fatal(err)
		}
		if validMetrics(20, 0, metrics) {
			t.Errorf("accepted impossible pairing: %s", sample)
		}
	}
}
