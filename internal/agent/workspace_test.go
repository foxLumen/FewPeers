//go:build unix

package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func seedFile(t *testing.T, dir, name, body string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestWorkspaceFilePolicies(t *testing.T) {
	for _, test := range []struct {
		mode, name           string
		exists, ask, allowed bool
	}{
		{"", "稿件.md", false, false, false},
		{"readonly", "稿件.md", true, false, false},
		{"unknown", "稿件.md", false, false, false},
		{"ask", "稿件.md", false, true, true},
		{"ask", "稿件.md", true, true, true},
		{"smart", "稿件.md", false, false, true},
		{"smart", "launch.sh", false, true, true},
		{"smart", "稿件.md", true, true, true},
		{"auto", "稿件.md", true, false, true},
		{"full", "稿件.md", true, true, true},
	} {
		t.Run(test.mode+"/"+test.name, func(t *testing.T) {
			dir := t.TempDir()
			in := Request{Permission: test.mode, Folder: dir}
			if test.exists {
				seedFile(t, dir, test.name, "before")
			}
			approvals := 0
			in.Approve = func(ctx context.Context, data Approval) bool {
				approvals++
				if data.Title == "" || !strings.Contains(data.Detail, test.name) || !strings.Contains(data.Detail, "after") {
					t.Error("missing operation preview")
				}
				return true
			}
			err := WriteWorkspaceFile(t.Context(), in, 1, test.name, "after")
			if (err == nil) != test.allowed || (approvals == 1) != test.ask {
				t.Fatal(err, approvals)
			}
			body, readErr := ReadWorkspaceFile(t.Context(), in, 0, test.name)
			switch {
			case test.allowed:
				if readErr != nil || body != "after" {
					t.Error(readErr, body)
				}
			case test.exists:
				if readErr != nil || body != "before" {
					t.Fatal("changed after refusal", readErr, body)
				}
			default:
				if readErr == nil {
					t.Fatal("created without permission")
				}
			}
		})
	}
}

func TestWorkspaceScopedDirectoriesAndReadOnlyOverrides(t *testing.T) {
	folder, second := t.TempDir(), t.TempDir()
	seedFile(t, folder, "info.txt", "one")
	seedFile(t, second, "info.txt", "two")
	in := Request{Permission: "auto", Folder: folder, Related: []string{second}}
	if err := WriteWorkspaceFile(t.Context(), in, 2, "info.txt", "updated"); err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"one", "updated"} {
		body, err := ReadWorkspaceFile(t.Context(), in, i+1, "info.txt")
		if body != want || err != nil {
			t.Fatal(body, err)
		}
	}
	for _, mode := range []string{"review", "parallel", "deny", "missing"} {
		in.Permission = "full"
		in.Review = mode == "review"
		in.Parallel = mode == "parallel"
		in.Approve = nil
		if mode != "missing" {
			in.Approve = func(context.Context, Approval) bool {
				if mode != "deny" {
					t.Error("read-only override prompted")
				}
				return false
			}
		}
		if WriteWorkspaceFile(t.Context(), in, 1, "info.txt", "bad") == nil {
			t.Fatal("unexpected change", mode)
		}
	}
	if got, _ := os.ReadFile(filepath.Join(folder, "info.txt")); string(got) != "one" {
		t.Error("unexpected write")
	}
}

func TestWorkspaceRejectsUnsafePathsAndSpecialFiles(t *testing.T) {
	dir, outside := t.TempDir(), t.TempDir()
	secret := seedFile(t, outside, "info.txt", "sensitive")
	seedFile(t, dir, "welcome.md", "welcome")
	seedFile(t, dir, ".env", "sensitive")
	if err := os.Symlink(outside, filepath.Join(dir, "escape")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(secret, filepath.Join(dir, "hard")); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(dir, "pipe"), 0600); err != nil {
		t.Fatal(err)
	}
	in := Request{Folder: dir, Permission: "auto", Approve: func(context.Context, Approval) bool { t.Fatal("prompted outside scope"); return true }}
	for _, bad := range []struct {
		root int
		path string
	}{{1, secret}, {1, "../info.txt"}, {1, "a/../info.txt"}, {2, "info.txt"}, {-1, "info.txt"}, {1, "escape/info.txt"}, {1, "link"}, {1, "hard"}, {1, ".env"}, {1, "pipe"}, {1, "bad\nname"}, {1, ""}} {
		if result, err := ReadWorkspaceFile(t.Context(), in, bad.root, bad.path); err == nil || result != "" || strings.Contains(err.Error(), dir) {
			t.Errorf("read %q", bad.path)
		}
		if err := WriteWorkspaceFile(t.Context(), in, bad.root, bad.path, "bad"); err == nil || strings.Contains(err.Error(), dir) {
			t.Errorf("write %q", bad.path)
		}
	}
	if got, err := ListWorkspace(t.Context(), in, 1, "."); err != nil || !strings.Contains(got, "welcome.md") || strings.Contains(got, dir) || strings.Contains(got, "escape") || strings.Contains(got, ".env") {
		t.Fatal(got, err)
	}
	if got, err := ListWorkspace(t.Context(), in, 1, "escape"); err == nil || got != "" {
		t.Fatal("listed symlink")
	}
	if got, _ := os.ReadFile(secret); string(got) != "sensitive" {
		t.Fatal("escaped")
	}
}

func TestWorkspaceApprovalsCannotBeReused(t *testing.T) {
	dir := t.TempDir()
	original := seedFile(t, dir, "notes.txt", "before")
	in := Request{Folder: dir, Permission: "ask"}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	in.Approve = func(context.Context, Approval) bool { cancel(); return true }
	if err := WriteWorkspaceFile(ctx, in, 1, "notes.txt", "cancelled"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(original); string(got) != "before" {
		t.Fatal("wrote after cancel")
	}
	in.Approve = func(context.Context, Approval) bool {
		seedFile(t, dir, "new.md", "intervening")
		return true
	}
	if WriteWorkspaceFile(t.Context(), in, 1, "new.md", "clobber") == nil {
		t.Fatal("overwrote unexpected file")
	}
	in.Approve = func(context.Context, Approval) bool {
		if err := os.Remove(original); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("new.md", original); err != nil {
			t.Fatal(err)
		}
		return true
	}
	if WriteWorkspaceFile(t.Context(), in, 1, "notes.txt", "clobber") == nil {
		t.Fatal("accepted changed target")
	}
	if got, _ := os.ReadFile(original); string(got) != "intervening" {
		t.Fatal("overwrote unrelated file")
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 2 {
		t.Fatal("left staging files")
	}
}

func TestFullOutsideWorkspaceRequiresSpecificApproval(t *testing.T) {
	outside := seedFile(t, t.TempDir(), "target.txt", "outside")
	in := Request{Folder: t.TempDir(), Permission: "full"}
	if _, err := ReadWorkspaceFile(t.Context(), in, 0, outside); err == nil {
		t.Fatal("read outside without approval")
	}
	if err := WriteWorkspaceFile(t.Context(), in, 0, outside, "write"); err == nil {
		t.Fatal("wrote outside without approval")
	}
	count := 0
	in.Approve = func(ctx context.Context, data Approval) bool {
		count++
		return strings.Contains(data.Detail, outside)
	}
	if body, err := ReadWorkspaceFile(t.Context(), in, 0, outside); err != nil || body != "outside" {
		t.Fatal(body, err)
	}
	if err := WriteWorkspaceFile(t.Context(), in, 0, outside, "write"); err != nil {
		t.Fatal(err)
	}
	if count != 2 {
		t.Error(count)
	}
}

func TestWorkspaceRejectsMovedParentsAndAliasedRoots(t *testing.T) {
	workspace, outside := t.TempDir(), t.TempDir()
	sub := filepath.Join(workspace, "work")
	if err := os.Mkdir(sub, 0700); err != nil {
		t.Fatal(err)
	}
	moved := filepath.Join(outside, "work")
	in := Request{Folder: workspace, Permission: "ask"}
	in.Approve = func(context.Context, Approval) bool {
		if err := os.Rename(sub, moved); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(sub, 0700); err != nil {
			t.Fatal(err)
		}
		return true
	}
	if err := WriteWorkspaceFile(t.Context(), in, 1, "work/output.md", "not authorized"); err == nil {
		t.Error("wrote into moved directory")
	}
	for _, dir := range []string{sub, moved} {
		if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
			t.Error("unexpected file in renamed or replaced directory")
		}
	}
	link := filepath.Join(workspace, "shortcut")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	in.Folder = filepath.Join(link, "work")
	in.Permission = "auto"
	if err := WriteWorkspaceFile(t.Context(), in, 1, "alias.md", "bad"); err == nil {
		t.Error("followed symlink in selected root")
	}
}

func TestSmartApprovesInstructionAndBuildFiles(t *testing.T) {
	in := Request{Folder: t.TempDir(), Permission: "smart"}
	for _, path := range []string{"AGENTS.md", "skill.md", "CLAUDE.md", "GEMINI.md", "CMakeLists.txt", "requirements.txt"} {
		if err := WriteWorkspaceFile(t.Context(), in, 1, path, "sensitive"); err == nil {
			t.Errorf("silently changed %q", path)
		}
	}
}
