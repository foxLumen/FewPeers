package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"fewpeers/internal/agent"
	"fewpeers/internal/workbench"
)

// Keep the whole exchange in process, including MCP discovery and cleanup.
type offlineTransport func(*http.Request) (*http.Response, error)

func (serve offlineTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Body != nil {
		defer req.Body.Close()
	}
	return serve(req)
}

func offline(t *testing.T, serve offlineTransport) {
	t.Helper()
	saved := http.DefaultTransport
	http.DefaultTransport = serve
	t.Cleanup(func() { http.DefaultTransport = saved })
}

func jsonResponse(body string) *http.Response {
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}
}

const completedAnswer = `{"choices":[{"message":{"content":"完成"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":3}}`

type pauseRead func()

func (pause pauseRead) Read([]byte) (int, error) { pause(); return 0, io.EOF }

func pauseExchange(t *testing.T) (pause, wait, release func()) {
	t.Helper()
	entered, resume := make(chan struct{}), make(chan struct{})
	release = sync.OnceFunc(func() { close(resume) })
	t.Cleanup(release)
	pause = func() { close(entered); <-resume }
	wait = func() {
		t.Helper()
		select {
		case <-entered:
		case <-time.After(3 * time.Second):
			t.Fatal("no exchange started")
		}
	}
	return
}

func namedAPI(t *testing.T, b *bridge, id, name string) agent.Target {
	t.Helper()
	target := agent.Target{Route: "deepseek", AccountID: id, Model: "test"}
	invoke(t, b, "key.set", data{"route": target.Route, "accountID": id, "key": "fixture-" + name})
	invoke(t, b, "target.save", data{"target": target, "name": name})
	return target
}

func TestPlannedReviewBindsOriginalCredential(t *testing.T) {
	for _, mode := range []string{"rotate", "restore", "second-reviewer", "remember", "rename", "other"} {
		t.Run(mode, func(t *testing.T) {
			b, _, _ := newTestBridge(t)
			project := b.store.State().Projects[0].ID
			judge := namedAPI(t, b, workID, "judge")
			other := namedAPI(t, b, homeID, "other")
			invoke(t, b, "key.set", data{"route": "glm", "key": "answer"})
			plan := &workbench.ReviewPlan{Target: judge}
			if mode == "second-reviewer" {
				plan = &workbench.ReviewPlan{Target: other, More: []agent.Target{judge}}
			}
			pause, wait, release := pauseExchange(t)
			var calls atomic.Int32
			expected := "Bearer fixture-judge"
			offline(t, func(req *http.Request) (*http.Response, error) {
				if req.Method == http.MethodGet {
					if mode != "rotate" || req.Header.Get("Authorization") != expected {
						t.Error("unexpected review catalog identity")
					}
					return jsonResponse(`{"data":[{"id":"test"}]}`), nil
				}
				if calls.Add(1) == 1 {
					pause()
				} else if req.Header.Get("Authorization") != expected {
					t.Error("review dispatched to a different credential")
				}
				return jsonResponse(completedAnswer), nil
			})
			chat := invoke(t, b, "chat.send", workbench.Send{ProjectID: project, Prompt: "first", Targets: []agent.Target{{Route: "glm", Model: "test"}}, Review: plan})
			wait()
			set := func(id, key string) {
				invoke(t, b, "key.set", data{"route": "deepseek", "accountID": id, "key": key, "remembered": true})
			}
			switch mode {
			case "rotate", "second-reviewer":
				set(workID, "replacement")
			case "restore":
				set(workID, "")
				set(workID, "fixture-judge")
			case "remember":
				set(workID, "fixture-judge")
			case "rename":
				invoke(t, b, "target.save", data{"target": judge, "name": "改名"})
			case "other":
				set(homeID, "replacement")
			}
			release()
			b.service.Wait()
			turn := b.store.State().Chats[0].Turns[0]
			answer := turn.Replies[0]
			if answer.Status != "done" || answer.Text != "完成" || answer.InputTokens != 10 || answer.OutputTokens != 3 {
				t.Fatalf("independent answer lost: %+v", answer)
			}
			if mode == "rotate" || mode == "restore" || mode == "second-reviewer" {
				if calls.Load() != 1 || turn.Judge != nil || len(turn.ExtraJudges) > 0 || turn.RequestedJudge == nil {
					t.Fatalf("invitation dispatched after credential change: calls=%d", calls.Load())
				}
			} else if calls.Load() != 2 || turn.Judge == nil || turn.Judge.Status != "done" {
				t.Fatal("unrelated update invalidated review")
			}
			if mode == "rotate" {
				expected = "Bearer replacement"
				// The model selector refreshes the new credential's catalog before
				// dispatch. The previously authorized invitation stays cancelled.
				if _, err := b.models(project, "", judge); err != nil {
					t.Fatal(err)
				}
				invoke(t, b, "chat.review", workbench.Review{ChatID: chat["id"].(string), TurnID: turn.ID, Target: judge,
					ExpectedReplies: []string{answer.ID}})
				b.service.Wait()
				review := b.store.State().Chats[0].Turns[0].Judge
				if calls.Load() != 2 || review == nil || review.Status != "done" {
					t.Fatal("new explicit review did not receive the new grant")
				}
			}
		})
	}
}

func TestKeyRevocationStopsOnlyAffectedToolLoop(t *testing.T) {
	for _, mode := range []string{"rotate", "remove", "restore", "remember"} {
		t.Run(mode, func(t *testing.T) {
			b, _, _ := newTestBridge(t)
			project := b.store.State().Projects[0].ID
			first := namedAPI(t, b, workID, "first")
			second := namedAPI(t, b, homeID, "second")
			pause, wait, release := pauseExchange(t)
			pauseOther, waitOther, releaseOther := pauseExchange(t)
			var firstCalls, secondCalls atomic.Int32
			offline(t, func(req *http.Request) (*http.Response, error) {
				if req.Header.Get("Authorization") == "Bearer fixture-second" {
					secondCalls.Add(1)
					pauseOther()
					return jsonResponse(completedAnswer), nil
				}
				if firstCalls.Add(1) > 1 {
					return jsonResponse(completedAnswer), nil
				}
				pre := "data: " + `{"choices":[{"delta":{"content":"保留"}}],"usage":{"prompt_tokens":8,"completion_tokens":2,"cost_usd":0.01}}` + "\n\n"
				post := "data: " + `{"choices":[{"delta":{"tool_calls":[{"id":"a","type":"function","function":{"name":"calculate","arguments":"{\"expression\":\"1+1\"}"}}]},"finish_reason":"tool_calls"}]}` + "\n\ndata: [DONE]\n\n"
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(io.MultiReader(strings.NewReader(pre), pauseRead(pause), strings.NewReader(post)))}, nil
			})
			invoke(t, b, "chat.send", workbench.Send{ProjectID: project, Prompt: "first", Targets: []agent.Target{first, second}})
			wait()
			waitOther()
			set := func(key string) {
				invoke(t, b, "key.set", data{"route": "deepseek", "accountID": workID, "key": key, "remembered": true})
			}
			switch mode {
			case "rotate":
				set("replacement")
			case "remove":
				set("")
				invoke(t, b, "account.remove", data{"target": first})
			case "restore":
				set("")
				set("fixture-first")
			case "remember":
				set("fixture-first")
			}
			release()
			releaseOther()
			b.service.Wait()
			replies := b.store.State().Chats[0].Turns[0].Replies
			if secondCalls.Load() != 1 || replies[1].Status != "done" || replies[1].Text != "完成" {
				t.Fatal("independent account affected")
			}
			reply := replies[0]
			if mode == "remember" {
				if firstCalls.Load() != 2 || reply.Status != "done" || reply.InputTokens != 18 {
					t.Fatal("remember preference changed credential")
				}
			} else if firstCalls.Load() != 1 || reply.Status != "failed" || reply.Text != "保留" || len(reply.Actions) > 0 ||
				reply.Metrics.Requests != 1 || reply.InputTokens != 8 || reply.OutputTokens != 2 || reply.Metrics.CostUSD == nil || *reply.Metrics.CostUSD != 0.01 {
				t.Fatalf("unexpected dispatch or lost progress: calls=%d reply=%+v", firstCalls.Load(), reply)
			}
		})
	}
}

func TestTruncatedUsageSurvivesWithoutAutomaticReview(t *testing.T) {
	b, _, _ := newTestBridge(t)
	project := b.store.State().Projects[0].ID
	target := namedAPI(t, b, workID, "answer")
	judge := namedAPI(t, b, homeID, "judge")
	var calls atomic.Int32
	offline(t, func(req *http.Request) (*http.Response, error) {
		calls.Add(1)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`data: {"choices":[{"delta":{"content":"partial"},"finish_reason":"length"}]}

data: {"choices":[],"usage":{"prompt_tokens":100,"completion_tokens":21,"cost_usd":0.041}}

data: [DONE]

`))}, nil
	})
	invoke(t, b, "chat.send", workbench.Send{ProjectID: project, Prompt: "first", Targets: []agent.Target{target}, Review: &workbench.ReviewPlan{Target: judge}})
	b.service.Wait()
	turn := b.store.State().Chats[0].Turns[0]
	reply := turn.Replies[0]
	if calls.Load() != 1 || turn.Judge != nil || reply.Status != "failed" || reply.Text != "partial" || reply.InputTokens != 100 || reply.OutputTokens != 21 || reply.Metrics.CostUSD == nil || *reply.Metrics.CostUSD != 0.041 {
		t.Fatalf("truncated response lost status or usage: %+v", reply)
	}
}

func TestMCPRevocationWhileWaiting(t *testing.T) {
	for _, mode := range []string{"disable", "disable-only", "rotate", "remove", "scope", "pending", "in-flight", "cancel-first", "rename", "other"} {
		t.Run(mode, func(t *testing.T) {
			inFlight := mode == "in-flight" || mode == "cancel-first"
			out := &pipeEvents{ch: make(chan []byte, 24)}
			store, err := workbench.Open(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			b := newBridge(store, &recorder{}, out)
			defer b.close()
			project := store.State().Projects[0].ID
			other := invoke(t, b, "project.save", data{"name": "另一个项目"})["id"].(string)
			ext := agent.Extension{Name: "fixture", Kind: "http", URL: "https://example.invalid/mcp", Enabled: true}
			ext.ID = invoke(t, b, "extension.save", ext)["id"].(string)
			set := func(key string) { invoke(t, b, "extension.key", data{"id": ext.ID, "key": key}) }
			set("temporary")
			unrelated := agent.Extension{Name: "另一个", Kind: "http", URL: "https://example.invalid/other", Enabled: true, ProjectID: other}
			if mode == "other" {
				unrelated.ID = invoke(t, b, "extension.save", unrelated)["id"].(string)
			}
			invoke(t, b, "key.set", data{"route": "glm", "key": "example-model-token"})

			pause, wait, release := pauseExchange(t)
			defer release()
			var modelCalls, toolCalls, lateCalls atomic.Int32
			var revoked atomic.Bool
			offline(t, func(req *http.Request) (*http.Response, error) {
				if req.URL.Host != "example.invalid" {
					if modelCalls.Add(1) > 1 {
						return jsonResponse(completedAnswer), nil
					}
					if mode != "pending" && !inFlight {
						pause()
					}
					return jsonResponse(`{"choices":[{"message":{"tool_calls":[{"id":"c","type":"function","function":{"name":"mcp_1_1","arguments":"{}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":9}}`), nil
				}
				if revoked.Load() {
					lateCalls.Add(1)
				}
				if req.Header.Get("Authorization") != "Bearer temporary" {
					t.Error("MCP credential changed")
				}
				if req.Method == http.MethodDelete {
					return jsonResponse(""), nil
				}
				var msg struct {
					ID     int
					Method string
				}
				if err := json.NewDecoder(req.Body).Decode(&msg); err != nil {
					return nil, err
				}
				var result string
				switch msg.Method {
				case "initialize":
					result = `{"protocolVersion":"2025-06-18","capabilities":{"tools":{}}}`
				case "notifications/initialized", "notifications/cancelled":
					return jsonResponse(""), nil
				case "tools/list":
					result = `{"tools":[{"name":"echo","description":"echo","inputSchema":{"type":"object"}}]}`
				case "tools/call":
					toolCalls.Add(1)
					if inFlight {
						pause()
					}
					result = `{"content":[{"type":"text","text":"output"}]}`
				default:
					return nil, fmt.Errorf("unexpected MCP method")
				}
				res := jsonResponse(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":%s}`, msg.ID, result))
				if msg.Method == "initialize" {
					res.Header.Set("Mcp-Session-Id", "fixture-session")
				}
				return res, nil
			})

			ctx, cancel := context.WithCancel(b.ctx)
			defer cancel()
			done := make(chan error, 1)
			go func() {
				result, err := b.Run(ctx, agent.Request{ProjectID: project, Target: agent.Target{Route: "glm", Model: "test"}, Permission: "full", Messages: []agent.Message{{Role: "user", Content: "report"}}}, nil)
				if result.InputTokens < 9 {
					t.Error("usage lost")
				}
				done <- err
			}()
			approve := func() {
				event := out.event(t)
				if event["kind"] != "approval" {
					t.Fatalf("missing approval: %v", event)
				}
				invoke(t, b, "approval.answer", data{"id": event["approvalID"], "allow": true})
				if out.event(t)["kind"] != "approval.closed" {
					t.Fatal("approval not closed")
				}
			}
			approve()
			var pending any
			if mode == "pending" {
				pending = out.event(t)["approvalID"]
			} else {
				if inFlight {
					approve()
				}
				wait()
			}
			switch mode {
			case "disable", "disable-only":
				ext.Enabled = false
				invoke(t, b, "extension.save", ext)
				if mode == "disable" {
					set("")
				}
			case "rotate":
				set("another")
				set("temporary")
			case "remove":
				invoke(t, b, "extension.remove", data{"id": ext.ID})
			case "scope":
				ext.ProjectID = other
				invoke(t, b, "extension.save", ext)
			case "pending", "in-flight", "cancel-first":
				if mode == "cancel-first" {
					cancel()
				}
				set("")
			case "rename":
				ext.Name = "更名"
				invoke(t, b, "extension.save", ext)
			case "other":
				invoke(t, b, "extension.key", data{"id": unrelated.ID, "key": "changed"})
				unrelated.Enabled = false
				invoke(t, b, "extension.save", unrelated)
			}
			valid := mode == "rename" || mode == "other"
			revoked.Store(!valid)
			release()
			if valid {
				approve()
			}
			select {
			case err := <-done:
				if valid {
					if err != nil || toolCalls.Load() != 1 || modelCalls.Load() != 2 {
						t.Errorf("valid run interrupted: %v", err)
					}
				} else if err == nil || lateCalls.Load() != 0 || modelCalls.Load() != 1 || !inFlight && toolCalls.Load() != 0 {
					t.Errorf("unexpected call: late=%d tools=%d models=%d err=%v", lateCalls.Load(), toolCalls.Load(), modelCalls.Load(), err)
				}
				if pending != nil {
					event := out.event(t)
					if event["kind"] != "approval.closed" || event["approvalID"] != pending {
						t.Fatal("pending approval not withdrawn")
					}
					rejectAccount(t, b, "approval.answer", data{"id": pending, "allow": true})
				}
				if len(out.ch) > 0 {
					t.Fatal("unexpected approval after revocation")
				}
			case <-time.After(time.Second):
				b.cancel()
				<-done
				t.Fatal("still waiting for approval after revocation")
			}
		})
	}
}

type catalogPause struct {
	recorder
	pause func()
}

func (local *catalogPause) Catalog(ctx context.Context, _ agent.Target, _ string) (agent.Catalog, error) {
	local.pause()
	return agent.Catalog{}, ctx.Err()
}

func TestRevocationStopsActiveChecks(t *testing.T) {
	for _, mode := range []string{"account", "extension"} {
		t.Run(mode, func(t *testing.T) {
			b, _, _ := newTestBridge(t)
			project := b.store.State().Projects[0].ID
			pause, wait, release := pauseExchange(t)
			b.local = &catalogPause{pause: pause}
			var calls atomic.Int32
			offline(t, func(req *http.Request) (*http.Response, error) {
				if calls.Add(1) == 1 {
					pause()
					return jsonResponse(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-06-18","capabilities":{"tools":{}}}}`), nil
				}
				return nil, io.ErrUnexpectedEOF
			})
			var method string
			var args, remove data
			if mode == "account" {
				verified := invoke(t, b, "connection.probe", data{"route": "codex", "projectID": project})
				target := agent.Target{Route: "codex", AccountID: workID}
				invoke(t, b, "target.save", data{"projectID": project, "probeID": verified["probeID"], "target": target, "name": "登录"})
				method = "models.list"
				args = data{"target": target, "projectID": project}
				remove = data{"target": target}
			} else {
				ext := invoke(t, b, "extension.save", agent.Extension{Name: "fixture", Kind: "http", URL: "https://example.invalid/mcp", Enabled: true})
				method = "extension.probe"
				args = data{"projectID": project, "id": ext["id"], "confirmed": true}
				remove = data{"id": ext["id"]}
			}
			raw, _ := json.Marshal(args)
			done := make(chan error, 1)
			go func() { _, err := b.dispatch(method, raw); done <- err }()
			wait()
			invoke(t, b, mode+".remove", remove)
			release()
			if err := <-done; err == nil || calls.Load() > 1 {
				t.Errorf("check continued after removal: calls=%d err=%v", calls.Load(), err)
			}
		})
	}
}
