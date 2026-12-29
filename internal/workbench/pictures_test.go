package workbench

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"image"
	"image/png"
	"strings"
	"testing"

	"fewpeers/internal/agent"
)

func samplePhoto(t *testing.T, width int) agent.Material {
	t.Helper()
	var out bytes.Buffer
	if err := png.Encode(&out, image.NewGray(image.Rect(0, 0, width, 2))); err != nil {
		t.Fatal(err)
	}
	m, err := agent.Picture("data:image/png;base64," + base64.StdEncoding.EncodeToString(out.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestDesktopPhotoLifecycle(t *testing.T) {
	dir := t.TempDir()
	s, err := OpenDesktop(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { s.Close() }()
	photo, answer := samplePhoto(t, 2), samplePhoto(t, 3)
	ctx := context.Background()
	calls := 0
	runner := runFunc(func(_ context.Context, q agent.Request, emit func(agent.Progress)) (agent.Result, error) {
		calls++
		if len(q.Files) < 1 || q.Files[0] != photo {
			t.Error("lost original photo on send or retry")
		}
		if q.Review {
			if len(q.Files) != 2 || q.Files[1].Image != answer.Image || !strings.Contains(q.Messages[0].Content, "图片 2") {
				t.Error("review lost mapping to candidate photo")
			}
			emit(agent.Progress{Delta: "已评审"})
		} else {
			emit(agent.Progress{Document: &answer})
			if calls == 2 {
				return agent.Result{}, errors.New("interrupt with partial image")
			}
		}
		return agent.Result{}, nil
	})
	svc := NewService(s, runner, nil)
	in := question(s, google)
	in.Prompt = ""
	in.Files = []agent.Material{photo}
	first, err := svc.Start(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	svc.Wait()
	second, err := svc.Start(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	svc.Wait()
	if bytes.Contains(s.raw, []byte("base64,")) {
		t.Fatal("snapshot must not contain picture bytes")
	}
	checkCount := func(n int) {
		t.Helper()
		var count int
		if err := s.db.QueryRow("SELECT COUNT(*) FROM pictures").Scan(&count); err != nil || count != n {
			t.Fatalf("photo count %d want %d: %v", count, n, err)
		}
	}
	checkCount(2)
	st := s.State()
	turn := st.chat(second).Turns[0]
	if turn.Files[0].ImageID == "" || turn.Files[0].Image != "" || turn.Replies[0].Documents[0].ImageID == "" {
		t.Fatal("expected compact photo handles")
	}
	forged := in
	forged.Files = turn.Files
	if _, err = svc.Start(ctx, forged); err == nil {
		t.Fatal("renderer could send an unselected stored image")
	}
	if err = s.EditChat(first, "delete", ""); err != nil {
		t.Fatal(err)
	}
	checkCount(2)
	s.Close()
	s, err = OpenDesktop(dir)
	if err != nil {
		t.Fatal(err)
	}
	svc = NewService(s, runner, nil)
	for _, pair := range [][2]string{{turn.Files[0].ImageID, photo.Image}, {turn.Replies[0].Documents[0].ImageID, answer.Image}} {
		if got, err := s.ReadPicture(pair[0]); err != nil || got != pair[1] {
			t.Fatalf("wrong image on restart: %v", err)
		}
	}
	if err = svc.Retry(ctx, second, turn.Replies[0].ID); err != nil {
		t.Fatal(err)
	}
	svc.Wait()
	turn = s.State().Chats[0].Turns[0]
	if err = svc.Judge(ctx, Review{ChatID: second, TurnID: turn.ID, Target: chatGPT, ExpectedReplies: []string{turn.Replies[0].ID}}); err != nil {
		t.Fatal(err)
	}
	svc.Wait()
	if calls != 4 {
		t.Fatal(calls)
	}
	if err = s.EditChat(second, "delete", ""); err != nil {
		t.Fatal(err)
	}
	checkCount(0)
	if _, err = s.ReadPicture(turn.Files[0].ImageID); err == nil {
		t.Fatal("orphan still readable")
	}
}

func TestDesktopPhotoIntegrityAndAutomaticReview(t *testing.T) {
	s, err := OpenDesktop(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	pic := samplePhoto(t, 4)
	calls := 0
	svc := NewService(s, runFunc(func(_ context.Context, q agent.Request, emit func(agent.Progress)) (agent.Result, error) {
		calls++
		if len(q.Files) != 1 || q.Files[0] != pic {
			t.Error("missing original image")
		}
		emit(agent.Progress{Delta: "interpretation"})
		return agent.Result{}, nil
	}), nil)
	in := question(s, google)
	in.Files = []agent.Material{pic}
	in.Review = &ReviewPlan{Target: chatGPT}
	ctx := context.Background()
	chat, err := svc.Start(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	svc.Wait()
	if calls != 2 {
		t.Fatalf("expected original request and review, got %d", calls)
	}
	st := s.State()
	turn := st.chat(chat).Turns[0]
	if _, err = s.db.Exec("UPDATE pictures SET data=x'6162'"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ReadPicture(turn.Files[0].ImageID); err == nil {
		t.Error("invalid picture displayed")
	}
	review := Review{ChatID: chat, TurnID: turn.ID, Target: google,
		ExpectedReplies: []string{turn.Replies[0].ID}, SelfConfirmed: true}
	if err = svc.Judge(ctx, review); err == nil || !strings.Contains(err.Error(), "图片") {
		t.Error("review silently lost photo")
	}
	if err = s.EditChat(chat, "rename", "其它内容仍可使用"); err != nil {
		t.Fatal(err)
	}
}

func TestDesktopPhotoReattachRestoresSharedBytes(t *testing.T) {
	for _, damage := range []string{"DELETE FROM pictures", "UPDATE pictures SET data=x'00'", "UPDATE pictures SET mime='image/jpeg'"} {
		t.Run(damage, func(t *testing.T) {
			dir := t.TempDir()
			s, err := OpenDesktop(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { s.Close() }()
			original := samplePhoto(t, 13)
			calls := 0
			run := runFunc(func(_ context.Context, q agent.Request, emit func(agent.Progress)) (agent.Result, error) {
				if len(q.Files) != 1 || q.Files[0] != original {
					t.Error("request lost the original picture")
				}
				calls++
				emit(agent.Progress{Delta: "read"})
				return agent.Result{}, nil
			})
			attach := func() string {
				svc := NewService(s, run, nil)
				req := question(s, google)
				req.Files = []agent.Material{original}
				id, err := svc.Start(t.Context(), req)
				if err != nil {
					t.Fatal(err)
				}
				svc.Wait()
				return id
			}
			first := attach()
			st := s.State()
			turn := st.chat(first).Turns[0]
			id := turn.Files[0].ImageID
			if _, err = s.db.Exec(damage); err != nil {
				t.Fatal(err)
			}
			if _, err = s.ReadPicture(id); err == nil {
				t.Fatal("damaged image accepted")
			}
			attach()
			s.Close()
			s, err = OpenDesktop(dir)
			if err != nil {
				t.Fatal(err)
			}
			if got, err := s.ReadPicture(id); err != nil || got != original.Image {
				t.Fatalf("reattaching original did not fix shared bytes: %v", err)
			}
			var count int
			if err := s.db.QueryRow("SELECT count(*) FROM pictures").Scan(&count); err != nil || count != 1 {
				t.Fatal("not deduplicated", count, err)
			}
			svc := NewService(s, run, nil)
			review := Review{ChatID: first, TurnID: turn.ID, Target: chatGPT, ExpectedReplies: []string{turn.Replies[0].ID}}
			if err := svc.Judge(t.Context(), review); err != nil {
				t.Fatal(err)
			}
			svc.Wait()
			if calls != 3 {
				t.Fatal("original could not be reviewed", calls)
			}
		})
	}
}
