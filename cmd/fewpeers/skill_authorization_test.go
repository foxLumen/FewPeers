package main

import (
	"context"
	"errors"
	"fewpeers/internal/agent"
	"fewpeers/internal/workbench"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestQueuedReviewOnlyReceivesSkillsInScopeAtIntake(t *testing.T) {
	for _, mode := range []string{"added", "enabled", "disabled", "removed", "re-enabled", "moved", "unrelated", "unchanged", "restart"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			s, err := workbench.OpenDesktop(dir)
			if err != nil {
				t.Fatal(err)
			}
			b := newBridge(s, &recorder{}, io.Discard)
			defer func() { b.close(); s.Close() }()
			project := s.State().Projects[0].ID
			other := invoke(t, b, "project.save", data{"name": "另一个项目"})["id"].(string)
			file := filepath.Join(t.TempDir(), "SKILL.md")
			if err := os.WriteFile(file, []byte("REQUEST_ONLY_SYNTHETIC"), 0600); err != nil {
				t.Fatal(err)
			}
			skill := agent.Extension{Kind: "skill", Name: "核对规则", Path: file, Enabled: mode != "enabled", ProjectID: project}
			if mode == "unrelated" {
				skill.ProjectID = other
			}
			save := func() { skill.ID = invoke(t, b, "extension.save", skill)["id"].(string) }
			if mode != "added" {
				save()
			}
			if mode == "restart" {
				b.close()
				s.Close()
				s, err = workbench.OpenDesktop(dir)
				if err != nil {
					t.Fatal(err)
				}
				b = newBridge(s, &recorder{}, io.Discard)
			}
			invoke(t, b, "key.set", data{"route": "glm", "key": "synthetic-key"})
			ctx := b.PinAuthorization(t.Context())
			switch mode {
			case "added", "enabled":
				skill.Enabled = true
				save()
			case "disabled", "unrelated":
				skill.Enabled = false
				save()
			case "removed":
				invoke(t, b, "extension.remove", data{"id": skill.ID})
			case "re-enabled":
				skill.Enabled = false
				save()
				skill.Enabled = true
				save()
			case "moved":
				skill.ProjectID = other
				save()
			}
			calls := 0
			sent := false
			offline(t, func(req *http.Request) (*http.Response, error) {
				calls++
				body, err := io.ReadAll(req.Body)
				if err != nil {
					return nil, err
				}
				sent = strings.Contains(string(body), "REQUEST_ONLY_SYNTHETIC")
				return jsonResponse(completedAnswer), nil
			})
			run := func(parent context.Context) error {
				_, err := b.Run(parent, agent.Request{ProjectID: project, Target: agent.Target{Route: "glm", Model: "test"}, Review: true, Permission: "readonly", Messages: []agent.Message{{Role: "user", Content: "review"}}}, nil)
				return err
			}
			err = run(ctx)
			switch mode {
			case "disabled", "removed", "re-enabled", "moved":
				if !errors.Is(err, agent.ErrAuthorizationChanged) || calls != 0 {
					t.Fatalf("queued call should stop: calls=%d err=%v", calls, err)
				}
			default:
				if err != nil || calls != 1 || sent != (mode == "unchanged" || mode == "restart") {
					t.Fatalf("queued review got unexpected skills: calls=%d sent=%t err=%v", calls, sent, err)
				}
			}
			calls = 0
			sent = false
			if err := run(t.Context()); err != nil || calls != 1 || sent != (skill.Enabled && skill.ProjectID == project && mode != "removed") {
				t.Fatalf("fresh request used stale scope: calls=%d sent=%t err=%v", calls, sent, err)
			}
		})
	}
}

// Pause the answer with its review still scheduled. Settings changes from a
// different panel must not silently extend the material sent to that reviewer.
func TestPlannedReviewPinsSkillScopeAcrossAnswer(t *testing.T) {
	for _, mode := range []string{"add", "disable", "stable"} {
		t.Run(mode, func(t *testing.T) {
			b, _, _ := newTestBridge(t)
			project := b.store.State().Projects[0].ID
			judge := namedAPI(t, b, workID, "judge")
			invoke(t, b, "key.set", data{"route": "glm", "key": "synthetic"})
			file := filepath.Join(t.TempDir(), "SKILL.md")
			const marker = "SCOPE_MARKER"
			if err := os.WriteFile(file, []byte(marker), 0600); err != nil {
				t.Fatal(err)
			}
			ext := agent.Extension{Kind: "skill", Name: "说明", Path: file, Enabled: true}
			save := func() { ext.ID = invoke(t, b, "extension.save", ext)["id"].(string) }
			if mode != "add" {
				save()
			}
			pause, wait, release := pauseExchange(t)
			defer release()
			var calls int
			offline(t, func(req *http.Request) (*http.Response, error) {
				body, err := io.ReadAll(req.Body)
				if err != nil {
					return nil, err
				}
				calls++
				if strings.Contains(string(body), marker) != (mode != "add") {
					t.Error("unexpected skill scope")
				}
				if calls == 1 {
					pause()
				}
				return jsonResponse(completedAnswer), nil
			})
			invoke(t, b, "chat.send", workbench.Send{ProjectID: project, Prompt: "first", Targets: []agent.Target{{Route: "glm", Model: "test"}}, Review: &workbench.ReviewPlan{Target: judge}})
			wait()
			if mode == "disable" {
				ext.Enabled = false
			}
			if mode != "stable" {
				save()
			}
			release()
			b.service.Wait()
			turn := b.store.State().Chats[0].Turns[0]
			if mode == "disable" {
				if calls != 1 || turn.Replies[0].Status == "done" || turn.Judge != nil {
					t.Fatal("revoked skill did not cancel answer and pending review")
				}
			} else if calls != 2 || turn.Judge == nil || turn.Judge.Status != "done" {
				t.Fatal("original invitation lost")
			}
		})
	}
}
