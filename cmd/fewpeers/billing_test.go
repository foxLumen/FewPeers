package main

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"fewpeers/internal/agent"
	"fewpeers/internal/workbench"
)

type billingCall struct {
	url, authorization, model, prompt string
}

// The first two requests cannot complete until both have reached the transport.
// Send a distinct result per credential to detect A/B swaps even when the set
// of outgoing headers looks correct. No request ever leaves this process.
type billingTransport struct {
	mu         sync.Mutex
	calls      []billingCall
	overlap    chan struct{}
	failFirstB bool
}

func (w *billingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	defer req.Body.Close()
	var body struct {
		Model    string
		Messages []struct{ Content string }
	}
	if req.Method != http.MethodPost || len(req.Header.Values("Authorization")) != 1 ||
		json.NewDecoder(req.Body).Decode(&body) != nil || len(body.Messages) == 0 {
		return nil, errors.New("malformed request")
	}
	call := billingCall{req.URL.String(), req.Header.Get("Authorization"), body.Model, body.Messages[len(body.Messages)-1].Content}
	w.mu.Lock()
	w.calls = append(w.calls, call)
	n := len(w.calls)
	if n == 2 {
		close(w.overlap)
	}
	w.mu.Unlock()

	if n <= 2 {
		select {
		case <-w.overlap:
		case <-req.Context().Done():
			return nil, req.Context().Err()
		case <-time.After(3 * time.Second):
			return nil, errors.New("expected concurrent requests")
		}
		if w.failFirstB && call.authorization == "Bearer fixture-B" {
			return &http.Response{StatusCode: http.StatusPaymentRequired, Body: http.NoBody}, nil
		}
	}
	text := map[string]string{
		"Bearer fixture-A": "answer-A", "Bearer fixture-B": "answer-B",
		"Bearer fixture-C": "review-C", "Bearer fixture-D": "handoff-D",
	}[call.authorization]
	if text == "" {
		return nil, errors.New("unrecognized test credential")
	}
	payload := `{"choices":[{"message":{"content":"` + text + `"},"finish_reason":"stop"}]}`
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(payload))}, nil
}

func (w *billingTransport) snapshot() []billingCall {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.calls)
}

func TestNamedAccountBillingAcrossRoles(t *testing.T) {
	const deepseek = "https://api.deepseek.com/chat/completions"
	for _, tc := range []struct {
		name, judgeRoute, judgeURL string
		retry                      bool
	}{
		{"planned-review", "deepseek", deepseek, false},
		{"retry-then-manual-review", "glm", "https://open.bigmodel.cn/api/paas/v4/chat/completions", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := &billingTransport{overlap: make(chan struct{}), failFirstB: tc.retry}
			old := http.DefaultTransport
			http.DefaultTransport = w
			t.Cleanup(func() { http.DefaultTransport = old })
			b, _, _ := newTestBridge(t)
			project := b.store.State().Projects[0].ID
			account := func(route, label string) agent.Target {
				target := agent.Target{Route: route, Model: "same-model", AccountID: strings.Repeat(strings.ToLower(label), 32)}
				invoke(t, b, "key.set", data{"route": route, "accountID": target.AccountID, "key": "fixture-" + label})
				invoke(t, b, "target.save", data{"target": target, "name": label, "makeDefault": label == "A"})
				return target
			}
			// All legacy slots and the default account must be ignored.
			for _, route := range []string{"deepseek", "glm", "gemini"} {
				invoke(t, b, "key.set", data{"route": route, "key": "fixture-legacy"})
			}
			a, beta := account("deepseek", "A"), account("deepseek", "B")
			judge, recipient := account(tc.judgeRoute, "C"), account("gemini", "D")
			send := workbench.Send{ProjectID: project, Prompt: "same-question", Targets: []agent.Target{a, beta}, Review: &workbench.ReviewPlan{Target: judge, Criteria: "check-both"}}
			id := invoke(t, b, "chat.send", send)["id"].(string)
			b.service.Wait()
			turn := b.store.State().Chats[0].Turns[0]
			if tc.retry {
				if len(w.snapshot()) != 2 || turn.Judge != nil || turn.Replies[1].Status != "failed" || turn.Replies[1].Target != beta {
					t.Fatal("quota error must not trigger fallback, auto-retry or review")
				}
				invoke(t, b, "chat.retry", data{"chatID": id, "replyID": turn.Replies[1].ID})
				b.service.Wait()
				got := w.snapshot()
				if len(got) != 3 || got[2] != (billingCall{deepseek, "Bearer fixture-B", "same-model", "same-question"}) {
					t.Fatal("retry must send exactly once to B")
				}
				turn = b.store.State().Chats[0].Turns[0]
				review := workbench.Review{ChatID: id, TurnID: turn.ID, Target: judge, Criteria: "check-both",
					ExpectedReplies: []string{turn.Replies[0].ID, turn.Replies[1].ID}}
				invoke(t, b, "chat.review", review)
				b.service.Wait()
				turn = b.store.State().Chats[0].Turns[0]
			}
			if turn.Replies[0].Target != a || turn.Replies[0].Text != "answer-A" || turn.Replies[1].Target != beta || turn.Replies[1].Text != "answer-B" ||
				turn.Judge == nil || turn.Judge.Target != judge || turn.Judge.Status != "done" || turn.Judge.Text != "review-C" {
				t.Fatal("response attributed to wrong account")
			}
			invoke(t, b, "chat.send", workbench.Send{ProjectID: project, SourceID: id, Context: turn.Replies[1].Text, Prompt: "continue-B", Targets: []agent.Target{recipient}})
			b.service.Wait()
			child := b.store.State().Chats[1]
			reply := child.Turns[0].Replies[0]
			if child.SourceID != id || reply.Target != recipient || reply.Status != "done" || reply.Text != "handoff-D" {
				t.Fatal("handoff changed account or lost source")
			}
			calls := w.snapshot()
			want := 4
			if tc.retry {
				want++
			}
			if len(calls) != want {
				t.Fatalf("expected %d calls, got %d", want, len(calls))
			}
			if calls[0].authorization == "Bearer fixture-B" {
				calls[0], calls[1] = calls[1], calls[0]
			}
			if calls[0] != (billingCall{deepseek, "Bearer fixture-A", "same-model", "same-question"}) || calls[1] != (billingCall{deepseek, "Bearer fixture-B", "same-model", "same-question"}) {
				t.Fatal("wrong credentials, endpoint or payload for parallel answers")
			}
			review, forward := calls[want-2], calls[want-1]
			if review.url != tc.judgeURL || review.authorization != "Bearer fixture-C" || review.model != "same-model" ||
				!strings.Contains(review.prompt, "answer-A") || !strings.Contains(review.prompt, "answer-B") || !strings.Contains(review.prompt, "check-both") {
				t.Fatal("review was not billed to the selected reviewer with both answers")
			}
			if forward.url != "https://generativelanguage.googleapis.com/v1beta/openai/chat/completions" || forward.authorization != "Bearer fixture-D" || forward.model != "same-model" ||
				!strings.Contains(forward.prompt, "answer-B") || !strings.Contains(forward.prompt, "continue-B") || strings.Contains(forward.prompt, "answer-A") || strings.Contains(forward.prompt, "review-C") {
				t.Fatal("handoff sent unselected material or used the wrong billing source")
			}
		})
	}
}
