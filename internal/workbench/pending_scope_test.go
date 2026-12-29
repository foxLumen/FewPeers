package workbench

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"fewpeers/internal/agent"
)

type pendingProbe struct {
	photoCheck
	ready, resume chan struct{}
}

func (r *pendingProbe) ImageInputReady(ctx context.Context, _ agent.Target, _, _ string) error {
	close(r.ready)
	select {
	case <-r.resume:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestPendingWorkspaceGrant(t *testing.T) {
	for _, mode := range []string{"probe", "archive", "workspace", "move", "picked", "other", "rename", "os-reselected"} {
		t.Run(mode, func(t *testing.T) {
			store := mustOpen(t, t.TempDir())
			ctx := t.Context()
			p := store.State().Projects[0]
			root := actualDir(t)
			save := func(project Project) {
				t.Helper()
				project.Workspaces = nil
				if _, err := store.SaveProject(project); err != nil {
					t.Fatal(err)
				}
			}
			p.Folder = actualDir(t)
			p.Related = []string{root}
			save(p)
			in := question(store, google)
			dir := p.Folder
			var w Workspace
			var err error
			if mode == "workspace" {
				w, err = store.SaveWorkspace(p.ID, Workspace{Name: "分支", Folder: actualDir(t)})
				if err != nil {
					t.Fatal(err)
				}
				in.WorkspaceID = w.ID
				dir = w.Folder
			}
			if err := os.WriteFile(filepath.Join(root, "plan.txt"), []byte("fixture"), 0600); err != nil {
				t.Fatal(err)
			}
			file, err := agent.WorkspaceAttachment(ctx, agent.Request{ProjectID: p.ID, WorkspaceID: in.WorkspaceID, Folder: dir, Related: p.Related}, 2, "plan.txt")
			if err != nil {
				t.Fatal(err)
			}
			if mode == "move" {
				initial := NewService(store, &photoCheck{store: store}, nil)
				in.ChatID, err = initial.Start(ctx, in)
				if err != nil {
					t.Fatal(err)
				}
				initial.Wait()
			}
			if mode == "archive" {
				if _, err := store.SaveProject(Project{Name: "备用"}); err != nil {
					t.Fatal(err)
				}
			}
			before := store.State()
			source, _ := json.Marshal(map[string]any{"projectID": p.ID, "workspaceID": in.WorkspaceID, "folder": dir, "root": root, "revision": before.Revision})
			if mode != "os-reselected" {
				if err := json.Unmarshal(source, &file.Source); err != nil {
					t.Fatal(err)
				}
			}
			in.Files = []agent.Material{file, samplePhoto(t, 5)}
			mutate := func() {
				switch mode {
				case "other", "move":
					other, err := store.SaveProject(Project{Name: "B", Folder: actualDir(t)})
					if err != nil {
						t.Fatal(err)
					}
					if mode == "move" {
						if err := store.MoveChat(in.ChatID, other.ID, "", true); err != nil {
							t.Fatal(err)
						}
						if err := store.MoveChat(in.ChatID, p.ID, "", true); err != nil {
							t.Fatal(err)
						}
					} else {
						if err := store.EditProject(other.ID, "archive"); err != nil {
							t.Fatal(err)
						}
					}
				case "rename":
					p.Name = "新名称"
					save(p)
				case "archive", "workspace":
					for _, action := range []string{"archive", "restore"} {
						if w.ID != "" {
							err = store.EditWorkspace(p.ID, w.ID, action)
						} else {
							err = store.EditProject(p.ID, action)
						}
						if err != nil {
							t.Fatal(err)
						}
					}
				default:
					edited := p
					edited.Related = nil
					save(edited)
					save(p)
				}
			}
			prior := mode == "picked" || mode == "os-reselected"
			if prior {
				mutate()
			}
			runner := &pendingProbe{ready: make(chan struct{}), resume: make(chan struct{})}
			svc := NewService(store, runner, nil)
			result := make(chan error, 1)
			go func() { _, err := svc.Start(ctx, in); result <- err }()
			select {
			case <-runner.ready:
				if !prior {
					mutate()
				}
				close(runner.resume)
				err = <-result
			case err = <-result:
				if mode != "picked" {
					t.Fatalf("probe skipped: %v", err)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("image probe blocked")
			}
			svc.Wait()
			calls := runner.calls.Load()
			if mode == "other" || mode == "rename" || mode == "os-reselected" {
				if err != nil || calls != 1 {
					t.Fatalf("unrelated edit or OS selection rejected: calls=%d err=%v", calls, err)
				}
			} else if err == nil || calls != 0 || len(store.State().Chats) != len(before.Chats) {
				t.Fatalf("pending grant revived: calls=%d err=%v", calls, err)
			}
		})
	}
}
