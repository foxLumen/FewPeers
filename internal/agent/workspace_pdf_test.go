//go:build unix

package agent

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkspacePDFUsesAuthorizedFileOnly(t *testing.T) {
	in := Request{Folder: t.TempDir(), Related: []string{t.TempDir()}, Permission: "readonly"}
	const binary = "%PDF-1.4\n\xff"
	seedFile(t, in.Folder, "参考.PDF", "not a PDF")
	path := seedFile(t, in.Related[0], "参考.PDF", binary)
	extract := func(_ context.Context, file *os.File) (string, error) {
		if _, err := file.WriteString("forbidden"); err == nil {
			t.Fatal("writable descriptor")
		}
		body, err := io.ReadAll(file)
		if err != nil || string(body) != binary {
			t.Fatal("wrong input or unexpected stream offset")
		}
		return "参考正文", nil
	}
	if text, err := ReadWorkspacePDF(t.Context(), in, 2, "参考.PDF", extract); err != nil || text != "参考正文" {
		t.Fatal("missing text", err)
	}
	if body, err := ReadWorkspaceFile(t.Context(), in, 2, "参考.PDF"); body != "" || !errors.Is(err, errText) {
		t.Fatal("model text tool must not use the PDF reader")
	}
	seedFile(t, in.Folder, ".hidden.pdf", binary)
	seedFile(t, in.Folder, "empty.pdf", "")
	large := seedFile(t, in.Folder, "large.pdf", binary)
	if err := os.Truncate(large, (20<<20)+1); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path, filepath.Join(in.Folder, "alias.pdf")); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(path, filepath.Join(in.Folder, "hard.pdf")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"参考.PDF", "alias.pdf", "hard.pdf", "empty.pdf", "large.pdf", ".hidden.pdf", "../out.pdf", path} {
		body, err := ReadWorkspacePDF(t.Context(), in, 1, name, func(context.Context, *os.File) (string, error) {
			t.Fatalf("unsafe input passed to extractor: %s", filepath.Base(name))
			return "", nil
		})
		if err == nil || body != "" {
			t.Errorf("accepted unsafe input: %s", filepath.Base(name))
		}
	}
}

func TestWorkspacePDFRejectsStaleOrInvalidResults(t *testing.T) {
	in := Request{Folder: t.TempDir(), Permission: "readonly"}
	const name = "book.pdf"
	path := seedFile(t, in.Folder, name, "%PDF-1.4\ncontent")
	for _, invalid := range []string{" \n", "x\x00", "\xff", strings.Repeat("文", MaxFileRunes+1)} {
		body, err := ReadWorkspacePDF(t.Context(), in, 1, name, func(context.Context, *os.File) (string, error) {
			return invalid, nil
		})
		if body != "" || err == nil {
			t.Error("unsafe extracted text returned")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	text, err := ReadWorkspacePDF(ctx, in, 1, name, func(context.Context, *os.File) (string, error) {
		cancel()
		return "cancelled", nil
	})
	if !errors.Is(err, context.Canceled) || text != "" {
		t.Fatal("returned cancelled result")
	}
	text, err = ReadWorkspacePDF(t.Context(), in, 1, name, func(context.Context, *os.File) (string, error) {
		if err := os.Rename(path, path+".old"); err != nil {
			t.Fatal(err)
		}
		seedFile(t, in.Folder, name, "replaced")
		return "stale", nil
	})
	if err == nil || text != "" {
		t.Fatal("returned a stale reference to a different file")
	}
}
