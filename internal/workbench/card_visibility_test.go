package workbench

import "testing"

func TestCardVisibilityIsIndependentFromStageAndDraft(t *testing.T) {
	dir := t.TempDir()
	s, err := OpenDesktop(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { s.Close() }()
	p := s.State().Projects[0].ID
	first, err := s.SaveCard(Card{ProjectID: p, Title: "排期", Stage: "todo"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.MoveCard(first.ID, "review"); err != nil {
		t.Fatal(err)
	}
	hide := first
	hide.Hidden = true
	saved, err := s.SaveCardEdit(hide, &first)
	if err != nil || !saved.Hidden || saved.Stage != "review" {
		t.Fatalf("hide clobbered progress: %+v, %v", saved, err)
	}
	edit := first
	edit.Title = "新排期"
	if _, err = s.SaveCardEdit(edit, &first); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s, err = OpenDesktop(dir)
	if err != nil {
		t.Fatal(err)
	}
	after := s.State().Cards[0]
	if !after.Hidden || after.Title != "新排期" || after.Stage != "review" {
		t.Fatalf("stale editor or restart lost change: %+v", after)
	}
	show := saved
	show.Hidden = false
	restored, err := s.SaveCardEdit(show, &saved)
	if err != nil || restored.Hidden || restored.Title != after.Title || restored.Stage != "review" {
		t.Fatal(restored, err)
	}
	if err := s.DeleteCard(restored.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveCardEdit(hide, &first); err == nil {
		t.Fatal("deleted task recreated")
	}
}
