package agents

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"os"
	"os/exec"
	"strings"
	"time"

	"fewpeers/internal/agent"
)

type object = map[string]any

type peerProcess struct {
	ctx          context.Context
	cmd          *exec.Cmd
	in           io.WriteCloser
	out          *bufio.Scanner
	stdout       *os.File
	source       io.LimitedReader
	buffered     int
	seq          int
	canLoad      bool
	canList      bool
	canImage     bool
	modelState   object
	relay        *apiRelay
	scratch      string
	login        loginIdentity
	recheck      func() (loginIdentity, error)
	checkBilling func() error
	cursor       *cursorChoice
	workspace    *nativeWorkspace
	resumeACP    *acpResumeGuard
	resumeCodex  handler
}

func (m *Manager) command(ctx context.Context, route, folder string, args ...string) *exec.Cmd {
	// Never inherit provider credentials, dynamic library overrides or project PATH entries.
	cmd := exec.CommandContext(ctx, m.paths[route], args...)
	cmd.Dir = folder
	cmd.Env = []string{"HOME=" + m.home, "PATH=" + m.path, "LANG=en_US.UTF-8", "TERM=dumb", "NO_COLOR=1"}
	for _, k := range []string{"TMPDIR", "USER", "LOGNAME", "__CF_USER_TEXT_ENCODING"} {
		if value := os.Getenv(k); value != "" {
			cmd.Env = append(cmd.Env, k+"="+value)
		}
	}
	configureProcess(cmd)
	cmd.WaitDelay = 500 * time.Millisecond
	return cmd
}

// Short-lived login, billing and catalog probes can also leave workers
// behind after returning a successful result.
func (m *Manager) commandOutput(ctx context.Context, route, folder string, args ...string) ([]byte, error) {
	cmd := m.command(ctx, route, folder, args...)
	out, err := cmd.Output()
	retireProcessGroup(cmd)
	return out, err
}

func (m *Manager) connect(ctx context.Context, t agent.Target, folder, id string) (*peerProcess, error) {
	return m.connectPinned(ctx, t, folder, id, false, nil)
}

// temporaryTrust only applies to a user-approved Cursor invocation in this
// exact workspace. Never let the flag reach normal discovery or history reads.
func (m *Manager) connectScoped(ctx context.Context, t agent.Target, folder, id string, temporaryTrust bool) (*peerProcess, error) {
	return m.connectPinned(ctx, t, folder, id, temporaryTrust, nil)
}

func (m *Manager) connectPinned(ctx context.Context, t agent.Target, folder, id string, temporaryTrust bool, workspace *nativeWorkspace) (*peerProcess, error) {
	if temporaryTrust && t.Route != "cursor" {
		return nil, errAccess
	}
	if !m.Available(t.Route) {
		return nil, errMissing
	}
	if err := workspace.check(); err != nil {
		return nil, err
	}
	lookup := func() (loginIdentity, error) { return m.checkLogin(ctx, t.Route, folder) }
	login, err := lookup()
	if err != nil {
		return nil, err
	}
	if t.Route != "codex" && t.AccountID != "" && t.AccountID != login.id {
		return nil, errAccount
	}
	var args []string
	var choice *cursorChoice
	switch t.Route {
	case "codex":
		args = []string{"app-server"}
	case "antigravity":
		args = []string{"acp", "--sandbox", "--disable-telemetry", "--include-default-customizations=false", "--process-per-session"}
	case "cursor":
		args = []string{"acp", "--mode", "ask", "--sandbox", "enabled"}
		if temporaryTrust {
			args = append([]string{"--trust"}, args...)
		}
		if id == "" && t.Model != "" {
			choice, err = m.cursorSelection(ctx, login.id, folder, t)
			if err != nil {
				return nil, err
			}
			literal := t.WireChoice().Model
			if choice != nil {
				literal = choice.argument
			}
			args = append(args, "--model", literal)
		}
	case "grok":
		args = []string{"--no-auto-update", "--permission-mode", "plan", "--no-memory", "--no-subagents", "--disable-web-search", "--tools", "Read", "agent", "--no-leader"}
		if id == "" && t.Model != "" {
			args = append(args, "--model", t.Model)
		}
		if id == "" && t.Effort != "" {
			args = append(args, "--reasoning-effort", t.Effort)
		}
		args = append(args, "stdio")
	case "pi":
		args = []string{"--mode", "rpc", "--offline", "--no-extensions", "--no-tools", "--no-mcp", "--no-skills", "--no-context-files", "--no-prompt-templates", "--no-approve"}
		if t.Model != "" {
			provider, model, ok := strings.Cut(t.Model, "/")
			if !ok || !validID.MatchString(provider) || !modelID.MatchString(model) {
				return nil, errModel
			}
			args = append(args, "--provider", provider, "--model", model)
		}
		if t.Effort != "" {
			args = append(args, "--thinking", t.Effort)
		}
		if id != "" {
			args = append(args, "--session", id)
		}
	default:
		return nil, errMissing
	}
	cmd := m.command(ctx, t.Route, folder, args...)
	var scratch string
	if t.Route != "codex" && t.Route != "pi" {
		scratch, err = m.protectACP(cmd, t.Route)
		if err != nil {
			return nil, err
		}
	}
	if temporaryTrust {
		cmd.Env = append(cmd.Env, "CURSOR_DATA_DIR="+scratch)
	}
	var p *peerProcess
	if err = workspace.check(); err == nil {
		p, err = startProcess(ctx, cmd)
	}
	if err != nil {
		if scratch != "" {
			_ = os.RemoveAll(scratch)
		}
		return nil, err
	}
	p.scratch = scratch
	p.cursor = choice
	p.workspace = workspace
	p.login, p.recheck = login, lookup
	switch t.Route {
	case "codex":
		err = p.initCodex()
		p.recheck = p.codexLogin
		if err == nil && t.AccountID != "" && t.AccountID != p.login.id {
			err = errAccount
		}
	case "pi": // Pi has no initialize request.
	default:
		err = p.initACPFor(t.Route)
	}
	if err != nil {
		p.close()
		return nil, err
	}
	return p, nil
}

func startProcess(ctx context.Context, cmd *exec.Cmd) (*peerProcess, error) {
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, errProtocol
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		in.Close()
		return nil, errProtocol
	}
	if err = cmd.Start(); err != nil {
		in.Close()
		stdout.Close()
		return nil, errMissing
	}
	p := &peerProcess{ctx: ctx, cmd: cmd, in: in}
	p.setOutput(stdout)
	return p, nil
}

func (p *peerProcess) setOutput(stdout io.Reader) {
	p.stdout, _ = stdout.(*os.File)
	p.source = io.LimitedReader{R: stdout, N: math.MaxInt64}
	p.out = bufio.NewScanner(&p.source)
	p.out.Buffer(make([]byte, 32*1024), 24<<20)
	p.out.Split(func(data []byte, atEOF bool) (int, []byte, error) {
		advance, token, err := bufio.ScanLines(data, atEOF)
		p.buffered = len(data) - advance
		return advance, token, err
	})
}

func (p *peerProcess) close() {
	if p.scratch != "" {
		defer os.RemoveAll(p.scratch)
	}
	p.in.Close()
	done := make(chan struct{})
	go func() { _ = p.cmd.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(320 * time.Millisecond):
		_ = p.cmd.Cancel()
		select {
		case <-done:
		case <-time.After(500 * time.Millisecond):
			// The goroutine still owns Wait if the OS delays reaping.
		}
	}
	// A graceful EOF only confirms the direct child has stopped.
	retireProcessGroup(p.cmd)
}

func (p *peerProcess) send(msg object) error {
	return p.sendChecked(msg, nil)
}

func (p *peerProcess) sendChecked(msg object, beforeWrite func() error) error {
	if err := p.ctx.Err(); err != nil {
		return err
	}
	data, err := json.Marshal(msg)
	if err != nil {
		return errProtocol
	}
	data = append(data, '\n')
	if beforeWrite != nil {
		if err := beforeWrite(); err != nil {
			return err
		}
		if err := p.ctx.Err(); err != nil {
			return err
		}
	}
	if n, err := p.in.Write(data); err != nil || n != len(data) {
		return errProtocol
	}
	return nil
}
func (p *peerProcess) next() (object, error) {
	for {
		msg, err := p.scan()
		if msg != nil || err != nil {
			return msg, err
		}
	}
}

// scan consumes one line, including a blank line. A caller draining an
// idle pipe must recheck readability before trying to consume another line.
func (p *peerProcess) scan() (object, error) {
	more := p.out.Scan()
	if err := p.ctx.Err(); err != nil {
		return nil, err
	}
	if !more {
		return nil, errProtocol
	}
	return decodeFrame(p.out.Bytes())
}

func decodeFrame(line []byte) (object, error) {
	raw := bytes.TrimSpace(line)
	if len(raw) == 0 {
		return nil, nil
	}
	var msg object
	if json.Unmarshal(raw, &msg) != nil || msg == nil {
		return nil, errProtocol
	}
	return msg, nil
}

// A rejected event can precede the final usage receipt. Only inspect a
// bounded tail of this exchange without dispatching tools or replies.
func (p *peerProcess) readFinalUsage(observe func(msg object) bool) {
	deadline := time.Now().Add(500 * time.Millisecond)
	if p.stdout == nil || p.stdout.SetReadDeadline(deadline) != nil {
		return
	}
	defer p.stdout.SetReadDeadline(time.Time{})
	remaining := 32 << 10
	p.source.N = int64(max(0, remaining-p.buffered))
	for range 16 {
		if p.ctx.Err() != nil || time.Now().After(deadline) || !p.out.Scan() {
			return
		}
		// Scanner may already hold frames read before the limit was set.
		remaining -= len(p.out.Bytes()) + 1
		if remaining < 0 {
			return
		}
		msg, err := decodeFrame(p.out.Bytes())
		if err != nil || msg != nil && !observe(msg) {
			return
		}
	}
}

func obj(x any) object   { v, _ := x.(object); return v }
func arr(x any) []any    { v, _ := x.([]any); return v }
func str(x any) string   { v, _ := x.(string); return v }
func number(x any) int64 { n, _ := x.(float64); return int64(n) }

type handler func(method string, params object) error

func (p *peerProcess) outputReady() (bool, error) {
	if p.buffered > 0 {
		return true, nil
	}
	ready, err := processOutputReady(p.stdout)
	if err != nil {
		return false, errProtocol
	}
	return ready, nil
}

// ACP configuration and Codex thread activity can change while checking
// the account. Consume frames already buffered by Scanner or readable on the pipe
// before writing the prompt. Neither waiting for quiet nor sending another
// RPC would make the remote state atomic with our write.
func (p *peerProcess) drainACP(h handler) error {
	if p.stdout == nil {
		return errProtocol
	}
	for frames := 0; ; frames++ {
		ready, err := p.outputReady()
		if err != nil {
			return err
		}
		if !ready {
			if err := p.workspace.check(); err != nil {
				return err
			}
			// A notification can arrive during the directory check.
			// The caller already encoded the prompt before this last poll.
			ready, err = p.outputReady()
			if err != nil {
				return err
			}
			if !ready {
				return nil
			}
		}
		if frames == 64 {
			return errProtocol
		}
		if frames == 0 {
			// A writer can split a ready frame across pipe writes. Complete
			// the frame within a bound, or fail without sending any content.
			if err := p.stdout.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
				return errProtocol
			}
			defer p.stdout.SetReadDeadline(time.Time{})
		}
		msg, err := p.scan()
		if err != nil {
			return err
		}
		if msg == nil {
			continue
		}
		if str(msg["method"]) == "" {
			return errProtocol
		}
		if err := p.handle(msg, h); err != nil {
			return err
		}
	}
}

func (p *peerProcess) call(method string, params object, h handler) (object, error) {
	return p.callChecked(method, params, h, nil)
}

func (p *peerProcess) callChecked(method string, params object, h handler, beforeWrite func() error) (object, error) {
	p.seq++
	if err := p.sendChecked(object{"jsonrpc": "2.0", "method": method, "params": params, "id": p.seq}, beforeWrite); err != nil {
		return nil, err
	}
	for {
		msg, err := p.next()
		if err != nil {
			return nil, err
		}
		if str(msg["method"]) != "" {
			if err := p.handle(msg, h); err != nil {
				return nil, err
			}
			continue
		}
		if number(msg["id"]) != int64(p.seq) {
			continue
		}
		if msg["error"] != nil {
			return nil, remoteError(msg["error"])
		}
		return obj(msg["result"]), nil
	}
}

func (p *peerProcess) handle(msg object, h handler) error {
	method := str(msg["method"])
	if p.resumeCodex != nil {
		if err := p.resumeCodex(method, obj(msg["params"])); err != nil {
			return err
		}
	}
	if msg["id"] != nil {
		response := object{"jsonrpc": "2.0", "id": msg["id"]}
		if method == "session/request_permission" {
			response["result"] = object{"outcome": object{"outcome": "cancelled"}}
		} else {
			response["error"] = object{"code": -32601, "message": "Client capability not available"}
		}
		return p.send(response)
	}
	if h != nil {
		return h(method, obj(msg["params"]))
	}
	return nil
}

var errMissingMethod = errors.New("原应用未提供这项功能")
var errWorkspaceTrust = errors.New("Cursor 尚未信任当前工作区。请在 Cursor 中核对目录后重试")

// Keep raw server messages (which can contain tokens, prompts and paths) out of user state.
func remoteError(payload any) error {
	// The method name itself may contain "model". JSON-RPC's missing
	// method code takes precedence over any words in the human message.
	problem := obj(payload)
	if problem["code"] == float64(-32601) || strings.EqualFold(str(problem["message"]), "method not found") {
		return errMissingMethod
	}
	raw, _ := json.Marshal(payload)
	text := strings.ToLower(string(raw))
	switch {
	case strings.Contains(text, "workspace trust required"):
		return errWorkspaceTrust
	case strings.Contains(text, "modelprovidermismatch"), strings.Contains(text, "provider mismatch"):
		return errProvider
	case strings.Contains(text, "locked"), strings.Contains(text, "busy"), strings.Contains(text, "in use"), strings.Contains(text, "active turn"), strings.Contains(text, "conflict"):
		return errConflict
	case strings.Contains(text, "quota"), strings.Contains(text, "rate limit"), strings.Contains(text, "usage limit"):
		return errors.New("原应用暂时受限或额度用完，未切换连接")
	case strings.Contains(text, "auth"), strings.Contains(text, "login"), strings.Contains(text, "sign in"):
		return errAuth
	case strings.Contains(text, "model"):
		return errModel
	case strings.Contains(text, "not found"), strings.Contains(text, "not supported"):
		return errResume
	default:
		return errProtocol
	}
}

func nativeClientInfo() object {
	return object{"name": "fewpeers", "title": "FewPeers", "version": "0.3.0"}
}
