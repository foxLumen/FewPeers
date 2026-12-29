package agent

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestExtensionStaticPolicy(t *testing.T) {
	dir := t.TempDir()
	skill := filepath.Join(dir, "SKILL.md")
	tool := filepath.Join(dir, "server")
	for _, ext := range []Extension{
		{Kind: "skill", Name: "style", Path: skill},
		{Kind: "stdio", Name: "server", Path: tool, Args: []string{"--stdio"}},
		{Kind: "http", Name: "remote", URL: "https://example.test/mcp", Token: "opaque-memory-only"},
		{Kind: "http", Name: "loopback", URL: "http://127.0.0.1:1456/mcp"},
	} {
		if err := CheckExtension(ext); err != nil {
			t.Fatal(err)
		}
	}
	for _, ext := range []Extension{
		{Kind: "shell", Name: "unknown", Path: tool},
		{Kind: "skill", Name: "not a skill", Path: tool},
		{Kind: "skill", Name: "relative", Path: "SKILL.md"},
		{Kind: "skill", Name: "extra", Path: skill, Args: []string{"--stdio"}},
		{Kind: "stdio", Name: "relative", Path: "server", Args: []string{"run"}},
		{Kind: "stdio", Name: "secret", Path: tool, Token: "opaque-memory-only"},
		{Kind: "stdio", Name: "secret args", Path: tool, Args: []string{"--api-key=opaque-memory-only"}},
		{Kind: "http", Name: "malformed", URL: "ftp://example.test"},
		{Kind: "http", Name: "user", URL: "https://user:pw@example.test/mcp"},
		{Kind: "http", Name: "query", URL: "https://example.test/mcp?key=opaque-memory-only"},
		{Kind: "http", Name: "redirect", URL: "http://127.0.0.1.example.test/mcp"},
		{Kind: "http", Name: "insecure", URL: "http://example.test/mcp"},
		{Kind: "http", Name: "header", URL: "https://example.test/mcp", Token: "opaque-memory-only\nInjected"},
	} {
		if err := CheckExtension(ext); err == nil || strings.Contains(err.Error(), "opaque-memory-only") {
			t.Error("bad extension accepted", ext.Name)
		}
	}
}
