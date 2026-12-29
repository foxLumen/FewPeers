package agents

import (
	"context"
	"slices"
	"time"

	"fewpeers/internal/agent"
)

func applyImageInput(models []agent.ModelInfo, enabled bool) {
	for i := range models {
		models[i].ImageInput = &enabled
	}
}

func codexImageInput(models []agent.ModelInfo, id string) error {
	for _, model := range models {
		if id != "" && model.ID == id || id == "" && model.Default {
			if model.ImageInput == nil || !*model.ImageInput {
				return errNoImage
			}
			return nil
		}
	}
	return errNoImage
}

// Check against the actual client, even for a restored model menu. This
// initializes a protocol but never trusts a folder, opens a thread or sends a
// prompt. Each runner checks its actual session again before sending.
func (m *Manager) CheckImageInput(ctx context.Context, t agent.Target, folder string) error {
	if err := t.ValidateOptions(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 22*time.Second)
	defer cancel()
	probe := t.NativeLogin()
	probe.Executor = ""
	p, err := m.connect(ctx, probe, folder, "")
	if err != nil {
		return err
	}
	defer p.close()
	switch t.Route {
	case "pi":
		state, err := p.piState()
		if err != nil {
			return err
		}
		model := obj(state["model"])
		if id := piModelID(model); id == "" || t.Model != "" && id != t.Model {
			return errModel
		}
		if !slices.Contains(arr(model["input"]), any("image")) {
			return errNoImage
		}
		return nil
	case "codex":
		models, err := p.codexModels()
		if err != nil {
			return err
		}
		if err := codexImageInput(models, t.Model); err != nil {
			return err
		}
	case "grok", "cursor", "antigravity":
		if !p.canImage {
			return errNoImage
		}
	default:
		return errNoImage
	}
	return p.confirmIdentity(probe.AccountID)
}
