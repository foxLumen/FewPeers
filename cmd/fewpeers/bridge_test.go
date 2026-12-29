package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fewpeers/internal/agent"
	"fewpeers/internal/workbench"
)

func fixtureNativeVersion(route, turn string) string {
	digest := sha256.Sum256([]byte(route + "/" + turn))
	if route == "codex" || route == "pi" {
		return agent.NativeCheckpoint(turn, digest)
	}
	return "acp1/" + hex.EncodeToString(digest[:])
}

type recorder struct{ nativeCalls int }

func (r *recorder) Available(route string) bool { return route == "codex" }
func (r *recorder) Run(_ context.Context, q agent.Request, emit func(agent.Progress)) (agent.Result, error) {
	emit(agent.Progress{Delta: "一段回答"})
	return agent.Result{NativeID: q.NativeID, NativeVersion: fixtureNativeVersion(q.Target.Route, "version")}, nil
}
func (r *recorder) Probe(context.Context, string, string) error { return nil }
func (r *recorder) Folder(_, folder string) (string, error)     { return folder, nil }
func (r *recorder) List(context.Context, string, string) ([]agent.Session, bool, error) {
	return []agent.Session{{Title: "本机历史", Target: agent.Target{Route: "codex", LoginID: workID}, NativeID: "native-private"}}, false, nil
}
func (r *recorder) Read(_ context.Context, s agent.Session, _ string) (agent.Session, error) {
	r.nativeCalls++
	s.Version = fixtureNativeVersion(s.Target.Route, "latest")
	s.Preview = "预览内容"
	return s, nil
}

func newTestBridge(t *testing.T) (*bridge, *bytes.Buffer, string) {
	t.Helper()
	dir := t.TempDir()
	st, err := workbench.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	out := new(bytes.Buffer)
	b := newBridge(st, &recorder{}, out)
	t.Cleanup(func() { b.close(); st.Close() })
	return b, out, dir
}

func invoke(t *testing.T, b *bridge, method string, args any) map[string]any {
	t.Helper()
	payload, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	value, err := b.dispatch(method, payload)
	if err != nil {
		t.Fatalf("%s: %v", method, err)
	}
	raw, _ := json.Marshal(value)
	var result map[string]any
	if json.Unmarshal(raw, &result) != nil {
		t.Fatalf("bad result for %s", method)
	}
	return result
}

func TestPipeRequests(t *testing.T) {
	b, out, _ := newTestBridge(t)
	read, write := io.Pipe()
	done := make(chan struct{})
	go func() { b.serve(read); close(done) }()
	wire := `{"id":"1","method":"project.save","params":{"name":"资料组"}}` + "\n" +
		`{"id":"2","method":"snapshot","params":{}}` + "\n" +
		`{"id":"3","method":"shell","params":{"cmd":"sensitive-untrusted"}}` + "\n" +
		`{"id":"4","method":"chat.send","params":false}` + "\n"
	if _, err := write.Write([]byte(wire)); err != nil {
		t.Fatal(err)
	}
	write.Close()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("bridge didn't finish")
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 4 || !strings.Contains(lines[1], "资料组") || !strings.Contains(lines[2], "error") || !strings.Contains(lines[3], "error") || strings.Contains(out.String(), "sensitive-untrusted") {
		t.Fatal(out.String())
	}
}

func TestCredentialIsolationAndDefaults(t *testing.T) {
	b, out, dir := newTestBridge(t)
	invoke(t, b, "key.set", map[string]any{"route": "deepseek", "key": "secret-only-in-memory", "remembered": false})
	invoke(t, b, "target.save", map[string]any{"target": agent.Target{Route: "deepseek", Model: "test-model"}, "makeDefault": true})
	snap := invoke(t, b, "snapshot", struct{}{})
	raw, _ := json.Marshal(snap)
	disk, err := os.ReadFile(filepath.Join(dir, "workspace.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw)+out.String()+string(disk), "secret-only-in-memory") {
		t.Fatal("leaked key")
	}
	if !strings.Contains(string(raw), "test-model") || !strings.Contains(string(raw), "deepseek") {
		t.Error("model lost")
	}
	if _, err := b.dispatch("key.set", []byte(`{"route":"codex","key":"sensitive"}`)); err == nil {
		t.Error("subscription key accepted")
	}
	if _, err := b.dispatch("target.save", []byte(`{"target":{"route":"codex","model":"--unsafe"}}`)); err == nil {
		t.Error("bad model accepted")
	}
}

func TestPickerRequiresSelectionAndProject(t *testing.T) {
	b, out, _ := newTestBridge(t)
	first := b.store.State().Projects[0].ID
	second := invoke(t, b, "project.save", map[string]string{"name": "另一项目"})["id"].(string)
	list := invoke(t, b, "history.list", map[string]string{"projectID": first, "route": "codex"})
	key := list["items"].([]any)[0].(map[string]any)["key"].(string)
	pick := map[string]string{"key": key, "projectID": first}
	for _, p := range []map[string]string{pick, {"key": "guess", "projectID": first}} {
		raw, _ := json.Marshal(p)
		if _, err := b.dispatch("history.open", raw); err == nil {
			t.Error("accepted without preview")
		}
	}
	if _, err := b.dispatch("history.preview", []byte(`{"key":"`+key+`","projectID":"`+second+`"}`)); err == nil {
		t.Error("cross-directory preview")
	}
	pre := invoke(t, b, "history.preview", pick)
	if pre["preview"] != "预览内容" {
		t.Fatal(pre)
	}
	c := invoke(t, b, "history.open", pick)
	if c["id"] == nil {
		t.Fatal(c)
	}
	sent := invoke(t, b, "chat.send", workbench.Send{ProjectID: first, ChatID: c["id"].(string), Prompt: "再问", Targets: []agent.Target{{Route: "codex", LoginID: workID}}})
	b.service.Wait()
	state := invoke(t, b, "snapshot", struct{}{})
	raw, _ := json.Marshal([]any{pre, c, sent, state, list})
	surfaced := string(raw) + out.String()
	if strings.Contains(surfaced, "native-private") || strings.Contains(surfaced, "private-thread") {
		t.Error("native state leaked")
	}
	if !strings.Contains(surfaced, "一段回答") || !strings.Contains(surfaced, "changed") {
		t.Error("no live/finished event")
	}
}

func TestScrubKeepsPublicModelButDropsSessionBinding(t *testing.T) {
	reply := workbench.Reply{
		Target: agent.Target{Route: "pi", Model: "fixture/selected"}, ModelUsed: "fixture/actual",
		NativeID: "thread", NativeVersion: "checkpoint", NativeModel: "fixture/session",
	}
	scrub(&reply)
	if reply.NativeID != "" || reply.NativeVersion != "" || reply.NativeModel != "" ||
		reply.ModelUsed != "fixture/actual" || reply.Target.Model != "fixture/selected" {
		t.Fatal("renderer must receive public models only")
	}
}
