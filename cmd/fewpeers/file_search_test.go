package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestSearchFileNamesInSelectedTree(t *testing.T) {
	b, _, _ := newTestBridge(t)
	root, outside := t.TempDir(), t.TempDir()
	for _, name := range []string{"notes/v2/设计Brief.md", "notes/v2/brief.md", "notes/.private/brief.md", "notes/v2/brief.key", "notes/v2/无关.txt"} {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("private"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(outside, "brief.md"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "notes", "trick")); err != nil {
		t.Fatal(err)
	}
	p := invoke(t, b, "project.save", data{"name": "设计", "folder": root, "related": []string{outside}})["id"]
	search := func(root int, path, query string) []any {
		return invoke(t, b, "files.list", data{"projectID": p, "root": root, "path": path, "query": query})["items"].([]any)
	}
	items := search(1, ".", "BRIEF")
	if len(items) != 2 || items[0].(data)["path"] != "notes/v2/brief.md" || items[1].(data)["path"] != "notes/v2/设计Brief.md" || items[1].(data)["name"] != "设计Brief.md" {
		t.Fatal(items)
	}
	if got := search(1, "notes", "设计"); len(got) != 1 || got[0].(data)["path"] != "notes/v2/设计Brief.md" {
		t.Fatal(got)
	}
	if got := search(2, ".", "brief"); len(got) != 1 || got[0].(data)["path"] != "brief.md" {
		t.Fatal(got)
	}
	for _, path := range []string{"..", "notes/trick", "notes/.private"} {
		rejectAccount(t, b, "files.list", data{"projectID": p, "path": path, "query": "brief"})
	}
	for i := 0; i < 300; i++ {
		if err := os.WriteFile(filepath.Join(root, fmt.Sprintf("测试%03d.md", i)), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if got := search(1, ".", "测试298"); len(got) != 1 || got[0].(data)["path"] != "测试298.md" {
		t.Fatal(got)
	}
	listing := invoke(t, b, "files.list", data{"projectID": p, "query": "测试"})
	if !listing["more"].(bool) || len(listing["items"].([]any)) != 256 {
		t.Fatal("missing truncation")
	}
}
