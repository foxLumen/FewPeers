package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"
)

type mcpHTTP struct {
	lifetime context.Context
	client   *http.Client
	ext      Extension
	session  string
	version  string
	redact   *strings.Replacer
}

func noRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

func newMCPHTTP(ctx context.Context, ext Extension) *mcpHTTP {
	return &mcpHTTP{lifetime: ctx, ext: ext, client: &http.Client{CheckRedirect: noRedirect, Timeout: 30 * time.Second}}
}

func (remote *mcpHTTP) send(ctx context.Context, method string, body []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, remote.ext.URL, bytes.NewReader(body))
	if err != nil {
		return nil, errMCP
	}
	req.Header.Set("Accept", "application/json, text/event-stream")
	if len(body) > 0 {
		req.Header.Set("Content-Type", "application/json")
	}
	if remote.ext.Token != "" {
		req.Header.Set("Authorization", "Bearer "+remote.ext.Token)
	}
	if remote.session != "" {
		req.Header.Set("Mcp-Session-Id", remote.session)
	}
	if remote.version != "" {
		req.Header.Set("Mcp-Protocol-Version", remote.version)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	res, err := remote.client.Do(req)
	if err != nil {
		return nil, errMCP
	}
	return res, nil
}

func (remote *mcpHTTP) exchange(ctx context.Context, msg mcpMessage, version string) (json.RawMessage, error) {
	body, err := json.Marshal(msg)
	if err != nil {
		return nil, errMCPProtocol
	}
	remote.version = version
	if msg.Method == "tools/call" {
		defer func() {
			if ctx.Err() != nil {
				remote.notifyCancelled(ctx, msg.ID)
			}
		}()
	}
	res, err := remote.send(ctx, http.MethodPost, body)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return nil, errMCP
	}
	if msg.ID == 0 {
		return nil, nil
	}
	if msg.Method == "initialize" {
		id := res.Header.Get("Mcp-Session-Id")
		if len(id) > 4096 || strings.IndexFunc(id, func(r rune) bool { return r < 33 || r > 126 }) >= 0 {
			return nil, errMCPProtocol
		}
		remote.session = id
		remote.redact = redactor(remote.ext.Token, id)
	}
	media, _, err := mime.ParseMediaType(res.Header.Get("Content-Type"))
	if err != nil {
		return nil, errMCPProtocol
	}
	reader := io.LimitReader(res.Body, mcpMaxFrame+1)
	switch media {
	case "application/json":
		raw, err := io.ReadAll(reader)
		if err != nil {
			return nil, errMCP
		}
		result, err := mcpResponse(raw, msg.ID)
		if err != nil || result == nil {
			return nil, errMCPProtocol
		}
		return result, nil
	case "text/event-stream":
		return readMCPStream(reader, msg.ID)
	default:
		return nil, errMCPProtocol
	}
}

// A POST stream may include comments, heartbeat events and notifications
// before the correlated response. Never retry a partially executed tool.
func readMCPStream(body io.Reader, id int) (json.RawMessage, error) {
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 4096), mcpMaxFrame)
	var data []string
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "data:") {
			data = append(data, strings.TrimPrefix(line[5:], " "))
		}
		if line != "" || len(data) == 0 {
			continue
		}
		raw := strings.TrimSpace(strings.Join(data, "\n"))
		data = nil
		if raw == "" {
			continue
		}
		result, err := mcpResponse([]byte(raw), id)
		if err != nil || result != nil {
			return result, err
		}
	}
	return nil, errMCPProtocol
}

func (remote *mcpHTTP) filter(text string) string {
	return remote.redact.Replace(text)
}

// Disconnecting a POST stream does not necessarily stop a remote action.
// Send one bounded cancellation notification, never another tool invocation.
func (remote *mcpHTTP) notifyCancelled(parent context.Context, id int) {
	cleanup, ok := parent.Value(cleanupContextKey{}).(context.Context)
	if !ok {
		cleanup = context.WithoutCancel(parent)
	}
	ctx, cancel := context.WithTimeout(cleanup, 400*time.Millisecond)
	defer cancel()
	body, _ := json.Marshal(mcpMessage{JSONRPC: "2.0", Method: "notifications/cancelled", Params: map[string]int{"requestId": id}})
	if res, err := remote.send(ctx, http.MethodPost, body); err == nil {
		res.Body.Close()
	}
}

func (remote *mcpHTTP) close() {
	if remote.session == "" || remote.lifetime.Err() != nil {
		return
	}
	ctx, cancel := context.WithTimeout(remote.lifetime, 600*time.Millisecond)
	defer cancel()
	if res, err := remote.send(ctx, http.MethodDelete, nil); err == nil {
		res.Body.Close()
	}
}
