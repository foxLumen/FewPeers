package agents

import (
	"context"
	"regexp"
	"slices"
	"strings"

	"fewpeers/internal/agent"
)

func (m *Manager) cliModels(ctx context.Context, route, folder string) ([]agent.ModelInfo, error) {
	args := []string{"models"}
	if route == "grok" {
		args = []string{"--no-auto-update", "models"}
	}
	raw, err := m.commandOutput(ctx, route, folder, args...)
	if err != nil || len(raw) > 2<<20 {
		return nil, errProtocol
	}
	return parseCLIModels(route, string(raw)), nil
}

var agyLevel = regexp.MustCompile(`^(.+)-(none|low|medium|high|xhigh|max)$`)
var cursorFlags = regexp.MustCompile(` \((current|default|current, default|default, current)\)$`)

func parseCLIModels(route, output string) []agent.ModelInfo {
	var models []agent.ModelInfo
	index := map[string]int{}
	current, builtin := "", ""
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(strings.ReplaceAll(line, "\u200b", ""))
		var id, name, effort string
		switch route {
		case "antigravity":
			id, name, _ = strings.Cut(line, "\t")
			if level := agyLevel.FindStringSubmatch(id); level != nil {
				suffix := " (" + level[2] + ")"
				if strings.HasSuffix(strings.ToLower(name), suffix) {
					id, effort, name = level[1], level[2], name[:len(name)-len(suffix)]
				}
			}
		case "cursor":
			// The CLI can combine both status flags in a single suffix
			// and omit the display name. Preserve the literal wire ID.
			flags := cursorFlags.FindString(line)
			line = strings.TrimSuffix(line, flags)
			id, name, _ = strings.Cut(line, " - ")
			if name == "" && flags != "" {
				name = id
			}
			if strings.Contains(flags, "current") {
				current = id
			}
			if strings.Contains(flags, "default") {
				builtin = id
			}
		case "grok":
			if !strings.HasPrefix(line, "* ") && !strings.HasPrefix(line, "- ") {
				continue
			}
			id = strings.TrimSuffix(line[2:], " (default)")
			name = id
			if strings.HasPrefix(line, "* ") {
				current = id
			}
		}
		if !modelID.MatchString(id) || name == "" {
			continue
		}
		if _, ok := index[id]; !ok {
			index[id] = len(models)
			models = append(models, modelInfo(id, name))
		}
		appendEffort(&models[index[id]], effort)
	}
	if current == "" {
		current = builtin
	}
	if route == "cursor" {
		// Cursor encodes each effort in the literal model ID. Preserve all
		// distinct IDs; only pair a fast variant if its base also exists.
		for i, model := range models {
			if _, ok := index[model.ID+"-fast"]; ok && current != model.ID+"-fast" {
				models[i].FastTier = "fast"
			}
		}
		models = slices.DeleteFunc(models, func(model agent.ModelInfo) bool {
			base, fast := strings.CutSuffix(model.ID, "-fast")
			_, paired := index[base]
			return fast && paired && current != model.ID
		})
	}
	for i := range models {
		models[i].Default = models[i].ID == current
	}
	return models
}

func grokModels(state object) []agent.ModelInfo {
	var models []agent.ModelInfo
	for _, entry := range arr(state["availableModels"]) {
		item := obj(entry)
		id := str(item["modelId"])
		if !modelID.MatchString(id) {
			continue
		}
		model := modelInfo(id, str(item["name"]))
		model.Default = id == str(state["currentModelId"])
		meta := obj(item["_meta"])
		if meta["supportsReasoningEffort"] == true {
			for _, raw := range arr(meta["reasoningEfforts"]) {
				choice := obj(raw)
				effort := str(choice["id"])
				if effort == "" {
					effort = str(choice["value"])
				}
				appendEffort(&model, effort)
				if choice["default"] == true && slices.Contains(model.Efforts, effort) {
					model.DefaultEffort = effort
				}
			}
		}
		models = append(models, model)
	}
	return models
}

func piModelID(model object) string {
	provider, id := str(model["provider"]), str(model["id"])
	if provider == "" || strings.Contains(provider, "/") || id == "" || !modelID.MatchString(provider+"/"+id) {
		return ""
	}
	return provider + "/" + id
}

func (p *peerProcess) piModels() ([]agent.ModelInfo, error) {
	state, err := p.piState()
	if err != nil {
		return nil, err
	}
	data, err := p.piCall("get_available_models", object{})
	if err != nil {
		return nil, err
	}
	current := piModelID(obj(state["model"]))
	var models []agent.ModelInfo
	for _, raw := range arr(data["models"]) {
		entry := obj(raw)
		id := piModelID(entry)
		if id == "" {
			continue
		}
		model := modelInfo(id, str(entry["name"]))
		if inputs := arr(entry["input"]); len(inputs) > 0 {
			enabled := slices.Contains(inputs, any("image"))
			model.ImageInput = &enabled
		}
		model.Default = id == current
		if entry["reasoning"] == true {
			// Pi's map uses null to explicitly disable a level. Extended
			// levels must be present; a missing map has only standard levels.
			mapping := obj(entry["thinkingLevelMap"])
			for _, level := range []string{"off", "minimal", "low", "medium", "high", "xhigh", "max"} {
				mapped, listed := mapping[level]
				if listed && mapped == nil || !listed && (level == "xhigh" || level == "max") {
					continue
				}
				appendEffort(&model, level)
			}
		}
		if level := str(state["thinkingLevel"]); model.Default && slices.Contains(model.Efforts, level) {
			model.DefaultEffort = level
		}
		models = append(models, model)
	}
	return models, nil
}
