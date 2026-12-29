package workbench

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"fewpeers/internal/agent"
)

// Decode exactly what the trusted host would forward, including the scope it
// attaches after verifying the reference. A renderer cannot supply that field.
func TestStoredWorkspaceGrant(t *testing.T) {
	for _, mode := range []string{"remove", "remove-add", "move-back", "move-shared", "archive", "change-folder", "worktree", "independent", "untouched"} {
		for _, retry := range []bool{true, false} {
			name := "judge"
			if retry {
				name = "retry"
			}
			t.Run(mode+"/"+name, func(t *testing.T) {
				ctx := t.Context()
				home, dir, root := t.TempDir(), actualDir(t), actualDir(t)
				store, err := OpenDesktop(home)
				if err != nil {
					t.Fatal(err)
				}
				defer func() {
					if store != nil {
						store.Close()
					}
				}()
				p, err := store.SaveProject(Project{Name: "A", Folder: dir, Related: []string{root}})
				if err != nil {
					t.Fatal(err)
				}
				in := question(store, ds)
				in.ProjectID = p.ID
				var w Workspace
				if mode == "worktree" {
					w, err = store.SaveWorkspace(p.ID, Workspace{Name: "其他工作区", Folder: actualDir(t)})
					if err != nil {
						t.Fatal(err)
					}
					in.WorkspaceID, dir = w.ID, w.Folder
				}
				path := "budget.txt"
				if err := os.WriteFile(filepath.Join(root, path), []byte("protected"), 0600); err != nil {
					t.Fatal(err)
				}
				if !retry {
					if err := os.Mkdir(filepath.Join(root, "files"), 0700); err != nil {
						t.Fatal(err)
					}
					path = "files"
				}
				q := agent.Request{ProjectID: p.ID, WorkspaceID: in.WorkspaceID, Folder: dir, Related: p.Related}
				file, err := agent.WorkspaceAttachment(ctx, q, 2, path)
				if err != nil {
					t.Fatal(err)
				}
				packet := map[string]any{"path": file.Path, "kind": file.Kind, "stamp": file.Stamp, "name": file.Name, "text": ""}
				if mode != "independent" {
					packet["source"] = map[string]any{"projectID": p.ID, "workspaceID": in.WorkspaceID, "folder": dir, "root": root}
				}
				raw, err := json.Marshal(packet)
				if err != nil {
					t.Fatal(err)
				}
				in.Files = nil
				var attachment agent.Material
				if err = json.Unmarshal(raw, &attachment); err != nil {
					t.Fatal(err)
				}
				in.Files = []agent.Material{attachment}
				var calls atomic.Int32
				runner := runFunc(func(ctx context.Context, r agent.Request, emit func(agent.Progress)) (agent.Result, error) {
					n := calls.Add(1)
					if _, err := agent.ReadAttachment(ctx, r, 1, "."); err != nil {
						t.Error("active grant rejected", err)
					}
					if retry && n == 1 {
						return agent.Result{}, errors.New("retry fixture")
					}
					emit(agent.Progress{Delta: "test answer"})
					return agent.Result{}, nil
				})
				svc := NewService(store, runner, nil)
				id, err := svc.Start(ctx, in)
				if err != nil {
					t.Fatal(err)
				}
				svc.Wait()
				turn := store.State().Chats[0].Turns[0]
				if calls.Load() != 1 {
					t.Fatal("initial prompt not sent")
				}
				switch mode {
				case "remove", "remove-add", "independent":
					p.Related = nil
					if _, err = store.SaveProject(p); err != nil {
						t.Fatal(err)
					}
					if mode == "remove-add" {
						p.Related = []string{root}
						_, err = store.SaveProject(p)
					}
				case "move-back", "move-shared":
					next, e := store.SaveProject(Project{Name: "B", Folder: actualDir(t), Related: []string{root}})
					if e != nil {
						t.Fatal(e)
					}
					if err = store.MoveChat(id, next.ID, "", false); err != nil {
						t.Fatal(err)
					}
					if mode == "move-back" {
						err = store.MoveChat(id, p.ID, "", false)
					}
				case "archive":
					if err = store.EditProject(p.ID, "archive"); err != nil {
						t.Fatal(err)
					}
					err = store.EditProject(p.ID, "restore")
				case "change-folder":
					p.Folder = actualDir(t)
					_, err = store.SaveProject(p)
				case "worktree":
					w.Folder = actualDir(t)
					_, err = store.SaveWorkspace(p.ID, w)
				case "untouched":
					p.Name = "still allowed"
					_, err = store.SaveProject(p)
				}
				if err != nil {
					t.Fatal(err)
				}
				store.Close()
				store, err = OpenDesktop(home)
				if err != nil {
					t.Fatal(err)
				}
				if got := store.State().Chats[0].Turns[0].ScopeRevoked; got != (mode != "untouched") {
					t.Errorf("wrong historical scope revocation: %v", got)
				}
				svc = NewService(store, runner, nil)
				if retry {
					err = svc.Retry(ctx, id, turn.Replies[0].ID)
				} else {
					err = svc.Judge(ctx, Review{ChatID: id, TurnID: turn.ID, Target: google, ExpectedReplies: []string{turn.Replies[0].ID}})
				}
				svc.Wait()
				if mode == "untouched" || mode == "independent" {
					if err != nil || calls.Load() != 2 {
						t.Fatalf("lost a valid grant: %v, calls=%d", err, calls.Load())
					}
				} else if err == nil || calls.Load() != 1 {
					t.Fatalf("reused revoked workspace attachment: %v, calls=%d", err, calls.Load())
				} else if after := store.State().Chats[0].Turns[0]; after.Replies[0].ID != turn.Replies[0].ID || after.Judge != nil || after.Files[0].Name != path {
					t.Fatal("failed request mutated original turn")
				}
			})
		}
	}
}
