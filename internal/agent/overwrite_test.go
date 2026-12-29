//go:build unix

package agent

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
)

func TestOnlyReplaceText(t *testing.T) {
	for _, mode := range []string{"auto", "smart", "full"} {
		for _, test := range []struct{ name, body string }{
			{"report.PDF", "%PDF-1.7\nDocument"},
			{"data.png", "summary"},
			{"notes.txt", "contains\x00nul"},
			{"data", "\xff\xfe"},
			{"large.tsv", strings.Repeat("字", MaxFileRunes+1)},
			{"renamed.txt", "%PDF-1.5\nDocument"},
		} {
			t.Run(mode+"/"+test.name, func(t *testing.T) {
				dir := t.TempDir()
				path := seedFile(t, dir, test.name, test.body)
				request := Request{Folder: dir, Permission: mode, Approve: func(context.Context, Approval) bool {
					t.Error("binary overwrite should never be offered")
					return true
				}}
				err := WriteWorkspaceFile(t.Context(), request, 1, test.name, "报告")
				after, readErr := os.ReadFile(path)
				if err == nil || readErr != nil || string(after) != test.body {
					t.Fatalf("not protected: write=%v read=%v", err, readErr)
				}
			})
		}
	}
}

func TestRejectNewContentsWithSameStamp(t *testing.T) {
	dir := t.TempDir()
	path := seedFile(t, dir, "notes.txt", "before")
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	in := Request{Folder: dir, Permission: "ask", Approve: func(context.Context, Approval) bool {
		seedFile(t, dir, "notes.txt", "edited")
		if err := os.Chtimes(path, before.ModTime(), before.ModTime()); err != nil {
			t.Fatal(err)
		}
		return true
	}}
	err = WriteWorkspaceFile(t.Context(), in, 1, "notes.txt", "rewrite")
	body, readErr := os.ReadFile(path)
	if err == nil || readErr != nil || string(body) != "edited" {
		t.Fatal("intervening update overwritten", err, readErr)
	}
}

func TestEngineStopsOnBinaryOverwrite(t *testing.T) {
	in := prompt("glm")
	in.Folder = t.TempDir()
	in.Permission = "auto"
	original := "%PDF-1.7\n\x00\xff\x80"
	path := seedFile(t, in.Folder, "summary.pdf", original)
	engine := NewEngine(func(string) string { return "fixture" })
	calls := 0
	engine.client.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		defer r.Body.Close()
		calls++
		if calls > 1 {
			t.Fatal("second request after rejected overwrite")
		}
		op := call{Type: "function", ID: "w"}
		op.Function.Name = "write_workspace_file"
		op.Function.Arguments = "{\"path\":\"summary.pdf\",\"text\":\"new report\"}"
		raw, err := json.Marshal([]call{op})
		if err != nil {
			t.Fatal(err)
		}
		answer := "{\"choices\":[{\"message\":{\"tool_calls\":" + string(raw) + "},\"finish_reason\":\"tool_calls\"}]}"
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(answer))}, nil
	})
	_, err := engine.Run(t.Context(), in, nil)
	after, readErr := os.ReadFile(path)
	if readErr != nil || string(after) != original || err == nil || calls != 1 {
		t.Fatalf("original not protected: read=%v write=%v calls=%d", readErr, err, calls)
	}
}
