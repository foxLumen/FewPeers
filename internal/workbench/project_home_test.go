package workbench

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestManagedProjects(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	old := store.State().Projects[0]
	first, err := store.SaveDesktopProject(Project{Name: "市场"}, home)
	if err != nil || first.Folder != filepath.Join(home, ".fewpeers", "projects", "市场") {
		t.Fatalf("missing default: %+v %v", first, err)
	}
	for _, name := range []string{"市场", "../escape", "..", "a/b"} {
		p, err := store.SaveDesktopProject(Project{Name: name}, home)
		if err != nil || p.Folder == first.Folder || filepath.Dir(p.Folder) != filepath.Dir(first.Folder) {
			t.Fatal("collision or escape", p, err)
		}
		if info, err := os.Stat(p.Folder); err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
			t.Fatal("missing private directory")
		}
	}
	chosen, _ := filepath.EvalSymlinks(t.TempDir())
	p, err := store.SaveDesktopProject(Project{Name: "explicit", Folder: chosen}, home)
	if err != nil || p.Folder != chosen {
		t.Fatal("explicit replaced", err)
	}
	old.Name = "renamed"
	p, err = store.SaveDesktopProject(old, home)
	if err != nil || p.Folder != "" {
		t.Fatal("unexpected migration")
	}
	if err := store.EditProject(first.ID, "delete"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(first.Folder); err != nil {
		t.Fatal("removed user directory")
	}
}

func TestManagedProjectSkipsMovedFolders(t *testing.T) {
	home := actualDir(t)
	store, err := OpenDesktop(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	original, err := store.SaveDesktopProject(Project{Name: "市场"}, home)
	if err != nil {
		t.Fatal(err)
	}
	parent := filepath.Dir(original.Folder)
	folders := []string{original.Folder, filepath.Join(parent, "市场 (2)"), filepath.Join(parent, "市场 (3)")}
	for _, folder := range folders[1:] {
		if err := os.Mkdir(folder, 0700); err != nil {
			t.Fatal(err)
		}
	}
	original.Related = []string{folders[2]}
	if _, err := store.SaveProject(original); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SaveWorkspace(original.ID, Workspace{Name: "分支", Folder: folders[1]}); err != nil {
		t.Fatal(err)
	}
	if err := store.EditProject(original.ID, "archive"); err != nil {
		t.Fatal(err)
	}
	before := store.State()
	for _, folder := range folders {
		if err := os.Rename(folder, folder+".moved"); err != nil {
			t.Fatal(err)
		}
	}
	created, err := store.SaveDesktopProject(Project{Name: "市场"}, home)
	if err != nil || created.Folder != filepath.Join(parent, "市场 (4)") {
		t.Fatalf("did not skip registered paths: %q, %v", created.Folder, err)
	}
	for _, folder := range folders {
		if _, err := os.Lstat(folder); !os.IsNotExist(err) {
			t.Fatal("recreated a missing directory", err)
		}
	}
	after := store.State()
	if !reflect.DeepEqual(before.project(original.ID), after.project(original.ID)) || len(after.Projects) != len(before.Projects)+1 {
		t.Fatal("old project or workspace changed")
	}
	if _, err := store.SaveDesktopProject(Project{Name: "重复", Folder: created.Folder}, home); err == nil {
		t.Fatal("accepted an explicitly selected duplicate")
	}
}

func TestManagedProjectRefusesAliases(t *testing.T) {
	home := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(home, ".fewpeers")); err != nil {
		t.Fatal(err)
	}
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, err := store.SaveDesktopProject(Project{Name: "test"}, home); err == nil {
		t.Fatal("followed alias")
	}
	if items, _ := os.ReadDir(outside); len(items) != 0 || len(store.State().Projects) != 1 {
		t.Fatal("created outside")
	}
}

func TestManagedProjectReservesAliasesAfterMoving(t *testing.T) {
	for _, pair := range [][2]string{{"Demo", "demo"}, {"Café", "Cafe\u0301"}} {
		t.Run(pair[0], func(t *testing.T) {
			home := actualDir(t)
			s, err := OpenDesktop(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			first, err := s.SaveDesktopProject(Project{Name: pair[0]}, home)
			if err != nil {
				t.Fatal(err)
			}
			alias := filepath.Join(filepath.Dir(first.Folder), pair[1])
			if _, err := os.Stat(alias); err == nil {
				check := s.State()
				if err := check.checkFolder("other", "", alias); err == nil {
					t.Error("accepted same directory twice")
				}
			}
			if err := os.Rename(first.Folder, filepath.Join(home, "moved")); err != nil {
				t.Fatal(err)
			}
			second, err := s.SaveDesktopProject(Project{Name: pair[1]}, home)
			if err != nil {
				t.Fatal(err)
			}
			if filepath.Base(second.Folder) != pair[1]+" (2)" {
				t.Error("alias reused a moved directory")
			}
			if _, err := os.Stat(first.Folder); !os.IsNotExist(err) {
				t.Error("old directory grant became usable")
			}
		})
	}
}
