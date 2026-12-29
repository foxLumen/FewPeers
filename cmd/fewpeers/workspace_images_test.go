package main

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"

	"fewpeers/internal/agent"
	"fewpeers/internal/workbench"
)

const workspaceImagePNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="

func TestWorkspaceImageRequiresMatchingPrimaryRoot(t *testing.T) {
	b, _, _ := newTestBridge(t)
	folder, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	extra := t.TempDir()
	project := invoke(t, b, "project.save", data{"name": "图册", "folder": t.TempDir(), "related": []string{extra}})["id"].(string)
	workspace := invoke(t, b, "workspace.save", data{"projectID": project, "name": "样张", "folder": folder})["id"].(string)

	image, err := base64.StdEncoding.DecodeString(workspaceImagePNG)
	if err != nil {
		t.Fatal(err)
	}
	for _, root := range []string{folder, extra} {
		if err := os.MkdirAll(filepath.Join(root, "图册", "目录.png"), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "图册", "原 图.png"), image, 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{"说明.txt", "坏图.png"} {
		if err := os.WriteFile(filepath.Join(folder, path), []byte("private-fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(extra, filepath.Join(folder, "链接")); err != nil {
		t.Fatal(err)
	}
	input := func(root int, path, expected string) data {
		return data{"projectID": project, "workspaceID": workspace, "root": root, "path": path, "expectedFolder": expected}
	}
	const name = "图册/原 图.png"
	valid := input(1, name, folder)
	got := invoke(t, b, "files.reference", valid)
	if got["kind"] != "image" || got["image"] != "data:image/png;base64,"+workspaceImagePNG || got["path"] != nil || got["imageID"] != nil || got["stamp"] != nil || got["source"] != nil {
		t.Fatal("preview must carry only the verified image, without a path grant")
	}
	for _, tc := range []data{
		input(2, name, folder), input(1, name, extra), input(1, "说明.txt", folder), input(1, "坏图.png", folder),
		input(1, "图册/目录.png", folder), input(1, "../"+name, folder), input(1, filepath.Join(folder, name), folder),
		input(1, "链接/"+name, folder), input(1, "https://invalid.example/image.png", folder),
	} {
		rejectAccount(t, b, "files.reference", tc)
	}
	// Ordinary user-selected non-image attachments must still work.
	file := invoke(t, b, "files.reference", data{"projectID": project, "workspaceID": workspace, "root": 1, "path": "说明.txt"})
	if file["kind"] != "file" || file["stamp"] == nil || file["text"] != "" {
		t.Fatal("ordinary selection broken")
	}
	replacement := t.TempDir()
	if err := os.MkdirAll(filepath.Join(replacement, "图册"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(replacement, name), image, 0600); err != nil {
		t.Fatal(err)
	}
	invoke(t, b, "workspace.save", data{"projectID": project, "id": workspace, "name": "样张", "folder": replacement})
	rejectAccount(t, b, "files.reference", valid)
}

func TestWorkspaceImageChatAndTurnMustStillBelongToLocation(t *testing.T) {
	b, _, _ := newTestBridge(t)
	folder, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	raw, err := base64.StdEncoding.DecodeString(workspaceImagePNG)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "photo.png"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	project := invoke(t, b, "project.save", data{"name": "作品", "folder": folder})["id"].(string)
	item := invoke(t, b, "history.list", data{"projectID": project, "route": "codex"})["items"].([]any)[0].(data)
	pick := data{"projectID": project, "key": item["key"]}
	invoke(t, b, "history.preview", pick)
	id := invoke(t, b, "history.open", pick)["id"].(string)
	invoke(t, b, "chat.send", workbench.Send{ProjectID: project, ChatID: id, Prompt: "看图", Targets: []agent.Target{{Route: "codex", LoginID: workID}}})
	b.service.Wait()
	turn := b.store.State().Chats[0].Turns[0].ID
	source := func(chat, turn string) data {
		return data{"projectID": project, "chatID": chat, "turnID": turn, "path": "photo.png", "expectedFolder": folder, "root": 1}
	}
	origin, local := source(id, ""), source(id, turn)
	invoke(t, b, "files.reference", origin)
	invoke(t, b, "files.reference", local)
	rejectAccount(t, b, "files.reference", source(id, "other"))
	rejectAccount(t, b, "files.reference", source("other", turn))
	rejectAccount(t, b, "files.reference", source("", turn))
	// Adding an auxiliary directory revokes broad permission, but this
	// photo still belongs to the original, unchanged primary location.
	invoke(t, b, "project.save", data{"id": project, "name": "作品", "folder": folder, "related": []string{t.TempDir()}})
	if !b.store.State().Chats[0].Turns[0].ScopeRevoked {
		t.Fatal("related edit retained a write grant")
	}
	invoke(t, b, "files.reference", origin)
	invoke(t, b, "files.reference", local)
	// The same visible folder string does not revive a previous location.
	invoke(t, b, "chat.edit", data{"id": id, "action": "archive"})
	invoke(t, b, "chat.edit", data{"id": id, "action": "restore"})
	rejectAccount(t, b, "files.reference", origin)
	rejectAccount(t, b, "files.reference", local)
}
