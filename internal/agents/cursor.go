package agents

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"time"

	"fewpeers/internal/agent"
)

// The parameterized ACP catalog describes the base model and its controls.
// A CLI's flat "models" command can have very different, non-round-trippable
// aliases. Use the same model IDs and choice list that session/new will echo.
type cursorModel struct {
	info    agent.ModelInfo
	options []cursorOption
}
type cursorOption struct {
	key, initial   string
	effort, toggle bool
}
type cursorMenu struct {
	login, folder string
	at            time.Time
	models        []cursorModel
	canImage      bool
}
type cursorChoice struct {
	id, argument string
	values       map[string]string
}

var cursorToken = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,47}$`)

func parseCursorModel(raw object) (cursorModel, bool) {
	id := str(raw["value"])
	if !modelID.MatchString(id) {
		return cursorModel{}, false
	}
	m := cursorModel{info: modelInfo(id, str(raw["name"]))}
	m.info.Default = id == "default"
	seen := map[string]bool{}
	toggleValue := ""
	for _, row := range arr(raw["configOptions"]) {
		opt := obj(row)
		key, value := str(opt["id"]), str(opt["currentValue"])
		if opt["type"] != "select" || seen[key] || !cursorToken.MatchString(key) || !cursorToken.MatchString(value) || len(seen) >= 12 {
			return cursorModel{}, false
		}
		seen[key] = true
		choices := []string{}
		for _, item := range arr(opt["options"]) {
			choice := str(obj(item)["value"])
			if cursorToken.MatchString(choice) {
				choices = append(choices, choice)
			}
		}
		if !slices.Contains(choices, value) {
			return cursorModel{}, false
		}
		toggle := opt["category"] == "thought_level" && key == "thinking" && slices.Contains(choices, "true") && slices.Contains(choices, "false")
		if toggle {
			toggleValue = value
		}
		effort := opt["category"] == "thought_level" && !toggle
		if effort {
			if len(m.info.Efforts) > 0 || key == "fast" {
				return cursorModel{}, false
			}
			for _, c := range choices {
				appendEffort(&m.info, c)
			}
			m.info.DefaultEffort = value
		}
		if key == "fast" {
			if !slices.Contains(choices, "true") || !slices.Contains(choices, "false") {
				return cursorModel{}, false
			}
			m.info.FastTier = "fast"
		}
		m.options = append(m.options, cursorOption{key, value, effort, toggle})
	}
	if toggleValue != "" {
		if len(m.info.Efforts) == 0 {
			m.info.Efforts = []string{"enabled"}
			m.info.DefaultEffort = "enabled"
		}
		if !slices.Contains(m.info.Efforts, "off") {
			m.info.Efforts = append([]string{"off"}, m.info.Efforts...)
		}
		if toggleValue == "false" {
			m.info.DefaultEffort = "off"
		}
	}
	return m, true
}

func (m *Manager) discoverCursor(ctx context.Context, login, folder string) (cursorMenu, error) {
	p, err := m.connect(ctx, agent.Target{Route: "cursor", AccountID: login}, folder, "")
	if err != nil {
		return cursorMenu{}, err
	}
	defer p.close()
	raw, err := p.call("cursor/list_available_models", object{}, nil)
	if err != nil && err != errMissingMethod {
		return cursorMenu{}, err
	}
	if err := p.confirmIdentity(login); err != nil {
		return cursorMenu{}, err
	}
	var models []cursorModel
	seen := map[string]bool{}
	for _, row := range arr(raw["models"]) {
		model, ok := parseCursorModel(obj(row))
		if !ok || seen[model.info.ID] {
			continue
		}
		models = append(models, model)
		seen[model.info.ID] = true
	}
	// Only fall back for a client that lacks the extension, never on a
	// rejected login, an empty list or an unreadable parameterized catalog.
	if len(models) == 0 && err == nil {
		return cursorMenu{}, errNoModels
	}
	menu := cursorMenu{login: login, folder: folder, at: time.Now(), models: models, canImage: p.canImage}
	m.mu.Lock()
	m.cursor = menu
	m.mu.Unlock()
	return menu, nil
}

func (m *Manager) cursorModels(ctx context.Context, login, folder string) ([]agent.ModelInfo, error) {
	menu, err := m.discoverCursor(ctx, login, folder)
	if err != nil {
		return nil, err
	}
	out := make([]agent.ModelInfo, 0, len(menu.models))
	if menu.models == nil {
		out, err = m.cliModels(ctx, "cursor", folder)
		if err != nil {
			return nil, err
		}
	} else {
		for _, model := range menu.models {
			out = append(out, model.info)
		}
	}
	applyImageInput(out, menu.canImage)
	return out, nil
}

func (m *Manager) cursorSelection(ctx context.Context, login, folder string, t agent.Target) (*cursorChoice, error) {
	m.mu.Lock()
	cached := m.cursor
	m.mu.Unlock()
	if cached.login != login || cached.folder != folder || time.Since(cached.at) > 3*time.Minute {
		var err error
		cached, err = m.discoverCursor(ctx, login, folder)
		if err != nil {
			return nil, err
		}
	}
	models := cached.models
	if models == nil {
		return nil, nil
	}
	for _, model := range models {
		if t.Model == model.info.ID {
			return model.choice(t)
		}
	}
	// The flat CLI kept the current -fast ID as a literal. Translate it
	// only when this exact base now advertises the corresponding control.
	// Do not reinterpret effort suffixes or collapse an additional tier.
	base, fast := strings.CutSuffix(t.Model, "-fast")
	for _, model := range models {
		if t.Model == "auto" && model.info.ID == "default" {
			return model.choice(t)
		}
		if fast && t.ServiceTier == "" && model.info.ID == base && model.info.FastTier == "fast" {
			t.Model, t.ServiceTier = base, "fast"
			return model.choice(t)
		}
	}
	return nil, errModel
}

// Supply the complete reported configuration at process startup. Cursor
// can otherwise choose Fast=true or change the user's global ACP defaults
// when a client writes individual options after session creation.
func (m cursorModel) choice(t agent.Target) (*cursorChoice, error) {
	if t.Effort != "" && !slices.Contains(m.info.Efforts, t.Effort) || t.ServiceTier != "" && t.ServiceTier != m.info.FastTier {
		return nil, errModel
	}
	c := cursorChoice{id: m.info.ID, argument: m.info.ID, values: map[string]string{}}
	var pairs []string
	hasToggle := slices.ContainsFunc(m.options, func(opt cursorOption) bool { return opt.toggle })
	for _, opt := range m.options {
		value := opt.initial
		if opt.toggle && t.Effort != "" {
			value = "true"
			if t.Effort == "off" {
				value = "false"
			}
		}
		if opt.effort && t.Effort != "" && (t.Effort != "off" || !hasToggle) {
			value = t.Effort
		}
		if opt.key == "fast" {
			value = "false"
			if t.ServiceTier == "fast" {
				value = "true"
			}
		}
		pairs = append(pairs, opt.key+"="+value)
		c.values[opt.key] = value
	}
	if len(pairs) > 0 {
		c.argument += "[" + strings.Join(pairs, ",") + "]"
	} else if c.id == "default" {
		c.argument = "auto"
	}
	return &c, nil
}

func (choice *cursorChoice) verify(state object, complete bool) error {
	if choice == nil {
		return nil
	}
	if actual := acpModel(state); (complete || actual != "") && actual != choice.id {
		return errRerouted
	}
	seen := map[string]bool{}
	for _, raw := range arr(state["configOptions"]) {
		opt := obj(raw)
		key := str(opt["id"])
		want, ok := choice.values[key]
		if ok {
			if opt["currentValue"] != want {
				return errModel
			}
			seen[key] = true
		} else if key == "fast" || opt["category"] == "thought_level" {
			return errModel
		}
	}
	if complete && len(seen) != len(choice.values) {
		return errModel
	}
	return nil
}
