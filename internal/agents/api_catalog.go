package agents

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"time"

	"fewpeers/internal/agent"
)

// These are the levels that the installed Responses client can actually
// forward. A provider may support fewer; never add levels absent in its list.
func codexAPIEffort(level string) bool {
	switch level {
	case "low", "medium", "high", "xhigh", "max":
		return true
	}
	return false
}

// FilterCatalog intersects the provider catalog obtained with the selected
// account with the external executor's supported options. No login data or
// real API keys are needed for local capability discovery.
func (m *Manager) FilterCatalog(ctx context.Context, target agent.Target, catalog agent.Catalog) (agent.Catalog, error) {
	if err := ctx.Err(); err != nil {
		return agent.Catalog{}, err
	}
	if target.Executor == "" || target.ValidateOptions() != nil {
		return agent.Catalog{}, errProvider
	}
	if !m.Available(target.Executor) {
		return agent.Catalog{}, errMissing
	}
	catalog.Models = slices.DeleteFunc(slices.Clone(catalog.Models), func(model agent.ModelInfo) bool { return model.ImageOutput })
	if len(catalog.Models) == 0 {
		return agent.Catalog{}, errNoModels
	}
	var options map[string]agent.ModelInfo
	if target.Executor == "antigravity" {
		var err error
		options, err = m.geminiOptions(ctx, catalog.Models)
		if err != nil {
			return agent.Catalog{}, err
		}
	}
	var enabled []agent.ModelInfo
	for _, model := range catalog.Models {
		if !apiModelID.MatchString(model.ID) {
			continue
		}
		model.FastTier = ""
		supported := codexAPIEffort
		if target.Executor == "antigravity" {
			actual, ok := options[model.ID]
			if !ok {
				continue
			}
			model.Default, model.DefaultEffort = actual.Default, actual.DefaultEffort
			supported = func(level string) bool { return slices.Contains(actual.Efforts, level) }
		}
		var levels []string
		for _, level := range model.Efforts {
			if supported(level) {
				levels = append(levels, level)
			}
		}
		model.Efforts = levels
		if !slices.Contains(levels, model.DefaultEffort) {
			model.DefaultEffort = ""
		}
		enabled = append(enabled, model)
	}
	if len(enabled) == 0 {
		return agent.Catalog{}, errNoModels
	}
	catalog.Models = enabled
	return catalog, nil
}

// A temporary profile, dummy key, network confinement and a closed relay gate
// let us query ACP model-dependent settings without touching a signed-in session.
func (m *Manager) geminiOptions(ctx context.Context, models []agent.ModelInfo) (map[string]agent.ModelInfo, error) {
	ctx, cancel := context.WithTimeout(ctx, 18*time.Second)
	defer cancel()
	index := slices.IndexFunc(models, func(model agent.ModelInfo) bool { return apiModelID.MatchString(model.ID) })
	if index < 0 {
		return nil, errNoModels
	}
	target := agent.Target{Route: "gemini", Executor: "antigravity", Model: models[index].ID}
	relay, err := openRelay(ctx, target, "discovery", nil)
	if err != nil {
		return nil, err
	}
	defer relay.close()
	temp, err := os.MkdirTemp("", "fewpeers-catalog-")
	if err != nil {
		return nil, errPrivateProcess
	}
	defer os.RemoveAll(temp)
	folder, err := filepath.EvalSymlinks(temp)
	if err != nil {
		return nil, errPrivateProcess
	}
	peer, err := m.apiPeer(ctx, relay, folder)
	if err != nil {
		return nil, err
	}
	defer peer.close()
	id, opened, err := peer.openACP("", folder, nil)
	if err != nil {
		return nil, err
	}
	// The temporary session starts in the CLI's default mode. Confirm a
	// read-only mode before requesting any model-specific configuration.
	opened, err = peer.readOnlyACP(id, opened)
	if err != nil {
		return nil, err
	}
	original := acpModel(opened)
	option := acpOption(opened, "model")
	available := map[string]agent.ModelInfo{}
	for _, raw := range arr(option["options"]) {
		name := str(obj(raw)["value"])
		if !slices.ContainsFunc(models, func(model agent.ModelInfo) bool { return model.ID == name }) {
			continue
		}
		state, err := peer.setACPOption(id, option, name)
		if err != nil || acpModel(state) != name {
			continue
		}
		choice := agent.ModelInfo{ID: name, Default: name == original, DefaultEffort: acpEffort(state, name)}
		for _, option := range arr(acpOption(state, "thought_level")["options"]) {
			appendEffort(&choice, str(obj(option)["value"]))
		}
		available[name] = choice
	}
	return available, ctx.Err()
}
