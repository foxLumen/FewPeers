package agent

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func photoForTest(t *testing.T) string {
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(b.Bytes())
}

func TestAttachmentIsLazyAndConfined(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(dir, "work")
	if err := os.Mkdir(work, 0700); err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(work, "notes.txt")
	if err := os.WriteFile(name, []byte("only after a scoped read"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(name, filepath.Join(work, "shortcut")); err != nil {
		t.Fatal(err)
	}
	req := Request{Folder: dir}
	for _, path := range []string{"work", "work/notes.txt"} {
		file, err := WorkspaceAttachment(t.Context(), req, 1, path)
		if err != nil || file.Text != "" || file.Path != filepath.Join(dir, path) || file.Stamp == "" {
			t.Fatalf("unexpected attachment %+v %v", file, err)
		}
		req.Files = append(req.Files, file)
	}
	if CheckFiles(req.Files) != nil || strings.Contains(inventory(req.Files), dir) || strings.Contains(inventory(req.Files), "only after") {
		t.Fatal("exposed content or path")
	}
	for _, path := range []string{"work/shortcut", "work/../work/notes.txt", "/etc/hosts", "."} {
		if _, err := WorkspaceAttachment(t.Context(), req, 1, path); err == nil {
			t.Error("bad reference", path)
		}
	}
	for _, tc := range []struct {
		index int
		path  string
		want  string
	}{{1, ".", "notes.txt"}, {1, "notes.txt", "only after"}, {2, ".", "only after"}} {
		value, err := ReadAttachment(t.Context(), req, tc.index, tc.path)
		if err != nil || !strings.Contains(value, tc.want) || strings.Contains(value, "shortcut") {
			t.Fatal(value, err)
		}
	}
	for _, tc := range []struct {
		index int
		path  string
	}{{1, "../work/notes.txt"}, {1, "shortcut"}, {1, "/private"}, {2, "notes.txt"}, {0, "."}} {
		if _, err := ReadAttachment(t.Context(), req, tc.index, tc.path); err == nil {
			t.Fatal("escape", tc)
		}
	}
	if err := os.Rename(name, name+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte("do not read"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadAttachment(t.Context(), req, 2, "."); err == nil {
		t.Fatal("replacement accepted")
	}
}
func TestVisionInputAndOutput(t *testing.T) {
	img := photoForTest(t)
	for _, bad := range []string{"https://invalid.test/track", "data:image/svg+xml;base64,QQ==", img[:len(img)-8], "data:image/jpeg;base64," + strings.Split(img, ",")[1]} {
		if _, err := Picture(bad); err == nil {
			t.Fatal("malformed image accepted")
		}
	}
	picture, err := Picture(img)
	if err != nil || picture.Kind != "image" || picture.Text != "" || picture.Image != img {
		t.Fatal(err)
	}
	in := prompt("gemini")
	in.Target.Model = "gemini-4-neon"
	in.Files = []Material{picture}
	called := 0
	engine := NewEngine(func(string) string { return "fixture-secret" })
	engine.client.Transport = roundTrip(func(req *http.Request) (*http.Response, error) {
		called++
		defer req.Body.Close()
		var payload struct{ Messages []struct{ Content any } }
		if json.NewDecoder(req.Body).Decode(&payload) != nil {
			t.Fatal("bad request")
		}
		last := payload.Messages[len(payload.Messages)-1].Content.([]any)
		if len(last) != 2 || last[0].(map[string]any)["type"] != "text" || last[1].(map[string]any)["image_url"].(map[string]any)["url"] != img {
			t.Fatal("lost image")
		}
		response := `{"choices":[{"message":{"content":[{"type":"image_url","image_url":{"url":"` + img + `"}}]},"finish_reason":"stop"}]}`
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(response))}, nil
	})
	var got *Material
	_, err = engine.Run(t.Context(), in, func(ev Progress) {
		if ev.Document != nil {
			got = ev.Document
		}
	})
	if err != nil || got == nil || got.Image != img || called != 1 {
		t.Fatalf("lost image response %v %d", err, called)
	}
	in.Target = Target{Route: "deepseek", Model: "deepseek-flash"}
	if _, err = engine.Run(t.Context(), in, nil); err == nil || called != 1 {
		t.Fatal("should reject before sending")
	}
}

func TestImageBatchCountsDecodedBytes(t *testing.T) {
	p := Material{Kind: "image", Name: "limit.png", Image: "data:image/png;base64," + base64.StdEncoding.EncodeToString(make([]byte, MaxImageBytes))}
	if err := CheckFiles([]Material{p, p}); err != nil {
		t.Fatal("exact limit must be accepted by size check", err)
	}
	if err := CheckFiles([]Material{p, p, {Kind: "image", Name: "more.png", Image: "data:image/png;base64,AA=="}}); err == nil {
		t.Fatal("one extra byte passed")
	}
}
func TestFlowSelectedFileChangedWithPreservedMtime(t *testing.T) {
	folder, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(folder, "fixture.txt")
	fixed := time.Unix(1700000000, 0)
	if err := os.WriteFile(path, []byte("aaaa"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, fixed, fixed); err != nil {
		t.Fatal(err)
	}
	q := Request{Folder: folder}
	file, err := WorkspaceAttachment(t.Context(), q, 1, "fixture.txt")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("bbbb"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, fixed, fixed); err != nil {
		t.Fatal(err)
	}
	q.Files = []Material{file}
	body, err := ReadAttachment(t.Context(), q, 1, ".")
	if err == nil {
		t.Fatalf("after same-length file update, read returned changed content: %q", body)
	}
}

func TestAttachmentRejectsPDFModifiedWhileExtracting(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "leaf.pdf")
	fixed := time.Unix(1700000000, 0)
	replace := func(msg string) {
		if err := os.WriteFile(path, []byte(msg), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, fixed, fixed); err != nil {
			t.Fatal(err)
		}
	}
	replace("%PDF-test1")
	q := Request{Folder: root}
	file, err := WorkspaceAttachment(t.Context(), q, 1, "leaf.pdf")
	if err != nil {
		t.Fatal(err)
	}
	q.Files = []Material{file}
	q.ExtractPDF = func(_ context.Context, _ *os.File) (string, error) { replace("%PDF-test2"); return "other text", nil }
	if result, err := ReadAttachment(t.Context(), q, 1, "."); err == nil || result != "" {
		t.Fatal("changed PDF returned", result)
	}
}
