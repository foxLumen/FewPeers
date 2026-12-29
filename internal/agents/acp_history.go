package agents

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"

	"fewpeers/internal/agent"
)

// ACP has no universal revision number. Bind a resume to the ordered, visible
// user/assistant transcript. Chunks may split differently on replay. A missing
// or incomplete replay cannot be used to silently append into a changed thread.
func advance(version, role, content string) string {
	body := strings.TrimSpace(strings.ReplaceAll(content, "\r\n", "\n"))
	sum := sha256.Sum256([]byte(version + "\n" + role + "\n" + body))
	return hex.EncodeToString(sum[:])
}

type transcript struct {
	id             string
	version        string
	role           string
	checkpointOnly bool
	history        visibleHistory
	size           int
	chunk          strings.Builder
	visible        strings.Builder
	incomplete     bool
	images         []historyImage
	recent         []acpHistoryPicture
	imageBytes     int
	tools          []historyTool
}

type historyTool struct{ id, label, status string }

type acpHistoryPicture struct {
	material *agent.Material
	bytes    int
}

var acpHistoryActions = map[string]string{
	"read": "读取文件", "edit": "编辑文件", "delete": "删除文件", "move": "移动文件",
	"search": "搜索", "execute": "执行命令", "fetch": "获取网页",
}

// Only standardized kinds and states are shown. A free-form tool title
// can contain a command line, path, full request or credentials.
func (t *transcript) tool(update object) {
	id := str(update["toolCallId"])
	if id != "" && !validID.MatchString(id) {
		return
	}
	status := historyToolStatus(str(update["status"]))
	if update["sessionUpdate"] == "tool_call_update" {
		for i := range t.tools {
			if id != "" && t.tools[i].id == id && status != "" {
				t.tools[i].status = status
				break
			}
		}
		return
	}
	if len(t.tools) >= agent.MaxHistorySteps {
		t.history.truncated = true
		return
	}
	label := acpHistoryActions[str(update["kind"])]
	if label == "" {
		label = "调用工具"
	}
	t.tools = append(t.tools, historyTool{id, label, status})
}

func (t *transcript) flushTools() {
	for _, tool := range t.tools {
		t.history.step(tool.label + tool.status)
	}
	t.tools = nil
}

func (t *transcript) update(method string, params object) error {
	role, text := messageACP(method, params, t.id)
	shown := text
	var block object
	if method == "session/update" && str(params["sessionId"]) == t.id {
		update := obj(params["update"])
		switch r := str(update["sessionUpdate"]); r {
		case "tool_call", "tool_call_update":
			if !t.checkpointOnly {
				t.tool(update)
			}
		case "agent_message_chunk", "user_message_chunk":
			if content := obj(update["content"]); content["type"] == "image" {
				block = content
				role, text, shown = r, imageMarker(block), "〔图片〕"
			}
		}
	}
	if role == "" || text == "" {
		return nil
	}
	t.size += len(text)
	if t.size > 8<<20 {
		return errors.New("原会话较长，请在原应用内打开")
	}
	if role != t.role {
		t.flush()
		if t.version == "" && role != "user_message_chunk" {
			t.incomplete = true
		}
		t.role = role
	}
	if !t.checkpointOnly {
		if block != nil {
			t.images = append(t.images, t.retainPicture(block))
		}
		t.visible.WriteString(shown)
	}
	t.chunk.WriteString(text)
	return nil
}

// Validate before evicting: a damaged frame counts as a missing picture
// without consuming the byte budget of the most recent valid ones.
func (t *transcript) retainPicture(block object) historyImage {
	data := str(block["data"])
	if len(data) > base64.StdEncoding.EncodedLen(agent.MaxImageBytes)+24 {
		return historyImage{}
	}
	picture, err := returnedPicture(str(block["mimeType"]), data)
	if err != nil {
		return historyImage{}
	}
	_, encoded := picture.ImageData()
	padding := len(encoded) - len(strings.TrimRight(encoded, "="))
	size := base64.StdEncoding.DecodedLen(len(encoded)) - padding
	for len(t.recent) == agent.MaxFiles || t.imageBytes+size > agent.MaxImageBatch {
		oldest := t.recent[0]
		// The same slot may already belong to a flushed history row.
		*oldest.material = agent.Material{}
		t.imageBytes -= oldest.bytes
		t.recent = t.recent[1:]
	}
	t.recent = append(t.recent, acpHistoryPicture{material: &picture, bytes: size})
	t.imageBytes += size
	return historyImage{picture: &picture}
}

func (t *transcript) flush() {
	if t.role == "" || t.chunk.Len() == 0 {
		return
	}
	if !t.checkpointOnly {
		role := "assistant"
		if t.role == "user_message_chunk" {
			role = "user"
		} else {
			t.flushTools()
		}
		t.history.add(role, t.visible.String(), t.images...)
		t.images = nil
		t.visible.Reset()
	}
	t.version = advance(t.version, t.role, t.chunk.String())
	t.chunk.Reset()
}
func (t *transcript) checkpoint() string {
	t.flush()
	t.flushTools()
	if t.incomplete || t.role != "agent_message_chunk" {
		return ""
	}
	return t.version
}

func acpBusy(state object) bool {
	status := str(state["status"])
	if status == "" {
		status = str(obj(state["status"])["type"])
	}
	switch strings.ToLower(status) {
	case "running", "busy", "active", "processing", "in_progress", "inprogress", "streaming":
		return true
	}
	return state["isRunning"] == true || state["isProcessing"] == true || state["isStreaming"] == true
}

// The checkpoint combines the replayed transcript with the effective model
// and its reported controls. Keep an explicit standard speed distinct from
// a client that does not report a speed option.
type acpSelection struct {
	model, effort, fast, level, thinking string
}

func (s acpSelection) checkpoint(transcript string) string {
	if s.model == "" || transcript == "" {
		return ""
	}
	return "acp1/" + advance(transcript, "selection", strings.Join([]string{s.model, s.effort, s.fast, s.level, s.thinking}, "\n"))
}

func (s acpSelection) target(t agent.Target) agent.Target {
	t.Model, t.Effort, t.ServiceTier = s.model, s.effort, ""
	if s.fast == "true" {
		t.ServiceTier = "fast"
	}
	return t
}

func (s acpSelection) matches(t agent.Target) bool {
	if t.Model == "" {
		return t.Effort == "" && t.ServiceTier == ""
	}
	if t.Route == "cursor" {
		if t.Model == "auto" && s.model == "default" {
			t.Model = "default"
		}
		if s.fast == "" {
			t = t.WireChoice()
		} else if s.fast == "true" && t.ServiceTier == "" && t.Model == s.model+"-fast" {
			// A replay must confirm the original effort too. Unlike a new
			// session, it cannot fill an omitted level from today's defaults.
			return t.Effort == s.effort
		}
	}
	if t.Route == "antigravity" && s.effort == "" && t.Effort != "" && t.Model+"-"+t.Effort == s.model {
		t.Model, t.Effort = s.model, ""
	}
	return t.Model == s.model && (t.ServiceTier == "fast") == (s.fast == "true") &&
		(t.Effort == s.effort || t.Effort == "")
}

func (p *peerProcess) confirmedACPSelection(state object, route string) acpSelection {
	var empty acpSelection
	ack := acpConfirmation{opening: true}
	if err := ack.add(state); err != nil || !modelID.MatchString(ack.model) {
		return empty
	}
	choice := acpSelection{model: ack.model, effort: ack.effort, level: ack.effort, thinking: ack.thinking}
	switch ack.thinking {
	case "false":
		choice.effort = "off"
	case "true":
		if choice.effort == "" {
			choice.effort = "enabled"
		}
	}
	if choice.effort == "" {
		for _, models := range []object{obj(state["models"]), p.modelState} {
			for _, raw := range arr(models["availableModels"]) {
				item := obj(raw)
				if item["modelId"] == choice.model && obj(item["_meta"])["supportsReasoningEffort"] == true {
					return empty
				}
			}
		}
	}
	if route == "cursor" {
		var valid bool
		choice.fast, valid = acpFastOption(state)
		if !valid {
			return empty
		}
	}
	if choice.target(agent.Target{Route: route}).ValidateOptions() != nil {
		return empty
	}
	return choice
}

func acpFastOption(state object) (string, bool) {
	var fast string
	for _, raw := range arr(state["configOptions"]) {
		option := obj(raw)
		if option["id"] == "fast" || option["category"] == "fast" {
			value := str(option["currentValue"])
			if value != "true" && value != "false" || confirmValue(&fast, value, errModel) != nil {
				return "", false
			}
		}
	}
	return fast, true
}

func (s acpSelection) matchesUpdate(state object, route string) bool {
	ack := acpConfirmation{opening: true, model: s.model, effort: s.level, thinking: s.thinking}
	if ack.add(state) != nil || ack.effort != s.level || ack.thinking != s.thinking {
		return false
	}
	if route == "cursor" {
		fast, valid := acpFastOption(state)
		return valid && (fast == "" || fast == s.fast)
	}
	return true
}

// The load response ends the replay. Subsequent activity for this session
// makes the verified transcript stale before we've written a prompt.
type acpResumeGuard struct {
	id         string
	conflicted bool
}

func (g *acpResumeGuard) reject() error {
	g.conflicted = true
	return errConflict
}

func (g *acpResumeGuard) update(method string, params object) error {
	if g == nil || str(params["sessionId"]) != g.id {
		return nil
	}
	if acpBusy(params) {
		return g.reject()
	}
	if method != "session/update" {
		return nil
	}
	update := obj(params["update"])
	if acpBusy(update) {
		return g.reject()
	}
	switch str(update["sessionUpdate"]) {
	case "user_message_chunk", "agent_message_chunk", "agent_thought_chunk", "tool_call", "tool_call_update":
		return g.reject()
	default:
		return nil
	}
}

func (p *peerProcess) checkACPFolder(id, folder string) error {
	if !p.canList || !p.canLoad {
		return errResume
	}
	validation := errResume
	_, err := p.visitHistoryPages("session/list", "sessions", object{"cwd": folder}, func(entries []any, _ bool) bool {
		for _, entry := range entries {
			item := obj(entry)
			if str(item["sessionId"]) != id {
				continue
			}
			if validFolder(str(item["cwd"]), folder) {
				validation = nil
				if acpBusy(item) {
					validation = errConflict
				}
			}
			return false
		}
		return true
	})
	if err != nil {
		return err
	}
	return validation
}
