package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
)

// A server's readOnlyHint, description or skill text cannot establish a
// trustworthy permission boundary. Launching a process or connecting to a
// service is independently sensitive, even before the first tools/call.
func (tools *runTools) connectMCP(ctx context.Context) error {
	if tools.in.Access() != "full" {
		return nil
	}
	tools.bindings = map[string]mcpBinding{}
	for _, ext := range tools.in.Extensions {
		if !enabledFor(ext, tools.in) || ext.Kind == "skill" {
			continue
		}
		if err := CheckExtension(ext); err != nil {
			return err
		}
		if len(tools.sessions) >= 8 {
			return errors.New("一次最多连接 8 个 MCP 服务")
		}
		detail := fmt.Sprintf("%s\n%s\n将连接远程服务并向当前模型提供工具说明。", ext.Name, ext.URL)
		if ext.Kind == "stdio" {
			args, _ := json.Marshal(ext.Args)
			detail = fmt.Sprintf("%s\n程序 %s\n参数 %s\n启动即可能读写本机文件、访问网络。仅允许信任的程序。", ext.Name, ext.Path, args)
		}
		if err := approve(ctx, tools.in, "允许本轮连接 MCP？", detail); err != nil {
			return err
		}
		session, discovered, err := discoverMCP(ctx, ext, tools.in.Folder)
		if err != nil {
			return err
		}
		tools.sessions = append(tools.sessions, session)
		if len(tools.bindings)+len(discovered) > mcpToolLimit {
			return errors.New("本轮 MCP 工具超过 64 个，请减少启用的扩展")
		}
		filter := func(text string) string { return tools.redact.Replace(session.transport.filter(text)) }
		for index, tool := range discovered {
			alias := fmt.Sprintf("mcp_%d_%d", len(tools.sessions), index+1)
			description := filter(ext.Name + " · " + tool.Name + "。" + tool.Description)
			if !safeMCPFields(tool.Schema, filter) {
				return errors.New("MCP 工具定义含本地配置或凭据，已停止")
			}
			tools.specs = append(tools.specs, toolSpec{"function", map[string]any{"name": alias, "description": description, "parameters": tool.Schema}})
			tools.bindings[alias] = mcpBinding{session: session, name: tool.Name}
		}
	}
	return nil
}

// Check decoded strings, including escaped JSON characters and nested keys.
// Reject sensitive schemas instead of silently renaming a tool's parameters.
func safeMCPFields(value any, filter func(string) string) bool {
	switch v := value.(type) {
	case string:
		return filter(v) == v
	case map[string]any:
		for key, child := range v {
			if filter(key) != key || !safeMCPFields(child, filter) {
				return false
			}
		}
	case []any:
		for _, child := range v {
			if !safeMCPFields(child, filter) {
				return false
			}
		}
	}
	return true
}

func (tools *runTools) close() {
	for _, session := range tools.sessions {
		session.transport.close()
	}
}
