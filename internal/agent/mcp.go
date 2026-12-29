package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	mcpVersion   = "2025-11-25"
	mcpMaxFrame  = 1 << 20
	mcpToolLimit = 64
)

var (
	errMCP         = errors.New("MCP 服务未能完成请求，请检查连接和工具配置")
	errMCPProtocol = errors.New("MCP 服务响应无效或不兼容，已停止")
	mcpName        = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,128}$`)
)

// ProbeExtension is an explicit settings action. Probing a local server runs
// its executable. The caller must first show and authorize the configuration.
func ProbeExtension(ctx context.Context, ext Extension, folder string) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !ext.Enabled {
		return nil, errors.New("请先启用此扩展")
	}
	if err := CheckExtension(ext); err != nil {
		return nil, err
	}
	if ext.Kind == "skill" {
		if _, err := loadSkill(ext); err != nil {
			return nil, err
		}
		return []string{ext.Name}, nil
	}
	session, tools, err := discoverMCP(ctx, ext, folder)
	if err != nil {
		return nil, err
	}
	defer session.transport.close()
	names := make([]string, 0, len(tools))
	for _, tool := range tools {
		names = append(names, tool.Name)
	}
	return names, nil
}

type mcpMessage struct {
	JSONRPC string `json:"jsonrpc"`
	ID      int    `json:"id,omitempty"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type mcpTransport interface {
	exchange(context.Context, mcpMessage, string) (json.RawMessage, error)
	close()
	filter(string) string
}

// Each session is single-flight, scoped to one run and one enabled server.
// Do not advertise client-side filesystem, sampling or elicitation capabilities.
type mcpSession struct {
	ext       Extension
	transport mcpTransport
	version   string
	sequence  int
}

func (session *mcpSession) request(ctx context.Context, method string, params, result any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	msg := mcpMessage{JSONRPC: "2.0", Method: method, Params: params}
	if result != nil {
		session.sequence++
		msg.ID = session.sequence
	}
	raw, err := session.transport.exchange(ctx, msg, session.version)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return err
	}
	if result != nil && json.Unmarshal(raw, result) != nil {
		return errMCPProtocol
	}
	return nil
}

// Only consume the response to the outstanding request. Unsolicited server
// notifications are not tool results and are never forwarded to the model.
func mcpResponse(raw []byte, id int) (json.RawMessage, error) {
	var envelope struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      *int            `json:"id"`
		Method  string          `json:"method"`
		Result  json.RawMessage `json:"result"`
		Error   json.RawMessage `json:"error"`
	}
	if len(raw) > mcpMaxFrame || !utf8.Valid(raw) || !uniqueJSON(string(raw)) || json.Unmarshal(raw, &envelope) != nil || envelope.JSONRPC != "2.0" {
		return nil, errMCPProtocol
	}
	if envelope.ID == nil && strings.HasPrefix(envelope.Method, "notifications/") && envelope.Result == nil && envelope.Error == nil {
		return nil, nil
	}
	if envelope.ID == nil || *envelope.ID != id || envelope.Method != "" || len(envelope.Error) > 0 || len(envelope.Result) == 0 || envelope.Result[0] != '{' {
		return nil, errMCPProtocol
	}
	return envelope.Result, nil
}

type mcpTool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Schema      map[string]any `json:"inputSchema"`
}

func discoverMCP(ctx context.Context, ext Extension, folder string) (*mcpSession, []mcpTool, error) {
	session := &mcpSession{ext: ext}
	switch ext.Kind {
	case "stdio":
		local, err := startStdio(ctx, ext, folder)
		if err != nil {
			return nil, nil, err
		}
		session.transport = local
	case "http":
		session.transport = newMCPHTTP(ctx, ext)
	default:
		return nil, nil, errScope
	}
	discovery, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	tools, err := session.initialize(discovery)
	if err != nil {
		session.transport.close()
		return nil, nil, err
	}
	return session, tools, nil
}

func (session *mcpSession) initialize(ctx context.Context) ([]mcpTool, error) {
	params := map[string]any{
		"protocolVersion": mcpVersion,
		"capabilities":    struct{}{},
		"clientInfo":      map[string]string{"name": "FewPeers", "version": "1"},
	}
	var hello struct {
		Version      string `json:"protocolVersion"`
		Capabilities struct {
			Tools map[string]any `json:"tools"`
		} `json:"capabilities"`
	}
	if err := session.request(ctx, "initialize", params, &hello); err != nil {
		return nil, err
	}
	if hello.Capabilities.Tools == nil || !slices.Contains([]string{mcpVersion, "2025-06-18", "2025-03-26"}, hello.Version) {
		return nil, errMCPProtocol
	}
	session.version = hello.Version
	if err := session.request(ctx, "notifications/initialized", nil, nil); err != nil {
		return nil, err
	}
	var tools []mcpTool
	seenNames := map[string]bool{}
	seenCursors := map[string]bool{}
	query := map[string]string{}
	for page := 0; page < 8; page++ {
		var list struct {
			Tools []mcpTool `json:"tools"`
			Next  string    `json:"nextCursor"`
		}
		if err := session.request(ctx, "tools/list", query, &list); err != nil {
			return nil, err
		}
		if list.Tools == nil || len(list.Tools)+len(tools) > mcpToolLimit {
			return nil, errMCPProtocol
		}
		for _, tool := range list.Tools {
			if !mcpName.MatchString(tool.Name) || seenNames[tool.Name] || tool.Schema["type"] != "object" ||
				len(tool.Description) > 16384 || session.transport.filter(tool.Name) != tool.Name {
				return nil, errMCPProtocol
			}
			seenNames[tool.Name] = true
			tools = append(tools, tool)
		}
		if list.Next == "" {
			return tools, nil
		}
		if len(list.Next) > 4096 || seenCursors[list.Next] {
			return nil, errMCPProtocol
		}
		seenCursors[list.Next] = true
		query["cursor"] = list.Next
	}
	return nil, errMCPProtocol
}

type mcpBinding struct {
	session *mcpSession
	name    string
}

func (binding mcpBinding) call(ctx context.Context, in Request, args string) (string, error) {
	session := binding.session
	if in.Access() != "full" || !enabledFor(session.ext, in) || !strings.HasPrefix(strings.TrimSpace(args), "{") || !uniqueJSON(args) {
		return "", errScope
	}
	server := session.ext.URL
	if server == "" {
		server = session.ext.Path
	}
	detail := fmt.Sprintf("%s · %s\n%s\n将以下参数交给扩展，结果会发送给当前模型。工具可能修改文件或访问其他服务。\n%s", session.ext.Name, binding.name, server, args)
	if err := approve(ctx, in, "允许本次 MCP 工具调用？", detail); err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var result struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		Structured map[string]any `json:"structuredContent"`
		Failed     bool           `json:"isError"`
	}
	params := map[string]any{"name": binding.name, "arguments": json.RawMessage(args)}
	if err := session.request(ctx, "tools/call", params, &result); err != nil {
		return "", err
	}
	if result.Failed {
		return "", errors.New("MCP 工具报告执行失败，未自动重试")
	}
	var output []string
	for _, part := range result.Content {
		if part.Type == "text" {
			output = append(output, part.Text)
		}
	}
	if len(output) == 0 && result.Structured != nil {
		body, err := json.Marshal(result.Structured)
		if err != nil {
			return "", errMCPProtocol
		}
		output = append(output, string(body))
	}
	if len(output) == 0 {
		return "", errors.New("MCP 工具没有返回可读结果，未自动重试")
	}
	text := strings.Join(output, "\n")
	if len(text) > 256<<10 {
		return "", errTooLong
	}
	return session.transport.filter(text), nil
}
