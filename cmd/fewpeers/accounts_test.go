package main

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fewpeers/internal/agent"
	"fewpeers/internal/workbench"
)

const workID = "00112233445566778899aabbccddeeff"
const homeID = "ffeeddccbbaa99887766554433221100"

type accountWire struct{ seen []string }

func (a *accountWire) RoundTrip(req *http.Request) (*http.Response, error) {
	a.seen = append(a.seen, req.URL.Host+" "+req.Header.Get("Authorization"))
	return (testTransport{}).RoundTrip(req)
}
func rejectAccount(t *testing.T, b *bridge, method string, args data) {
	t.Helper()
	raw, _ := json.Marshal(args)
	if _, err := b.dispatch(method, raw); err == nil {
		t.Fatalf("%s should have refused request", method)
	}
}

func TestAccountRouting(t *testing.T) {
	b, out, dir := newTestBridge(t)
	wire := new(accountWire)
	old := http.DefaultTransport
	http.DefaultTransport = wire
	defer func() { http.DefaultTransport = old }()
	target := func(id string) data {
		dst := data{"route": "deepseek", "model": "standard"}
		if id != "" {
			dst["accountID"] = id
		}
		return dst
	}
	set := func(id, key string) { invoke(t, b, "key.set", data{"route": "deepseek", "accountID": id, "key": key}) }
	save := func(id, name string, def bool) {
		invoke(t, b, "target.save", data{"target": target(id), "name": name, "makeDefault": def})
	}
	set("", "legacy-secret")
	rejectAccount(t, b, "target.save", data{"target": target(workID), "name": "未配置"})
	set(workID, "work-secret")
	save(workID, "工作", true)
	set(homeID, "home-secret")
	save(homeID, "家里", false)
	save(homeID, "个人", false)
	snap := invoke(t, b, "snapshot", data{})
	st := snap["workspace"].(map[string]any)
	if st["default"].(map[string]any)["accountID"] != workID || len(st["accounts"].([]any)) != 2 {
		t.Fatal("account choices collided")
	}
	raw, _ := json.Marshal(snap)
	stored, err := os.ReadFile(filepath.Join(dir, "workspace.json"))
	if err != nil || strings.Contains(string(raw)+string(stored)+out.String(), "-secret") {
		t.Fatal("missing snapshot or leaked credential")
	}
	run := func(id, route string) error {
		var dst agent.Target
		raw, _ := json.Marshal(target(id))
		if err := json.Unmarshal(raw, &dst); err != nil {
			t.Fatal(err)
		}
		dst.Route = route
		_, err := b.Run(context.Background(), agent.Request{Target: dst, Messages: []agent.Message{{Role: "user", Content: "test"}}}, func(agent.Progress) {})
		return err
	}
	for _, id := range []string{homeID, workID, ""} {
		if err := run(id, "deepseek"); err != nil {
			t.Fatal(err)
		}
	}
	if strings.Join(wire.seen, ",") != "api.deepseek.com Bearer home-secret,api.deepseek.com Bearer work-secret,api.deepseek.com Bearer legacy-secret" {
		t.Fatal("wrong credential")
	}
	if run(homeID, "glm") == nil {
		t.Fatal("cross-route billing")
	}
	rejectAccount(t, b, "key.set", data{"route": "deepseek", "accountID": "../invalid", "key": "invalid"})
	rejectAccount(t, b, "account.remove", data{"target": target(workID)})
	set(workID, "")
	if run(workID, "deepseek") == nil {
		t.Fatal("unexpected fallback to another credential")
	}
	invoke(t, b, "account.remove", data{"target": target(workID)})
	if b.store.State().Default != nil || run(workID, "deepseek") == nil || len(wire.seen) != 3 {
		t.Fatal("removed account accepted")
	}
	if err := run(homeID, "deepseek"); err != nil {
		t.Fatal(err)
	}
}

func TestLocalBindingRequiresProbe(t *testing.T) {
	b, _, _ := newTestBridge(t)
	target := data{"route": "codex", "accountID": workID}
	p := b.store.State().Projects[0].ID
	rejectAccount(t, b, "target.save", data{"target": target, "name": "个人"})
	a := invoke(t, b, "connection.probe", data{"projectID": p, "route": "codex"})
	if a["accountID"] != workID {
		t.Fatal("no verified identity")
	}
	rejectAccount(t, b, "target.save", data{"projectID": p, "probeID": a["probeID"], "target": data{"route": "codex", "accountID": homeID}, "name": "其他"})
	invoke(t, b, "target.save", data{"projectID": p, "probeID": a["probeID"], "target": target, "name": "个人"})
	// A new default model for the old connection must not select a different identity.
	invoke(t, b, "target.save", data{"target": target, "name": "个人", "makeDefault": true})
	invoke(t, b, "target.save", data{"target": data{"route": "codex", "model": "legacy"}})
	if b.store.State().Default.AccountID != workID {
		t.Fatal("unbound connector supplanted named default")
	}
	invoke(t, b, "account.remove", data{"target": target})
}

func TestAccountMalformedUpdateAndHistory(t *testing.T) {
	b, _, _ := newTestBridge(t)
	wire := new(accountWire)
	old := http.DefaultTransport
	http.DefaultTransport = wire
	defer func() { http.DefaultTransport = old }()
	invoke(t, b, "key.set", data{"route": "glm", "key": "preserve"})
	for _, id := range []any{nil, "invalid", 42, false, strings.ToUpper(workID)} {
		rejectAccount(t, b, "key.set", data{"route": "glm", "accountID": id, "key": ""})
	}
	if b.keys.get("glm") != "preserve" {
		t.Fatal("malformed update affected legacy account")
	}
	rejectAccount(t, b, "key.set", data{"route": "glm"})
	for _, route := range []string{"glm", "gemini"} {
		invoke(t, b, "key.set", data{"route": route, "accountID": homeID, "key": "only-for-" + route})
	}
	g := agent.Target{Route: "glm", Model: "test", AccountID: homeID}
	invoke(t, b, "target.save", data{"target": g, "name": "个人"})
	rejectAccount(t, b, "target.save", data{"target": agent.Target{Route: "gemini", Model: "test", AccountID: homeID}, "name": "意外复用"})
	invoke(t, b, "key.set", data{"route": "glm", "accountID": workID, "key": "test-work"})
	rejectAccount(t, b, "target.save", data{"target": agent.Target{Route: "glm", Model: "test", AccountID: workID}, "name": "个人"})
	// Removed accounts remain identifiable on old chats. Neither retries nor
	// reviews may silently use the still-present key in the legacy slot.
	p := b.store.State().Projects[0].ID
	for _, bad := range []any{nil, "", "bad-id", false} {
		dst := data{"route": "glm", "accountID": bad, "model": "test"}
		rejectAccount(t, b, "chat.send", data{"projectID": p, "prompt": "test", "targets": []data{dst}})
	}
	invoke(t, b, "key.set", data{"route": "glm", "accountID": homeID, "key": ""})
	invoke(t, b, "account.remove", data{"target": g})
	rejectAccount(t, b, "chat.send", data{"projectID": p, "prompt": "test", "targets": []agent.Target{g}})
	if len(wire.seen) > 0 {
		t.Fatal("unexpected API call")
	}
}

func TestRetryWithMissingKeyPreservesPartial(t *testing.T) {
	for _, removed := range []bool{false, true} {
		b, _, dir := newTestBridge(t)
		dst := agent.Target{Route: "deepseek", Model: "model", AccountID: homeID}
		invoke(t, b, "key.set", data{"route": dst.Route, "key": "legacy-key"})
		invoke(t, b, "key.set", data{"route": dst.Route, "key": "home-key", "accountID": homeID})
		invoke(t, b, "target.save", data{"target": dst, "name": "临时"})
		wire := new(accountWire)
		old := http.DefaultTransport
		http.DefaultTransport = wire
		t.Cleanup(func() { http.DefaultTransport = old })
		p := b.store.State().Projects[0].ID
		sent := invoke(t, b, "chat.send", data{"projectID": p, "prompt": "工具结束信息缺失", "targets": []agent.Target{dst}})
		b.service.Wait()
		r := b.store.State().Chats[0].Turns[0].Replies[0]
		if r.Text == "" || r.Status != "failed" {
			t.Fatal("expected partial reply")
		}
		invoke(t, b, "key.set", data{"route": dst.Route, "accountID": homeID, "key": ""})
		if removed {
			invoke(t, b, "account.remove", data{"target": dst})
		}
		path := filepath.Join(dir, "workspace.json")
		before, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		rejectAccount(t, b, "chat.retry", data{"chatID": sent["id"], "replyID": r.ID})
		b.service.Wait()
		after, err := os.ReadFile(path)
		if err != nil || string(after) != string(before) || len(wire.seen) != 1 {
			t.Fatal("unavailable account rewrote reply or issued request")
		}
	}
}

func (*recorder) ProbeIdentity(ctx context.Context, route, folder string) (string, string, error) {
	if route == "codex" {
		return workID, "c***@example.invalid", nil
	}
	return "", "", nil
}

func TestRenameCannotRedirectDefaultEvenWithoutCredential(t *testing.T) {
	b, _, _ := newTestBridge(t)
	account := agent.Target{Route: "deepseek", AccountID: workID, Model: "first"}
	configured := agent.Target{Route: "deepseek", AccountID: workID, Executor: "codex", Model: "new", Effort: "high"}
	if err := b.store.SaveAccount(account, "原名", false); err != nil {
		t.Fatal(err)
	}
	if err := b.store.SaveModelRule(workbench.ModelRule{Target: configured}, true); err != nil {
		t.Fatal(err)
	}
	invoke(t, b, "target.save", data{"target": account, "name": "新名"})
	if got := b.store.State(); got.Default == nil || *got.Default != configured || got.Accounts[0].Name != "新名" {
		t.Fatal("rename changed a separate model preference")
	}
	rejectAccount(t, b, "target.save", data{"target": configured, "name": "新名", "makeDefault": true})
}
