package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"fewpeers/internal/agent"
	"fewpeers/internal/workbench"
)

type queuedSubmissionLocal struct {
	recorder
	calls     atomic.Int32
	failFirst bool
}

func (f *queuedSubmissionLocal) Run(_ context.Context, _ agent.Request, emit func(agent.Progress)) (agent.Result, error) {
	calls := f.calls.Add(1)
	emit(agent.Progress{Delta: "合成回答"})
	if calls == 1 && f.failFirst {
		return agent.Result{}, errors.New("合成中断")
	}
	return agent.Result{}, nil
}

func TestQueuedPipeSubmissionCannotRegainRevokedGrant(t *testing.T) {
	for _, method := range []string{"chat.send", "chat.review", "chat.retry", "workspace-queue"} {
		t.Run(method, func(t *testing.T) {
			workspace := method == "workspace-queue"
			if workspace {
				method = "chat.send"
			}
			out := &pipeEvents{ch: make(chan []byte, 32)}
			store, err := workbench.Open(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			client := &queuedSubmissionLocal{failFirst: method == "chat.retry"}
			b := newBridge(store, client, out)
			defer b.close()
			target := agent.Target{Route: "codex", LoginID: workID}
			project := store.State().Projects[0].ID
			if workspace {
				if _, err := store.SaveProject(workbench.Project{Name: "备用"}); err != nil {
					t.Fatal(err)
				}
			}
			enabled := data{"platform": "codex", "accounts": []string{target.CredentialSlot()}}
			disabled := data{"platform": "codex", "accounts": []string{}}
			invoke(t, b, "agents.save", enabled)

			question := workbench.Send{ProjectID: project, Prompt: "合成问题", Targets: []agent.Target{target}}
			var args any = question
			if method != "chat.send" {
				chatID, err := b.service.Start(t.Context(), question)
				if err != nil {
					t.Fatal(err)
				}
				b.service.Wait()
				turn := store.State().Chats[0].Turns[0]
				if method == "chat.retry" {
					args = data{"chatID": chatID, "replyID": turn.Replies[0].ID}
				} else {
					reviewer := target
					reviewer.Model = "review"
					args = workbench.Review{ChatID: chatID, TurnID: turn.ID, Target: reviewer,
						ExpectedReplies: []string{turn.Replies[0].ID}, SelfConfirmed: true}
				}
			}
			callsBefore := client.calls.Load()
			pause, wait, release := pauseExchange(t)
			in, writer := io.Pipe()
			served := make(chan struct{})
			go func() {
				first := true
				b.serveRequests(in, func(handle func()) {
					waitForRevocation := first
					first = false
					b.jobs.Go(func() {
						if waitForRevocation {
							pause()
						}
						handle()
					})
				})
				close(served)
			}()
			defer func() {
				release()
				_ = writer.Close()
				_ = in.Close()
				<-served
			}()

			wire := json.NewEncoder(writer)
			send := func(id, action string, value any) {
				t.Helper()
				payload, err := json.Marshal(value)
				if err != nil {
					t.Fatal(err)
				}
				if err := wire.Encode(call{ID: id, Method: action, Params: payload}); err != nil {
					t.Fatal(err)
				}
			}
			readReply := func(id string) response {
				t.Helper()
				timer := time.NewTimer(3 * time.Second)
				defer timer.Stop()
				for {
					select {
					case line := <-out.ch:
						var reply response
						if err := json.Unmarshal(line, &reply); err != nil {
							t.Fatal(err)
						}
						if reply.ID == id {
							return reply
						}
						if reply.ID != "" {
							t.Fatalf("expected reply %q, received %q", id, reply.ID)
						}
					case <-timer.C:
						t.Fatalf("missing pipe reply %q", id)
					}
				}
			}

			send("queued", method, args)
			wait()
			var reply response
			if workspace {
				for _, action := range []string{"archive", "restore"} {
					send(action, "project.edit", data{"projectID": project, "action": action})
					if r := readReply(action); r.Error != "" {
						t.Fatal("failed scope edit", r.Error)
					}
				}
			} else {
				send("disconnect", "agents.save", disabled)
				reply = readReply("disconnect")
				withoutLink := store.State()
				if reply.Error != "" || withoutLink.Linked(target) {
					t.Fatal("link was not revoked", reply.Error)
				}
				send("reconnect", "agents.save", enabled)
				reply = readReply("reconnect")
			}
			before := store.State()
			if reply.Error != "" || !before.Linked(target) {
				t.Fatal("link was not re-enabled", reply.Error)
			}
			release()
			reply = readReply("queued")
			b.service.Wait()
			rejected := reply.Error == agent.ErrAuthorizationChanged.Error()
			if workspace {
				rejected = strings.Contains(reply.Error, "工作区")
			}
			if !rejected || client.calls.Load() != callsBefore || !reflect.DeepEqual(before, store.State()) {
				t.Fatalf("queued action used the restored grant: error=%q, additional calls=%d", reply.Error, client.calls.Load()-callsBefore)
			}

			send("fresh", method, args)
			reply = readReply("fresh")
			b.service.Wait()
			if reply.Error != "" || client.calls.Load() != callsBefore+1 {
				t.Fatalf("fresh action did not use the restored grant: error=%q, additional calls=%d", reply.Error, client.calls.Load()-callsBefore)
			}
		})
	}
}
