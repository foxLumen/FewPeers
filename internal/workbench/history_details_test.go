package workbench

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"fewpeers/internal/agent"
)

func TestImportedPicturesBelongToHistoryOnly(t *testing.T) {
	dir := t.TempDir()
	store, err := OpenDesktop(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { store.Close() }()
	project := store.State().Projects[0].ID
	photo := samplePhoto(t, 7)
	session := agent.Session{NativeID: "sample", Target: historyCodex, Version: historyCheckpoint("codex", "first"), Title: "图片",
		Messages: []agent.Message{{Role: "user", Content: "问题〔图片〕"}, {Role: "assistant", Content: "答复〔图片〕"}},
		Details:  []agent.HistoryDetail{{Index: 0, Pictures: []agent.Material{photo}}, {Index: 1, Steps: []string{"公开进度"}, Pictures: []agent.Material{photo}}}}
	if err := store.CheckImport(project, session); err != nil || len(store.State().Chats) != 0 {
		t.Fatal("preview persisted history", err)
	}
	opened, err := store.Import(project, session)
	if err != nil || bytes.Contains(store.raw, []byte("base64,")) || session.Details[0].Pictures[0] != photo {
		t.Fatal("image bytes leaked into state or modified a borrowed slice", err)
	}
	store.Close()
	store, err = OpenDesktop(dir)
	if err != nil {
		t.Fatal(err)
	}
	chat := store.State().Chats[0]
	if len(chat.Origin.Details) != 2 || !slices.Equal(chat.Origin.Details[1].Steps, []string{"公开进度"}) || len(chat.Turns) != 0 {
		t.Fatal("lost history on restart or invented a local execution")
	}
	handle := chat.Origin.Details[0].Pictures[0].ImageID
	if handle == "" || handle != chat.Origin.Details[1].Pictures[0].ImageID {
		t.Fatal("expected a shared image handle")
	}
	// The native image service may be unavailable during a later read of
	// the same checkpoint. Reopening must not delete the saved originals.
	unavailable := session
	unavailable.Details = []agent.HistoryDetail{{Index: 0, Missing: 1}, {Index: 1, Missing: 1, Steps: []string{"公开进度"}}}
	reopened, err := store.Import(project, unavailable)
	if err != nil || reopened.ID != opened.ID {
		t.Fatal("could not reopen the same history", err)
	}
	if image, err := store.ReadPicture(handle); err != nil || image != photo.Image {
		t.Fatal("reopening with a temporary image issue removed stored data", err)
	}
	chat.Turns = []Turn{{Prompt: "追问", Replies: []Reply{{Target: historyCodex}}}}
	question, err := buildRequest(&chat, 0, chat.Turns[0].Replies[0], "")
	if err != nil || len(question.Files) != 0 || !slices.Equal(question.Messages, []agent.Message{{Role: "user", Content: "追问"}}) {
		t.Fatal("history extras were sent to a model", err)
	}
	other, err := store.SaveProject(Project{Name: "另一个项目"})
	if err != nil {
		t.Fatal(err)
	}
	if err = store.MoveChat(opened.ID, other.ID, "", true); err != nil {
		t.Fatal(err)
	}
	chat = store.State().Chats[0]
	if chat.Origin != nil || chat.Reference == nil || len(chat.Reference.Details) != 2 || chat.Reference.Details[0].Pictures[0].ImageID != handle {
		t.Fatal("move lost read-only pictures")
	}
	if image, err := store.ReadPicture(handle); err != nil || image != photo.Image {
		t.Fatal("cannot read picture", err)
	}
	if err = store.EditChat(opened.ID, "delete", ""); err != nil {
		t.Fatal(err)
	}
	if _, err = store.ReadPicture(handle); err == nil {
		t.Fatal("orphan picture still available")
	}
}

func TestHistoryDetailsRejectBadRows(t *testing.T) {
	store := mustOpen(t, t.TempDir())
	project := store.State().Projects[0].ID
	pic := samplePhoto(t, 3)
	for _, details := range [][]agent.HistoryDetail{
		{{Index: -1, Steps: []string{"错误"}}},
		{{Index: 1, Steps: []string{"错误"}}},
		{{Index: 0, Steps: []string{"重复"}}, {Index: 0, Missing: 1}},
		{{Index: 0, Steps: []string{strings.Repeat("字", 24001)}}},
		{{Index: 0, Pictures: []agent.Material{{Kind: "file", Name: "文档"}}}},
		{{Index: 0, Pictures: []agent.Material{{Kind: "image", Name: "图", ImageID: strings.Repeat("a", 64)}}}},
		{{Index: 0, Pictures: []agent.Material{pic, pic, pic, pic, pic, pic, pic}}},
		{{Index: 0, Missing: -1}},
	} {
		item := agent.Session{NativeID: "history", Title: "图片", Target: historyCodex, Version: historyCheckpoint("codex", "first"), Messages: []agent.Message{{Role: "assistant", Content: "答复"}}, Details: details}
		if _, err := store.Import(project, item); err == nil || len(store.State().Chats) > 0 {
			t.Fatal("accepted malformed history detail")
		}
	}
}
