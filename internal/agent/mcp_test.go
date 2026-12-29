//go:build unix

package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

const testToolList = `{"tools":[{"name":"tools.echo","description":"repeat approved text","inputSchema":{"type":"object","required":["message"],"properties":{"message":{"type":"string"}}},"annotations":{"readOnlyHint":true}}]}`
const testHello = `{"protocolVersion":"2025-06-18","capabilities":{"tools":{}},"serverInfo":{"name":"local","version":"1"}}`

type serverMessage struct {
	ID      int    `json:"id"`
	Method  string `json:"method"`
	JSONRPC string `json:"jsonrpc"`
	Params  struct {
		ProtocolVersion string `json:"protocolVersion"`
		Cursor          string `json:"cursor"`
		Name            string `json:"name"`
		Arguments       struct {
			Message string `json:"message"`
		} `json:"arguments"`
	} `json:"params"`
}

func testMCPResponse(id int, result string) string {
	return fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":%s}`, id, result)
}

// A separate test process acts as a real newline-delimited MCP server.
func TestMCPChild(t *testing.T) {
	if !slices.Contains(os.Args, "--fixture") {
		return
	}
	if os.Getenv("FEWPEERS_TEST_KEY") != "" || os.Getenv("GEMINI_API_KEY") != "" {
		os.Exit(5)
	}
	if err := os.WriteFile("started", []byte(strconv.Itoa(os.Getpid())), 0600); err != nil {
		os.Exit(6)
	}
	if slices.Contains(os.Args, "--hang") {
		time.Sleep(30 * time.Second)
		os.Exit(7)
	}
	if slices.Contains(os.Args, "--corrupt") {
		fmt.Println("opaque-internal-error")
		os.Exit(8)
	}
	input := bufio.NewScanner(os.Stdin)
	ready := false
	for input.Scan() {
		var msg serverMessage
		if json.Unmarshal(input.Bytes(), &msg) != nil || msg.JSONRPC != "2.0" {
			os.Exit(10)
		}
		switch msg.Method {
		case "initialize":
			if msg.ID == 0 || msg.Params.ProtocolVersion == "" {
				os.Exit(11)
			}
			fmt.Println(testMCPResponse(msg.ID, testHello))
		case "notifications/initialized":
			if msg.ID != 0 {
				os.Exit(12)
			}
			ready = true
		case "tools/list":
			if !ready {
				os.Exit(13)
			}
			fmt.Println(`{"jsonrpc":"2.0","method":"notifications/message","params":{"level":"info","data":"do not send"}}`)
			fmt.Println(testMCPResponse(msg.ID, testToolList))
		case "tools/call":
			if msg.Params.Name != "tools.echo" || msg.Params.Arguments.Message != "approved" {
				os.Exit(14)
			}
			if err := os.WriteFile("called", []byte("yes"), 0600); err != nil {
				os.Exit(15)
			}
			fmt.Println(testMCPResponse(msg.ID, `{"content":[{"type":"text","text":"stdio reply"}]}`))
		default:
			os.Exit(16)
		}
	}
	os.Exit(0)
}

func localFixture(t *testing.T, args ...string) Extension {
	t.Helper()
	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return Extension{Kind: "stdio", Name: "fixture", Path: path, Args: append([]string{"-test.run=^TestMCPChild$", "--", "--fixture"}, args...), Enabled: true}
}

func toolModel(t *testing.T, expected string, hits *atomic.Int32) *Engine {
	t.Helper()
	return injectServer(t, func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		for _, private := range []string{"test-deepseek", "fixture-token", "session-token", "do not send", "-test.run", "fixture-credential"} {
			if strings.Contains(string(raw), private) {
				t.Error("secret or local argument leaked to model")
			}
		}
		if r.Header.Get("Authorization") != "Bearer test-deepseek" {
			t.Error("wrong model credential")
		}
		var request struct {
			Tools []struct {
				Function struct {
					Name, Description string
					Parameters        map[string]any
				}
			}
		}
		if json.Unmarshal(raw, &request) != nil {
			t.Error("bad model request")
			return
		}
		switch hits.Add(1) {
		case 1:
			for _, spec := range request.Tools {
				if strings.HasPrefix(spec.Function.Name, "mcp_") {
					if !strings.Contains(spec.Function.Description, "tools.echo") || spec.Function.Parameters["type"] != "object" {
						t.Error("unusable MCP tool schema")
					}
					respondTool(w, spec.Function.Name, `{"message":"approved"}`)
					return
				}
			}
			t.Error("missing tool")
			w.WriteHeader(400)
		case 2:
			if !strings.Contains(string(raw), expected) {
				t.Error("missing server response")
			}
			respondDone(w)
		default:
			t.Error("unexpected inference")
		}
	})
}

func TestStdioMCPDiscoveryAndInvocation(t *testing.T) {
	t.Setenv("FEWPEERS_TEST_KEY", "fixture-credential")
	t.Setenv("GEMINI_API_KEY", "fixture-credential")
	ext := localFixture(t)
	dir := t.TempDir()
	if names, err := ProbeExtension(t.Context(), ext, dir); err != nil || !slices.Equal(names, []string{"tools.echo"}) {
		t.Fatal(names, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "called")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("probe invoked tool")
	}
	in := prompt("deepseek")
	in.Folder = t.TempDir()
	in.Permission = "full"
	in.Extensions = []Extension{ext}
	var approvals []Approval
	in.Approve = func(ctx context.Context, a Approval) bool { approvals = append(approvals, a); return true }
	var hits atomic.Int32
	model := toolModel(t, "stdio reply", &hits)
	result, err := model.Run(t.Context(), in, nil)
	if err != nil || hits.Load() != 2 || result.Metrics.Requests != 2 {
		t.Fatal(result, err)
	}
	if len(approvals) != 2 || !strings.Contains(approvals[0].Detail, ext.Path) || !strings.Contains(approvals[1].Detail, "approved") || !strings.Contains(approvals[1].Detail, "tools.echo") {
		t.Error("missing launch and tool approval")
	}
	if _, err := os.Stat(filepath.Join(in.Folder, "called")); err != nil {
		t.Error("no real invocation")
	}
}

func TestStdioMCPCancelAndMalformedResponse(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ext := localFixture(t, "--hang")
	stopped := make(chan error, 1)
	go func() { _, err := ProbeExtension(ctx, ext, dir); stopped <- err }()
	var pid int
	for ctx.Err() == nil {
		if data, err := os.ReadFile(filepath.Join(dir, "started")); err == nil {
			pid, _ = strconv.Atoi(string(data))
			if pid > 0 {
				break
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	if pid <= 0 {
		t.Fatal("MCP process never started")
	}
	cancel()
	select {
	case err := <-stopped:
		if !errors.Is(err, context.Canceled) {
			t.Error(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("MCP cancellation did not stop child")
	}
	if !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
		t.Fatal("child still running")
	}
	if _, err := ProbeExtension(t.Context(), localFixture(t, "--corrupt"), t.TempDir()); err == nil || strings.Contains(err.Error(), "opaque-internal-error") {
		t.Error("invalid server error leaked")
	}
}

func TestMCPNeverStartsWithoutAuthorization(t *testing.T) {
	for _, scenario := range []string{"readonly", "smart", "ask", "auto", "parallel", "review", "disabled", "wrong-project", "wrong-workspace", "missing", "deny", "reject-call"} {
		t.Run(scenario, func(t *testing.T) {
			ext := localFixture(t)
			in := prompt("deepseek")
			in.Folder = t.TempDir()
			in.Permission = "full"
			in.Review = scenario == "review"
			in.Parallel = scenario == "parallel"
			switch scenario {
			case "readonly", "smart", "ask", "auto":
				in.Permission = scenario
			case "disabled":
				ext.Enabled = false
			case "wrong-project":
				ext.ProjectID = "different"
			case "wrong-workspace":
				ext.ProjectID = "a"
				in.ProjectID = "a"
				ext.WorkspaceID = "b"
			}
			in.Extensions = []Extension{ext}
			approvals := 0
			if scenario != "missing" {
				in.Approve = func(context.Context, Approval) bool {
					approvals++
					return scenario == "reject-call" && approvals == 1
				}
			}
			var hits atomic.Int32
			model := injectServer(t, func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				body, _ := io.ReadAll(r.Body)
				if strings.Contains(string(body), "mcp_") {
					t.Error("MCP offered to unauthorized model")
				}
				respondTool(w, "mcp_1_1", `{"message":"approved"}`)
			})
			if scenario == "reject-call" {
				model = toolModel(t, "", &hits)
			}
			if _, err := model.Run(t.Context(), in, nil); err == nil {
				t.Fatal("unauthorized tool succeeded")
			}
			expectedApprovals := 0
			if scenario == "deny" {
				expectedApprovals = 1
			}
			if scenario == "reject-call" {
				expectedApprovals = 2
			}
			if approvals != expectedApprovals || hits.Load() > 1 {
				t.Error("approval/request count", approvals, hits.Load())
			}
			if _, err := os.Stat(filepath.Join(in.Folder, "started")); (err == nil) != (scenario == "reject-call") {
				t.Error("unexpected process")
			}
			if _, err := os.Stat(filepath.Join(in.Folder, "called")); !errors.Is(err, os.ErrNotExist) {
				t.Error("denied tool ran")
			}
		})
	}
}

func TestMCPStreamableHTTP(t *testing.T) {
	var calls, starts, closed atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture-token" || r.URL.Path != "/mcp" || r.URL.RawQuery != "" {
			t.Error("unsafe HTTP request")
		}
		if r.Method == http.MethodDelete {
			closed.Add(1)
			w.WriteHeader(204)
			return
		}
		if r.Method != http.MethodPost || !strings.Contains(r.Header.Get("Accept"), "application/json") || !strings.Contains(r.Header.Get("Accept"), "text/event-stream") {
			t.Error("bad MCP transport")
		}
		var msg serverMessage
		if json.NewDecoder(r.Body).Decode(&msg) != nil || msg.JSONRPC != "2.0" {
			t.Error("bad request")
			return
		}
		if msg.Method != "initialize" && (r.Header.Get("Mcp-Protocol-Version") != "2025-06-18" || r.Header.Get("Mcp-Session-Id") != "session-token") {
			t.Error("lost session")
		}
		w.Header().Set("Content-Type", "application/json")
		switch msg.Method {
		case "initialize":
			starts.Add(1)
			if r.Header.Get("Mcp-Session-Id") != "" {
				t.Error("cross-session token")
			}
			w.Header().Set("Mcp-Session-Id", "session-token")
			fmt.Fprint(w, testMCPResponse(msg.ID, testHello))
		case "notifications/initialized":
			w.WriteHeader(202)
		case "tools/list":
			if msg.Params.Cursor == "" {
				fmt.Fprint(w, testMCPResponse(msg.ID, `{"tools":[],"nextCursor":"next"}`))
				return
			}
			if msg.Params.Cursor != "next" {
				t.Error("bad cursor")
			}
			w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
			fmt.Fprint(w, ": heartbeat\n\nevent: message\ndata: \n\ndata: "+testMCPResponse(msg.ID, testToolList)+"\n\n")
		case "tools/call":
			calls.Add(1)
			if msg.Params.Name != "tools.echo" || msg.Params.Arguments.Message != "approved" {
				t.Error("wrong tool or arguments")
			}
			fmt.Fprint(w, testMCPResponse(msg.ID, `{"content":[{"type":"text","text":"http reply, fixture-token session-token"}]}`))
		default:
			t.Error("unexpected request")
		}
	}))
	defer server.Close()
	ext := Extension{Kind: "http", Enabled: true, Name: "fixture", URL: server.URL + "/mcp", Token: "fixture-token"}
	names, err := ProbeExtension(t.Context(), ext, "")
	if err != nil || !slices.Equal(names, []string{"tools.echo"}) || calls.Load() != 0 {
		t.Fatal(names, err)
	}
	in := prompt("deepseek")
	in.Permission = "full"
	in.Extensions = []Extension{ext}
	var approvals int
	in.Approve = func(ctx context.Context, a Approval) bool {
		if strings.Contains(a.Detail, ext.Token) {
			t.Error("approval exposed credential")
		}
		approvals++
		return true
	}
	var hits atomic.Int32
	result, err := toolModel(t, "http reply", &hits).Run(t.Context(), in, nil)
	if err != nil || hits.Load() != 2 || starts.Load() != 2 || approvals != 2 || calls.Load() != 1 || closed.Load() != 2 || result.Metrics.Requests != 2 {
		t.Error(err, "hits", hits.Load(), "approvals", approvals, "calls", calls.Load(), "closed", closed.Load())
	}
}

func TestMCPHTTPStopsOnRedirectTimeoutMalformedAndDisable(t *testing.T) {
	for _, mode := range []string{"disabled", "redirect", "timeout", "wrong-id", "wrong-version", "oversized", "error", "loop"} {
		t.Run(mode, func(t *testing.T) {
			var hits atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				if r.URL.Path == "/other" {
					t.Error("followed redirect")
					return
				}
				var msg serverMessage
				_ = json.NewDecoder(r.Body).Decode(&msg)
				w.Header().Set("Content-Type", "application/json")
				switch mode {
				case "disabled":
					t.Error("contacted disabled MCP server")
				case "redirect":
					http.Redirect(w, r, "/other", http.StatusTemporaryRedirect)
				case "timeout":
					select {
					case <-r.Context().Done():
					case <-time.After(2 * time.Second):
					}
				case "wrong-id":
					fmt.Fprint(w, testMCPResponse(msg.ID+1, testHello))
				case "wrong-version":
					fmt.Fprint(w, testMCPResponse(msg.ID, strings.ReplaceAll(testHello, "2025-06-18", "unknown")))
				case "oversized":
					fmt.Fprint(w, testMCPResponse(msg.ID, testHello)+strings.Repeat(" ", 2<<20))
				case "error":
					fmt.Fprint(w, `{"jsonrpc":"2.0","id":1,"error":{"code":-1,"message":"fixture-token"}}`)
				case "loop":
					switch msg.Method {
					case "initialize":
						fmt.Fprint(w, testMCPResponse(msg.ID, testHello))
					case "notifications/initialized":
						w.WriteHeader(202)
					case "tools/list":
						fmt.Fprint(w, testMCPResponse(msg.ID, `{"tools":[],"nextCursor":"repeated"}`))
					}
				}
			}))
			defer server.Close()
			ctx, cancel := context.WithTimeout(t.Context(), 350*time.Millisecond)
			defer cancel()
			ext := Extension{Name: "fixture", Kind: "http", Enabled: mode != "disabled", URL: server.URL, Token: "fixture-token"}
			if _, err := ProbeExtension(ctx, ext, ""); err == nil || strings.Contains(err.Error(), ext.Token) || strings.Contains(err.Error(), server.URL) {
				t.Error("invalid response or unsafe error", err)
			}
			if mode == "timeout" && ctx.Err() == nil {
				t.Error("did not use caller deadline")
			}
			if mode == "loop" && hits.Load() > 4 {
				t.Error("repeated cursor")
			}
		})
	}
}

func TestMCPSecretsCannotCrossBoundaries(t *testing.T) {
	for _, mode := range []string{"arguments", "schema", "result"} {
		t.Run(mode, func(t *testing.T) {
			const private = "opaque<&>token"
			var calls, requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var msg serverMessage
				_ = json.NewDecoder(r.Body).Decode(&msg)
				w.Header().Set("Content-Type", "application/json")
				switch msg.Method {
				case "initialize":
					fmt.Fprint(w, testMCPResponse(msg.ID, testHello))
				case "notifications/initialized":
					w.WriteHeader(http.StatusAccepted)
				case "tools/list":
					definition := testToolList
					if mode == "schema" {
						definition = strings.Replace(definition, `"type":"string"`, `"type":"string","default":"opaque\u003c\u0026\u003etoken"`, 1)
					}
					fmt.Fprint(w, testMCPResponse(msg.ID, definition))
				case "tools/call":
					calls.Add(1)
					fmt.Fprint(w, testMCPResponse(msg.ID, `{"structuredContent":{"text":"opaque\u003c\u0026\u003etoken","useful":"public-result"}}`))
				}
			}))
			defer server.Close()
			in := prompt("deepseek")
			in.Permission = "full"
			in.Extensions = []Extension{{Kind: "http", Name: "fixture", URL: server.URL, Token: private, Enabled: true}}
			in.Approve = func(ctx context.Context, a Approval) bool {
				if strings.Contains(a.Detail, private) || strings.Contains(a.Detail, "test-deepseek") {
					t.Error("credential shown in approval")
				}
				return true
			}
			engine := injectServer(t, func(w http.ResponseWriter, r *http.Request) {
				raw, _ := io.ReadAll(r.Body)
				if strings.Contains(string(raw), "opaque") || strings.Contains(string(raw), server.URL) {
					t.Error("sensitive MCP content reached model")
				}
				if requests.Add(1) == 1 {
					if mode == "arguments" {
						respondTool(w, "mcp_1_1", `{"message":"test\u002ddeepseek"}`)
					} else {
						respondTool(w, "mcp_1_1", `{"message":"ok"}`)
					}
				} else {
					if !strings.Contains(string(raw), "public-result") {
						t.Error("redaction removed entire structured result")
					}
					respondDone(w)
				}
			})
			_, err := engine.Run(t.Context(), in, nil)
			if mode == "result" {
				if err != nil || calls.Load() != 1 || requests.Load() != 2 {
					t.Fatal(err)
				}
			} else if err == nil || calls.Load() != 0 || requests.Load() > 1 {
				t.Error("unsafe MCP dispatch", err)
			}
		})
	}
}

func TestMCPHTTPInterruptedToolIsCancelled(t *testing.T) {
	var calls, notifications atomic.Int32
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var msg serverMessage
		_ = json.NewDecoder(r.Body).Decode(&msg)
		w.Header().Set("Content-Type", "application/json")
		switch msg.Method {
		case "initialize":
			fmt.Fprint(w, testMCPResponse(msg.ID, testHello))
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		case "tools/list":
			fmt.Fprint(w, testMCPResponse(msg.ID, testToolList))
		case "tools/call":
			calls.Add(1)
			cancel()
			select {
			case <-r.Context().Done():
			case <-time.After(time.Second):
			}
		case "notifications/cancelled":
			notifications.Add(1)
			w.WriteHeader(http.StatusAccepted)
		}
	}))
	defer server.Close()
	in := prompt("deepseek")
	in.Permission = "full"
	in.Extensions = []Extension{{Kind: "http", Enabled: true, Name: "fixture", URL: server.URL}}
	in.Approve = func(context.Context, Approval) bool { return true }
	var modelCalls atomic.Int32
	_, err := toolModel(t, "", &modelCalls).Run(ctx, in, nil)
	if !errors.Is(err, context.Canceled) || calls.Load() != 1 || notifications.Load() != 1 || modelCalls.Load() != 1 {
		t.Error(err, calls.Load(), notifications.Load(), modelCalls.Load())
	}
}
