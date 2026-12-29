package agents

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fewpeers/internal/agent"
)

const samplePNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="

func TestNativeMediaBlocks(t *testing.T) {
	pic, err := agent.Picture("data:image/png;base64," + samplePNG)
	if err != nil {
		t.Fatal(err)
	}
	for _, route := range []string{"codex", "pi", "antigravity", "cursor", "grok"} {
		t.Run(route, func(t *testing.T) {
			for _, mode := range []string{"media", "text-only"} {
				m, req := fixture(t, route, mode)
				if route == "codex" {
					req.Target.Model = "test-model"
				}
				req.Files = append(req.Files, pic)
				var images []agent.Material
				_, err := m.Run(t.Context(), req, func(p agent.Progress) {
					if p.Document != nil {
						images = append(images, *p.Document)
					}
					if strings.Contains(p.Delta, samplePNG) {
						t.Error("raw base64 in body")
					}
				})
				if mode == "text-only" {
					if err == nil || !strings.Contains(err.Error(), "图片") {
						t.Errorf("missing capability ignored: %v", err)
					}
					if _, e := os.Stat(fixtureFile(req, "prompt")); !os.IsNotExist(e) {
						t.Error("sent unsupported picture")
					}
				} else if err != nil || len(images) != 1 || images[0].Image != pic.Image {
					t.Fatalf("%s: %v, images=%d", mode, err, len(images))
				}
			}
		})
	}
}

func TestNativeReferences(t *testing.T) {
	for _, route := range []string{"codex", "pi", "antigravity"} {
		t.Run(route, func(t *testing.T) {
			mode := "material"
			if route == "codex" {
				mode = "tool-material"
			}
			m, q := fixture(t, route, mode)
			q.Permission = "readonly"
			dir, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(filepath.Join(dir, "budget.txt"), []byte("private-estimate"), 0600); err != nil {
				t.Fatal(err)
			}
			ref, err := agent.WorkspaceAttachment(t.Context(), agent.Request{Folder: dir}, 1, "budget.txt")
			if err != nil {
				t.Fatal(err)
			}
			q.Files = append(q.Files, ref)
			allowed := false
			checks := 0
			q.Approve = func(_ context.Context, a agent.Approval) bool {
				if !strings.Contains(a.Detail, "budget.txt") {
					t.Fatal("unnamed grant")
				}
				checks++
				return allowed
			}
			if route != "codex" {
				if _, err = m.Run(t.Context(), q, func(agent.Progress) {}); err == nil || checks != 1 {
					t.Fatal("missing consent", err)
				}
				if _, e := os.Stat(fixtureFile(q, "prompt")); !os.IsNotExist(e) {
					t.Error("prompted before consent")
				}
				allowed = true
			}
			if _, err = m.Run(t.Context(), q, func(agent.Progress) {}); err != nil {
				t.Fatal(err)
			}
			if route == "codex" && checks != 0 || route != "codex" && checks != 2 {
				t.Fatal("wrong fallback")
			}
			if q.Files[1] != ref {
				t.Fatal("mutated original")
			}
		})
	}
}
