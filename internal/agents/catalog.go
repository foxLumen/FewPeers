package agents

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"fewpeers/internal/agent"
)

var (
	modelID     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_./:+@-]{0,143}$`)
	errNoModels = errors.New("本机助手没有返回可用模型，请检查登录及模型配置")
)

// Catalog reads only the selected local login. External API combinations use
// the provider's own key-bound catalog, never the currently signed-in account.
func (m *Manager) Catalog(ctx context.Context, target agent.Target, folder string) (agent.Catalog, error) {
	var catalog agent.Catalog
	if err := target.ValidateOptions(); err != nil {
		return catalog, err
	}
	// FewPeers can use an installed subscription as its model channel.
	// ValidateOptions above restricts that pairing to supported clients.
	if (target.Executor != "" && target.Executor != "fewpeers") || agent.IsAPI(target.Route) {
		return catalog, errProvider
	}
	unnamed := target.AccountID == ""
	target = target.NativeLogin()
	if !m.Available(target.Route) {
		return catalog, errMissing
	}
	if folder != "" {
		if _, err := m.Folder("", folder); err != nil {
			return catalog, err
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 22*time.Second)
	defer cancel()
	switch target.Route {
	case "antigravity", "cursor":
		login, err := m.checkLogin(ctx, target.Route, folder)
		if err != nil {
			return catalog, err
		}
		if target.AccountID != "" && target.AccountID != login.id {
			return catalog, errAccount
		}
		billing := make(chan agent.Catalog, 1)
		go func() { billing <- m.catalogBilling(ctx, target.Route, folder, login) }()
		var models []agent.ModelInfo
		if target.Route == "cursor" {
			models, err = m.cursorModels(ctx, login.id, folder)
		} else {
			models, err = m.cliModels(ctx, target.Route, folder)
		}
		if err != nil {
			return catalog, err
		}
		catalog = <-billing
		if unnamed {
			catalog.LoginID = login.id
		}
		catalog.Models = models
		current, err := m.checkLogin(ctx, target.Route, folder)
		if err != nil || current.id != login.id {
			return agent.Catalog{}, errAccount
		}
	default:
		peer, err := m.connect(ctx, agent.Target{Route: target.Route, AccountID: target.AccountID}, folder, "")
		if err != nil {
			return catalog, err
		}
		defer peer.close()
		switch target.Route {
		case "codex":
			catalog.Models, err = peer.codexModels()
			if err == nil && len(catalog.Models) > 0 {
				if limits, limitErr := peer.call("account/rateLimits/read", object{}, nil); limitErr == nil {
					catalog.Plan, catalog.Limits = codexLimits(limits)
				}
			}
		case "grok":
			catalog = m.catalogBilling(ctx, target.Route, folder, peer.login)
			catalog.Models = grokModels(peer.modelState)
			if len(catalog.Models) == 0 {
				catalog.Models, err = m.cliModels(ctx, target.Route, folder)
			}
			applyImageInput(catalog.Models, peer.canImage)
		case "pi":
			catalog.Models, err = peer.piModels()
		default:
			return catalog, errMissing
		}
		if err != nil {
			return agent.Catalog{}, err
		}
		// Discovery does not send user content. Recheck a known login, but
		// retain unbound discovery for Pi and clients without profile data.
		if peer.login.id != "" {
			if unnamed {
				catalog.LoginID = peer.login.id
			}
			if err = peer.confirmIdentity(peer.login.id); err != nil {
				return agent.Catalog{}, err
			}
		}
	}
	if len(catalog.Models) == 0 {
		return agent.Catalog{}, errNoModels
	}
	return catalog, nil
}

func modelInfo(id, name string) agent.ModelInfo {
	if name == "" {
		name = id
	}
	return agent.ModelInfo{ID: id, Name: clipped(name, 144)}
}

func appendEffort(model *agent.ModelInfo, effort string) {
	if effort != "" && (agent.Target{Effort: effort}).ValidateOptions() == nil && !slices.Contains(model.Efforts, effort) {
		model.Efforts = append(model.Efforts, effort)
	}
}

func (p *peerProcess) codexModels() ([]agent.ModelInfo, error) {
	var models []agent.ModelInfo
	seen := map[string]bool{}
	params := object{"limit": 100, "includeHidden": false, "modelProvider": "openai"}
	for range 32 {
		page, err := p.call("model/list", params, nil)
		if err != nil {
			return nil, err
		}
		for _, raw := range arr(page["data"]) {
			item := obj(raw)
			id := str(item["model"])
			if id == "" {
				id = str(item["id"])
			}
			if item["hidden"] == true || !modelID.MatchString(id) {
				continue
			}
			model := modelInfo(id, str(item["displayName"]))
			if modalities := arr(item["inputModalities"]); len(modalities) > 0 {
				ok := slices.Contains(modalities, any("image"))
				model.ImageInput = &ok
			}
			model.Default = item["isDefault"] == true
			for _, option := range arr(item["supportedReasoningEfforts"]) {
				appendEffort(&model, str(obj(option)["reasoningEffort"]))
			}
			if level := str(item["defaultReasoningEffort"]); slices.Contains(model.Efforts, level) {
				model.DefaultEffort = level
			}
			for _, rawTier := range arr(item["serviceTiers"]) {
				tier := obj(rawTier)
				if strings.EqualFold(str(tier["name"]), "fast") || str(tier["id"]) == "fast" {
					model.FastTier = str(tier["id"])
					break
				}
			}
			if len(arr(item["serviceTiers"])) == 0 {
				for _, rawTier := range arr(item["additionalSpeedTiers"]) {
					if str(rawTier) == "fast" {
						model.FastTier = "fast"
					}
				}
			}
			if (agent.Target{Route: "codex", ServiceTier: model.FastTier}).ValidateOptions() != nil {
				model.FastTier = ""
			}
			models = append(models, model)
		}
		cursor := str(page["nextCursor"])
		if cursor == "" {
			return models, nil
		}
		if seen[cursor] {
			return nil, errProtocol
		}
		seen[cursor] = true
		params["cursor"] = cursor
	}
	return nil, errProtocol
}

func codexLimits(data object) (string, []agent.Limit) {
	main := obj(data["rateLimits"])
	plan := str(main["planType"])
	if !validID.MatchString(plan) {
		plan = ""
	}
	var limits []agent.Limit
	add := func(snapshot object, label string) {
		for _, field := range []string{"primary", "secondary"} {
			window := obj(snapshot[field])
			used, ok := window["usedPercent"].(float64)
			if !ok || used < 0 || used > 100 {
				continue
			}
			remaining := 100 - used
			name := label
			if minutes := number(window["windowDurationMins"]); minutes > 0 {
				if minutes%60 == 0 {
					name += fmt.Sprintf(" · %d 小时", minutes/60)
				} else {
					name += fmt.Sprintf(" · %d 分钟", minutes)
				}
			} else if field == "secondary" {
				name += " · 其他额度"
			}
			limits = append(limits, agent.Limit{Label: name, RemainingPercent: &remaining, ResetsAt: number(window["resetsAt"]) * 1000})
		}
	}
	add(main, "Codex")
	byID := obj(data["rateLimitsByLimitId"])
	var ids []string
	for id := range byID {
		if id == str(main["limitId"]) || (id == "codex" && len(limits) > 0) || !validID.MatchString(id) {
			continue
		}
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		add(obj(byID[id]), id)
	}
	return plan, limits
}

func (m *Manager) agyLimits(ctx context.Context, folder string) []agent.Limit {
	ctx, cancel := context.WithTimeout(ctx, 13*time.Second)
	defer cancel()
	raw, err := m.commandOutput(ctx, "antigravity", folder, "usage", "--json")
	var response object
	if err != nil || len(raw) > 1<<20 || json.Unmarshal(raw, &response) != nil {
		return nil
	}
	var limits []agent.Limit
	for _, group := range arr(obj(obj(response["command"])["data"])["groups"]) {
		for _, item := range arr(obj(group)["buckets"]) {
			bucket := obj(item)
			fraction, ok := bucket["remaining_fraction"].(float64)
			if !ok || fraction < 0 || fraction > 1 {
				continue
			}
			remaining := fraction * 100
			limit := agent.Limit{Label: clipped(strings.TrimSpace(str(obj(group)["name"])+" "+str(bucket["name"])), 90), RemainingPercent: &remaining}
			if reset, err := time.Parse(time.RFC3339, str(bucket["reset_time"])); err == nil {
				limit.ResetsAt = reset.UnixMilli()
			}
			limits = append(limits, limit)
		}
	}
	return limits
}
