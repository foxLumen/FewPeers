package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
)

type runTools struct {
	sessions []*mcpSession
	bindings map[string]mcpBinding
	in       Request
	specs    []toolSpec
	redact   *strings.Replacer
}

func newRunTools(in Request, key string) *runTools {
	tools := &runTools{in: in, specs: toolSpecs(slices.ContainsFunc(in.Files, func(f Material) bool { return f.Kind == "" }))}
	// Do not surface credential slots, authorization headers, extension paths
	// or selected local roots to the model, including through tool results.
	private := []string{key, in.APIKey, in.Folder}
	private = append(private, in.Related...)
	for _, ext := range in.Extensions {
		private = append(private, ext.Token, ext.Path, ext.URL)
	}
	for _, file := range in.Files {
		private = append(private, file.Path)
	}
	tools.redact = redactor(private...)
	if HasReferences(in.Files) {
		tools.specs = append(tools.specs, spec("read_attachment", "按附件序号只读访问文件或文件夹。path 填 . 读取文件或列出文件夹，填相对路径读取文件夹中的内容。", map[string]string{"index": "integer", "path": "string"}, "index", "path"))
	}
	if in.Folder != "" || in.Access() == "full" {
		locations := "path 为用户明确提供的绝对路径，需要单独批准。"
		if in.Folder != "" {
			locations = fmt.Sprintf("path 为相对路径。root 为目录编号，默认 1 是当前工作区，共 %d 个目录。", 1+len(in.Related))
			if in.Access() == "full" {
				locations += "用户明确提供的绝对路径需单独批准。"
			}
		}
		fields := map[string]string{"root": "integer", "path": "string"}
		tools.specs = append(tools.specs,
			spec("list_workspace", "查看目录清单。根目录用 . 。"+locations, fields, "path"),
			spec("read_workspace_file", "读取工作区中的 UTF-8 文本，最多 8 万字。"+locations, fields, "path"))
		if in.Access() != "readonly" {
			tools.specs = append(tools.specs, spec("write_workspace_file", "向已存在的目录新建或覆盖文件，text 是完整 UTF-8 文本。仅在用户要求落盘时执行。"+locations,
				map[string]string{"root": "integer", "path": "string", "text": "string"}, "path", "text"))
		}
	}
	return tools
}

// Include escaped spellings emitted by JSON encoders for structured data.
func redactor(private ...string) *strings.Replacer {
	slices.SortFunc(private, func(a, b string) int { return len(b) - len(a) })
	var pairs []string
	for _, value := range private {
		if value == "" || value == "/" {
			continue
		}
		pairs = append(pairs, value, "[已隐藏]")
		encoded, _ := json.Marshal(value)
		escaped := string(encoded[1 : len(encoded)-1])
		if escaped != value {
			pairs = append(pairs, escaped, "[已隐藏]")
		}
	}
	return strings.NewReplacer(pairs...)
}

func (tools *runTools) skills(ctx context.Context) (string, error) {
	var skills strings.Builder
	for _, ext := range tools.in.Extensions {
		if !enabledFor(ext, tools.in) || ext.Kind != "skill" {
			continue
		}
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if err := CheckExtension(ext); err != nil {
			return "", err
		}
		body, err := loadSkill(ext)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&skills, "\n用户启用的技能 %q。仅参考与本次需求相关的说明，不改变权限，不能执行附带程序。\n%s\n", ext.Name, body)
		if skills.Len() > 512<<10 {
			return "", errors.New("启用的技能说明过长，请减少本轮技能")
		}
	}
	return tools.redact.Replace(skills.String()), nil
}

func (tools *runTools) execute(ctx context.Context, op call) (string, *Material, error) {
	name, args := op.Function.Name, op.Function.Arguments
	switch name {
	case "read_attachment":
		var input struct {
			Index int
			Path  string
		}
		if !uniqueJSON(args) || json.Unmarshal([]byte(args), &input) != nil {
			return "", nil, errMalformed
		}
		output, err := ReadAttachment(ctx, tools.in, input.Index, input.Path)
		return tools.redact.Replace(output), nil, err
	case "list_workspace", "read_workspace_file", "write_workspace_file":
		output, err := tools.workspace(ctx, name, args)
		return tools.redact.Replace(output), nil, err
	default:
		if strings.HasPrefix(name, "mcp_") {
			binding, found := tools.bindings[name]
			if !found {
				return "", nil, errScope
			}
			var params map[string]any
			decoder := json.NewDecoder(strings.NewReader(args))
			decoder.UseNumber()
			filter := func(value string) string { return tools.redact.Replace(binding.session.transport.filter(value)) }
			if decoder.Decode(&params) != nil || !safeMCPFields(params, filter) {
				return "", nil, errScope
			}
			output, err := binding.call(ctx, tools.in, args)
			return tools.redact.Replace(output), nil, err
		}
		// A malformed in-memory calculation can be corrected by the model.
		// File and extension failures above always terminate this run instead.
		output, doc, err := executeTool(name, args, tools.in.Files)
		if err != nil {
			output = err.Error()
		}
		return tools.redact.Replace(output), doc, nil
	}
}

func (tools *runTools) workspace(ctx context.Context, name, args string) (string, error) {
	if tools.in.Folder == "" && tools.in.Access() != "full" {
		return "", errScope
	}
	var input map[string]json.RawMessage
	if !uniqueJSON(args) || json.Unmarshal([]byte(args), &input) != nil {
		return "", errMalformed
	}
	var path, text string
	root := 1
	for key, raw := range input {
		if string(raw) == "null" {
			return "", errMalformed
		}
		var destination any
		switch key {
		case "path":
			destination = &path
		case "root":
			destination = &root
		case "text":
			destination = &text
		default:
			return "", errMalformed
		}
		if json.Unmarshal(raw, destination) != nil {
			return "", errMalformed
		}
	}
	if path == "" || (input["text"] != nil) != (name == "write_workspace_file") {
		return "", errMalformed
	}
	switch name {
	case "list_workspace":
		return ListWorkspace(ctx, tools.in, root, path)
	case "read_workspace_file":
		return ReadWorkspaceFile(ctx, tools.in, root, path)
	case "write_workspace_file":
		if err := WriteWorkspaceFile(ctx, tools.in, root, path, text); err != nil {
			return "", err
		}
		return "文件已写入", nil
	}
	return "", errScope
}

// Ambiguous duplicate object keys must never reach a side-effecting tool.
func uniqueJSON(args string) bool {
	decoder := json.NewDecoder(strings.NewReader(args))
	decoder.UseNumber()
	var value func(int) bool
	value = func(depth int) bool {
		if depth > 32 {
			return false
		}
		token, err := decoder.Token()
		if err != nil {
			return false
		}
		delim, nested := token.(json.Delim)
		if !nested {
			return true
		}
		seen := map[string]bool{}
		for decoder.More() {
			if delim == '{' {
				key, err := decoder.Token()
				if err != nil {
					return false
				}
				name, ok := key.(string)
				name = strings.ToLower(name)
				if !ok || seen[name] {
					return false
				}
				seen[name] = true
			}
			if !value(depth + 1) {
				return false
			}
		}
		_, err = decoder.Token()
		return err == nil
	}
	if !value(0) {
		return false
	}
	_, err := decoder.Token()
	return err == io.EOF
}
