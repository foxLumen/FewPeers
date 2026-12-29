package agents

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

var errAccess = errors.New("原应用没有确认只读模式，已停止发送。请检查权限设置")

// ACP's permission callback alone does not constrain an executor which
// performs a file operation internally. Keep the selected workspace read-only
// even if it overlaps an application's profile. No request can lift this rule.
func (m *Manager) protectACP(cmd *exec.Cmd, route string) (string, error) {
	if runtime.GOOS != "darwin" || !filepath.IsAbs(m.home) || !filepath.IsAbs(cmd.Dir) {
		return "", errPrivateProcess
	}
	var profiles []string
	switch route {
	case "antigravity":
		profiles = []string{".gemini/antigravity-cli"}
	case "grok":
		profiles = []string{".grok"}
	case "cursor":
		profiles = []string{".cursor", ".config/cursor", "Library/Application Support/Cursor"}
	default:
		return "", errPrivateProcess
	}
	binary, err := filepath.EvalSymlinks(cmd.Path)
	if err != nil {
		return "", errMissing
	}
	temp, err := os.MkdirTemp("", "fewpeers-acp-")
	if err != nil {
		return "", errPrivateProcess
	}
	scratch, err := filepath.EvalSymlinks(temp)
	if err != nil {
		_ = os.RemoveAll(temp)
		return "", errPrivateProcess
	}
	cmd.Env = append(cmd.Env, "TMPDIR="+scratch)
	args := []string{"/usr/bin/sandbox-exec", "-D", "TMP=" + scratch, "-D", "HOME=" + m.home,
		"-D", "WORK=" + cmd.Dir, "-D", "PROGRAM=" + filepath.Dir(binary), "-D", "KEYCHAIN=" + filepath.Join(m.home, "Library/Keychains")}
	var profile strings.Builder
	profile.WriteString(`(version 1)
		(allow default)
		(deny file-write*)
		(deny file-read-data (subpath (param "HOME")) (subpath "/Users") (subpath "/Volumes"))
		(allow file-read-data (subpath (param "WORK")) (subpath (param "PROGRAM")) (subpath (param "KEYCHAIN")))
		(allow file-read-data file-write* (subpath (param "TMP")) (literal "/dev/null"))
	`)
	for index, path := range profiles {
		id := fmt.Sprintf("DATA%d", index)
		args = append(args, "-D", id+"="+filepath.Join(m.home, path))
		fmt.Fprintf(&profile, `(allow file-read-data file-write* (subpath (param "%s")))`, id)
	}
	if route == "cursor" && slices.Contains(cmd.Args, "--trust") {
		// Cursor currently writes --trust under CURSOR_DATA_DIR/projects. If a
		// client ignores the override it must not trust a real project by accident.
		args = append(args, "-D", "CURSOR_PROJECTS="+filepath.Join(m.home, ".cursor", "projects"))
		profile.WriteString(`(deny file-write* (subpath (param "CURSOR_PROJECTS")))`)
	}
	profile.WriteString(`(deny file-write* (subpath (param "WORK")) (subpath (param "PROGRAM")))`)
	cmd.Path = args[0]
	cmd.Args = append(append(args, "-p", profile.String()), cmd.Args...)
	return scratch, nil
}

func readOnlyMode(id string) bool {
	switch id {
	case "ask", "plan", "readonly", "read-only":
		return true
	}
	return false
}

// Config changes can reset the mode. Never accept a reported switch back
// to edits, even though the OS-level read-only boundary is still in force.
func unsafeACPMode(state object) bool {
	if option := acpOption(state, "mode"); option != nil && !readOnlyMode(str(option["currentValue"])) {
		return true
	}
	if modes := obj(state["modes"]); modes != nil && !readOnlyMode(str(modes["currentModeId"])) {
		return true
	}
	return state["currentModeId"] != nil && !readOnlyMode(str(state["currentModeId"]))
}

// Prefer the server's read-only mode in addition to the OS restrictions.
// A server advertising modes must actually confirm a permitted choice.
func (p *peerProcess) readOnlyACP(id string, state object) (object, error) {
	if option := acpOption(state, "mode"); option != nil {
		if readOnlyMode(str(option["currentValue"])) {
			return state, nil
		}
		for _, raw := range arr(option["options"]) {
			value := str(obj(raw)["value"])
			if !readOnlyMode(value) {
				continue
			}
			updated, err := p.setACPOption(id, option, value)
			if err != nil || str(acpOption(updated, "mode")["currentValue"]) != value {
				return nil, errAccess
			}
			return afterReadOnly(state, updated, value)
		}
		return nil, errAccess
	}
	modes := obj(state["modes"])
	if modes == nil || readOnlyMode(str(modes["currentModeId"])) {
		return state, nil
	}
	for _, raw := range arr(modes["availableModes"]) {
		value := str(obj(raw)["id"])
		if !readOnlyMode(value) {
			continue
		}
		updated, err := p.changeACP(id, "session/set_mode", object{"modeId": value}, nil)
		if err != nil || str(updated["currentModeId"]) != value && str(obj(updated["modes"])["currentModeId"]) != value {
			return nil, errAccess
		}
		return afterReadOnly(state, updated, value)
	}
	return nil, errAccess
}

// A permission change must not independently replace the selected model
// or reasoning level. A mode-only response preserves the other settings.
func afterReadOnly(before, ack object, mode string) (object, error) {
	model := acpModel(before)
	if next := acpModel(ack); next != "" && model != "" && next != model {
		return nil, errModel
	}
	if prior, next := acpEffort(before, model), acpEffort(ack, model); prior != "" && next != "" && prior != next {
		return nil, errModel
	}
	if modes := obj(before["modes"]); modes != nil {
		modes["currentModeId"] = mode
	}
	if before["currentModeId"] != nil {
		before["currentModeId"] = mode
	}
	if option := acpOption(before, "mode"); option != nil {
		option["currentValue"] = mode
	}
	mergeACPOptions(before, ack)
	return before, nil
}
