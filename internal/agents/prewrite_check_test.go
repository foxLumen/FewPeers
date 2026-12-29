package agents

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"testing"

	"fewpeers/internal/agent"
)

var errEmptySessionOnly = errors.New("diagnostic blocks any content or unlisted method")

// This writer is installed only by an opt-in empty-session test after
// initialize. A production client never receives the final frame. This
// checks routing through the real adapter, including the last pre-write poll,
// without approvals, inference, session loading or sending a question.
type configurationOnly struct {
	pipe    io.WriteCloser
	blocked int
}

func (g *configurationOnly) Close() error { return g.pipe.Close() }
func (g *configurationOnly) Write(data []byte) (int, error) {
	var msg struct {
		Method string `json:"method"`
		Params object `json:"params"`
	}
	if err := json.Unmarshal(data, &msg); err != nil || msg.Params == nil {
		return 0, errEmptySessionOnly
	}
	if msg.Method == "session/prompt" {
		g.blocked++
		return 0, errEmptySessionOnly
	}
	for _, field := range []string{"prompt", "messages", "message", "content", "text", "images", "files"} {
		if _, ok := msg.Params[field]; ok {
			return 0, errEmptySessionOnly
		}
	}
	switch msg.Method {
	case "session/new", "session/set_mode", "session/set_model", "session/set_config_option", "cursor/list_available_models":
		return g.pipe.Write(data)
	default:
		return 0, errEmptySessionOnly
	}
}

type captureWrites struct{ bytes.Buffer }

func (*captureWrites) Close() error { return nil }

func TestEmptySessionGuardNeverForwardsContent(t *testing.T) {
	sink := new(captureWrites)
	g := &configurationOnly{pipe: sink}
	for _, frame := range []string{
		`{"method":"session/prompt","params":{"prompt":[{"type":"text","text":""}]}}`,
		`{"method":"session/load","params":{}}`,
		`{"method":"session/new","params":{"prompt":"no"}}`,
		`{"method":"session/new","params":{}}{"method":"session/prompt"}`,
		`{"method":"session/new","params":null}`,
		`{"method":"session/new","params":`,
		`{"method":"future","params":{}}`,
	} {
		if n, err := g.Write([]byte(frame)); n != 0 || err == nil || sink.Len() != 0 {
			t.Fatal("diagnostic passed an unexpected frame")
		}
	}
	allowed := `{"method":"session/new","params":{"cwd":"."}}`
	if n, err := g.Write([]byte(allowed)); err != nil || n != len(allowed) || sink.String() != allowed || g.blocked != 1 {
		t.Fatal("unexpected handshake")
	}
}

func checkInstalledBeforeWrite(t *testing.T, ctx context.Context, m *Manager, p *peerProcess, dir string, target agent.Target, loginID string) {
	t.Helper()
	guard := &configurationOnly{pipe: p.in}
	p.in = guard
	root, err := openNativeWorkspace(dir)
	if err != nil {
		t.Fatal("temporary location")
	}
	defer root.dir.Close()
	p.workspace = root
	if loginID == "" || p.login.id != loginID {
		t.Fatal("unverified login")
	}
	state, err := m.subscription(ctx, target.Route, dir, p.login)
	if err != nil {
		t.Fatal("subscription check", err)
	}
	rechecked := false
	p.checkBilling = func() error {
		current, err := m.subscription(ctx, target.Route, dir, p.login)
		if err != nil {
			return err
		}
		if current.catalog.Plan != state.catalog.Plan || current.mode != state.mode {
			return errBillingUnknown
		}
		rechecked = true
		return nil
	}
	target.AccountID = loginID
	q := agent.Request{Target: target, Folder: dir, Permission: "readonly"}
	_, err = p.runACP(q, func(agent.Progress) { t.Error("unexpected reply in configuration test") })
	if !errors.Is(err, errProtocol) || guard.blocked != 1 || !rechecked {
		t.Fatalf("did not reach the final local write guard: %v, blocked=%d, rechecked=%t", err, guard.blocked, rechecked)
	}
	t.Log("billing state rechecked; empty frame blocked locally at the pipe; no prompt forwarded")
}
