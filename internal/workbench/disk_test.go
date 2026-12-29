package workbench

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestDiskTextRoundTripBeforeRecovery(t *testing.T) {
	for _, tc := range []struct {
		name  string
		value []byte
		valid bool
	}{
		{"invalid-utf8", []byte{0xff}, false},
		{"truncated-utf8", []byte{0xe4, 0xb8}, false},
		{"orphan-high", []byte(`test\ud800`), false},
		{"orphan-low", []byte(`\udfff`), false},
		{"broken-pair", []byte(`\udfff\ud800`), false},
		{"wrong-pair", []byte(`\ud800\u0021`), false},
		{"duplicate", []byte(`first","text":"second`), false},
		{"duplicate-escaped-key", []byte(`first","\u0074ext":"second`), false},
		{"duplicate-case", []byte(`first","Text":"second`), false},
		{"unrecognized", []byte(`first","newField":"unexpected`), false},
		{"ordinary-content", []byte(`first\",\"text\":\"second`), true},
		{"valid-fffd", []byte("替换字符�"), true},
		{"valid-escape", []byte(`内容\ufffd`), true},
		{"valid-emoji", []byte(`\uD83D\uDE03`), true},
		{"valid-literal", []byte(`\\ud800`), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := freshState()
			reply := Reply{ID: "reply", Target: ds, Status: "running", Text: "to-replace"}
			turn := Turn{ID: "turn", Prompt: "问题", Replies: []Reply{reply}}
			st.Chats = []Chat{{ID: "active", Title: "测试对话", ProjectID: st.Projects[0].ID, Turns: []Turn{turn}}}
			raw, err := json.Marshal(st)
			if err != nil {
				t.Fatal(err)
			}
			raw = bytes.Replace(raw, []byte("to-replace"), tc.value, 1)
			dir := t.TempDir()
			path := filepath.Join(dir, "workspace.json")
			if err := os.WriteFile(path, raw, 0600); err != nil {
				t.Fatal(err)
			}
			db, err := Open(dir)
			if err == nil {
				defer db.Close()
			}
			if tc.valid {
				if err != nil {
					t.Fatal("valid unicode refused", err)
				}
				var expected string
				if err = json.Unmarshal(append(append([]byte{'"'}, tc.value...), '"'), &expected); err != nil {
					t.Fatal(err)
				}
				reply = db.State().Chats[0].Turns[0].Replies[0]
				if reply.Text != expected || reply.Status != "stopped" {
					t.Error("did not preserve valid content")
				}
				return
			}
			if err == nil {
				t.Error("accepted lossy text")
			}
			after, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(after, raw) {
				t.Error("overwrote previous bytes")
			}
		})
	}
}

func TestFormattedWorkspaceLoadsWithoutRewriting(t *testing.T) {
	st := freshState()
	st.Projects = append(st.Projects, Project{ID: "second", Name: "文字与符号 😃"})
	st.Models = map[string]string{"deepseek": "ds", "glm": "zai"}
	raw, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "workspace.json")
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	db := mustOpen(t, dir)
	if db.State().Projects[1].Name != st.Projects[1].Name {
		t.Error("changed restored content")
	}
	if after, err := os.ReadFile(path); err != nil || !bytes.Equal(after, raw) {
		t.Error("rewrote formatted backup")
	}
}

func FuzzDiskDecoder(f *testing.F) {
	for _, value := range []string{`{}`, `"\\udc00"`, `"\uD800"`, `{"revision":1,"revision":2}`, `{"projects":[{"name":"😃"}]}`} {
		f.Add([]byte(value))
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		var st State
		if decodeDisk(raw, &st) {
			canonical, err := json.Marshal(st)
			if err != nil || !decodeDisk(canonical, &State{}) {
				t.Error("accepted an unreadable snapshot")
			}
		}
	})
}
