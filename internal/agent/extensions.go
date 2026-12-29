package agent

import (
	"errors"
	"net/netip"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

var secretFlag = regexp.MustCompile(`(?i)(^|[-_ ])(token|password|secret|api[-_]?key|authorization)(=|:| |$)`)

// CheckExtension only checks configuration. No file is opened, command run or
// remote host contacted while restoring a workspace or editing a setting.
func CheckExtension(ext Extension) error {
	if !safeName(ext.Name) || !utf8.ValidString(ext.Name) || (ext.WorkspaceID != "" && ext.ProjectID == "") {
		return errors.New("请检查扩展名称和生效范围")
	}
	switch ext.Kind {
	case "skill", "stdio":
		if !filepath.IsAbs(ext.Path) || filepath.Clean(ext.Path) != ext.Path || len(ext.Path) > 4096 ||
			!utf8.ValidString(ext.Path) || strings.IndexFunc(ext.Path, unicode.IsControl) >= 0 || ext.URL != "" || ext.Token != "" {
			return errors.New("本地扩展需要绝对路径，不能提供远程地址或令牌")
		}
		if ext.Kind == "skill" {
			if filepath.Base(ext.Path) != "SKILL.md" || len(ext.Args) > 0 {
				return errors.New("请选择技能的 SKILL.md 文件")
			}
			return nil
		}
		if len(ext.Args) > 64 {
			return errors.New("本地工具启动参数过多")
		}
		length := 0
		for _, arg := range ext.Args {
			length += len(arg)
			if length > 32768 || !utf8.ValidString(arg) || strings.IndexFunc(arg, unicode.IsControl) >= 0 || secretFlag.MatchString(arg) {
				return errors.New("请检查启动参数，不要在参数中填写凭据")
			}
		}
	case "http":
		endpoint, err := url.Parse(ext.URL)
		if err != nil || len(ext.URL) > 4096 || endpoint.Hostname() == "" || endpoint.User != nil ||
			(strings.ContainsAny(ext.URL, "?#\\") || strings.IndexFunc(ext.URL, unicode.IsSpace) >= 0) ||
			ext.Path != "" || len(ext.Args) > 0 {
			return errors.New("请提供不含凭据、查询参数和片段的独立 MCP 地址")
		}
		ip, _ := netip.ParseAddr(endpoint.Hostname())
		if endpoint.Scheme != "https" && !(endpoint.Scheme == "http" && ip.IsLoopback()) {
			return errors.New("远程 MCP 必须使用 HTTPS，本机 HTTP 仅支持回环 IP")
		}
		if len(ext.Token) > 8192 || strings.IndexFunc(ext.Token, func(r rune) bool { return r < 33 || r > 126 }) >= 0 {
			return errors.New("MCP 访问令牌格式无效")
		}
	default:
		return errors.New("不支持这种扩展")
	}
	return nil
}

func enabledFor(ext Extension, in Request) bool {
	return ext.Enabled && (ext.ProjectID == "" || ext.ProjectID == in.ProjectID) && (ext.WorkspaceID == "" || ext.WorkspaceID == in.WorkspaceID)
}

func loadSkill(ext Extension) (string, error) {
	root, err := openDirectory(filepath.Dir(ext.Path))
	if err != nil {
		return "", errFile
	}
	defer root.Close()
	body, err := readText(root, "SKILL.md", MaxFileRunes)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(body) == "" {
		return "", errors.New("技能说明为空")
	}
	return body, nil
}
