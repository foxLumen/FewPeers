package workbench

import (
	"crypto/sha256"
	"reflect"
	"testing"

	"fewpeers/internal/agent"
)

func TestReimportRestoresMissingHistoryPictures(t *testing.T) {
	dir := t.TempDir()
	store, err := OpenDesktop(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	project := store.State().Projects[0].ID
	existing, recovered, different := samplePhoto(t, 7), samplePhoto(t, 8), samplePhoto(t, 9)
	item := historyPictureSession()
	item.Details = []agent.HistoryDetail{{Index: 0, Missing: 1, Pictures: []agent.Material{existing}, Steps: []string{"检查图片"}}}
	opened, err := store.Import(project, item)
	if err != nil {
		t.Fatal(err)
	}
	item.Details = []agent.HistoryDetail{{Index: 0, Pictures: []agent.Material{recovered, existing}}}
	reopened, err := store.Import(project, item)
	if err != nil || reopened.ID != opened.ID {
		t.Fatalf("could not refresh the original history: %v", err)
	}
	store.Close()
	store, err = OpenDesktop(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	want := []agent.Material{recovered, existing}
	checkHistoryPictures(t, store, want)
	for _, latest := range []agent.HistoryDetail{
		{Index: 0, Missing: 2},
		{Index: 0, Pictures: []agent.Material{different, existing}},
	} {
		item.Details[0] = latest
		if _, err := store.Import(project, item); err != nil {
			t.Fatal(err)
		}
		checkHistoryPictures(t, store, want)
	}
}

func TestReimportDoesNotMixUnprovenHistoryPictures(t *testing.T) {
	for _, mode := range []string{"changed-picture", "changed-message", "unknown-positions", "unverified-checkpoint"} {
		t.Run(mode, func(t *testing.T) {
			store, err := OpenDesktop(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			project := store.State().Projects[0].ID
			existing, recovered, different := samplePhoto(t, 7), samplePhoto(t, 8), samplePhoto(t, 9)
			item := historyPictureSession()
			verified := item.Version
			item.Details = []agent.HistoryDetail{{Index: 0, Missing: 1, Pictures: []agent.Material{existing}}}
			if _, err := store.Import(project, item); err != nil {
				t.Fatal(err)
			}
			if mode == "unverified-checkpoint" {
				if err := store.change(func(st *State) error {
					st.Chats[0].Origin.Version = agent.NativeCheckpointID(verified)
					return nil
				}); err != nil {
					t.Fatal(err)
				}
			}
			original := store.State().Chats[0].Origin.Details
			item.Version = verified
			item.Details = []agent.HistoryDetail{{Index: 0, Pictures: []agent.Material{existing, recovered}}}
			switch mode {
			case "changed-picture":
				item.Details[0].Pictures[0] = different
			case "changed-message":
				item.Messages[0].Content = "另一条消息〔图片〕〔图片〕"
			case "unknown-positions":
				item.Details[0].Missing = 1
			}
			_, err = store.Import(project, item)
			if (err != nil) != (mode == "unverified-checkpoint") {
				t.Fatalf("unexpected import result for %s: %v", mode, err)
			}
			if !reflect.DeepEqual(store.State().Chats[0].Origin.Details, original) {
				t.Fatal("history pictures changed without verified overlap")
			}
		})
	}
}

func historyPictureSession() agent.Session {
	return agent.Session{
		NativeID: "picture-history", Target: historyCodex, Title: "图片记录",
		Version: agent.NativeCheckpoint("leaf", sha256.Sum256([]byte("fixture-checkpoint"))),
		Messages: []agent.Message{
			{Role: "user", Content: "问题〔图片〕〔图片〕"}, {Role: "assistant", Content: "回复"},
		},
	}
}

func checkHistoryPictures(t *testing.T, store *Store, want []agent.Material) {
	t.Helper()
	state := store.State()
	if len(state.Chats) != 1 || len(state.Chats[0].Turns) != 0 || state.Chats[0].Origin == nil || len(state.Chats[0].Origin.Details) != 1 {
		t.Fatal("history not retained in its original conversation")
	}
	detail := state.Chats[0].Origin.Details[0]
	if detail.Missing != 0 || detail.Index != 0 || len(detail.Pictures) != len(want) || !reflect.DeepEqual(detail.Steps, []string{"检查图片"}) {
		t.Fatalf("visible history: missing=%d pictures=%d, steps=%v", detail.Missing, len(detail.Pictures), detail.Steps)
	}
	for i, picture := range detail.Pictures {
		if actual, err := store.ReadPicture(picture.ImageID); err != nil || actual != want[i].Image {
			t.Fatalf("original picture %d not available: %v", i, err)
		}
	}
}

func TestReimportUpdatesOnlyTheHistoryRowsWithRecoveredPictures(t *testing.T) {
	store, err := OpenDesktop(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	project := store.State().Projects[0].ID
	recovered, existing := samplePhoto(t, 10), samplePhoto(t, 11)
	item := historyPictureSession()
	item.Target = agent.Target{Route: "antigravity", LoginID: historyLogin}
	item.Version = historyCheckpoint("antigravity", "leaf")
	item.Messages = []agent.Message{{Role: "user", Content: "问题〔图片〕"}, {Role: "assistant", Content: "回复〔图片〕"}}
	item.Details = []agent.HistoryDetail{{Index: 0, Missing: 1}, {Index: 1, Pictures: []agent.Material{existing}}}
	if _, err := store.Import(project, item); err != nil {
		t.Fatal(err)
	}
	item.Details = []agent.HistoryDetail{{Index: 0, Pictures: []agent.Material{recovered}}, {Index: 1, Missing: 1}}
	if _, err := store.Import(project, item); err != nil {
		t.Fatal(err)
	}
	details := store.State().Chats[0].Origin.Details
	if len(details) != 2 {
		t.Fatal("lost a history row")
	}
	for i, row := range details {
		if row.Index != i || row.Missing != 0 || len(row.Pictures) != 1 {
			t.Fatalf("row %d unavailable: missing=%d, pictures=%d", i, row.Missing, len(row.Pictures))
		}
		want := []agent.Material{recovered, existing}[i].Image
		if picture, err := store.ReadPicture(row.Pictures[0].ImageID); err != nil || picture != want {
			t.Fatalf("row %d lost the available version: %v", i, err)
		}
	}
}
