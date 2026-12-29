package agent

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

var nativeModelID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:+@-]{0,143}$`)

func (e *Engine) apiCredential(target Target) (string, error) {
	if !IsAPI(target.Route) || target.Platform() != "fewpeers" || target.ValidateOptions() != nil ||
		(target.AccountID != "" && !ValidAccountID(target.AccountID)) {
		return "", errors.New("请检查模型服务、账号和执行平台")
	}
	if e.getKey != nil {
		key := e.getKey(target.CredentialSlot())
		if strings.TrimSpace(key) != "" && !strings.ContainsAny(key, "\r\n") {
			return key, nil
		}
	}
	return "", errors.New("请在连接设置中添加这个服务的 API 密钥")
}

type catalogModel struct {
	ID     string   `json:"id"`
	Name   string   `json:"name"`
	Input  []string `json:"input_modalities"`
	Output []string `json:"output_modalities"`
	Effort *struct {
		Levels  []string `json:"supported_levels"`
		Default string   `json:"default_level"`
	} `json:"effort"`
}

func (model catalogModel) textModel(route string) (ModelInfo, bool) {
	id := model.ID
	if route == "gemini" {
		id = strings.TrimPrefix(id, "models/")
	}
	if route == "gemini" && geminiImageModel(id) {
		if len(model.Input) > 0 && !slices.Contains(model.Input, "text") || len(model.Output) > 0 && !slices.Contains(model.Output, "image") {
			return ModelInfo{}, false
		}
		enabled := len(model.Input) == 0 || slices.Contains(model.Input, "image")
		return ModelInfo{ID: id, Name: id + " · 图片生成", ImageInput: &enabled, ImageOutput: true}, true
	}
	if !nativeModelID.MatchString(id) || (len(model.Input) > 0 && !slices.Contains(model.Input, "text")) ||
		(len(model.Output) > 0 && !slices.Contains(model.Output, "text")) {
		return ModelInfo{}, false
	}
	// OpenAI-compatible listings may include models unable to produce text.
	for _, unsupported := range []string{"embedding", "-image", "-tts", "-audio", "imagen-", "veo-", "-video", "-live", "-realtime", "nano-banana", "-music", "-ocr", "cogview", "cogvideo"} {
		if strings.Contains(strings.ToLower(id), unsupported) {
			return ModelInfo{}, false
		}
	}
	info := ModelInfo{ID: id, Name: id}
	if len(model.Input) > 0 {
		enabled := slices.Contains(model.Input, "image")
		info.ImageInput = &enabled
	}
	if safeName(model.Name) {
		info.Name = model.Name
	}
	info.Efforts, info.DefaultEffort = knownEfforts(route, id)
	// DeepSeek reports supported levels per model. The off switch is
	// independent of this list. Do not widen an advertised list with aliases.
	if route == "deepseek" && model.Effort != nil {
		info.Efforts = []string{"none"}
		info.DefaultEffort = ""
		for _, level := range model.Effort.Levels {
			if optionCode.MatchString(level) && !slices.Contains(info.Efforts, level) {
				info.Efforts = append(info.Efforts, level)
			}
		}
		if slices.Contains(info.Efforts, model.Effort.Default) {
			info.DefaultEffort = model.Effort.Default
		}
	}
	return info, true
}

// Known protocol capabilities only. The list of selectable models always
// comes from the account's /models response, including unknown future IDs.
// https://api-docs.deepseek.com/api/list-models/
// https://docs.bigmodel.cn/cn/guide/capabilities/thinking
// https://ai.google.dev/gemini-api/docs/openai#thinking
// https://ai.google.dev/gemini-api/docs/thinking#thinking-levels
func knownEfforts(route, model string) ([]string, string) {
	switch route {
	case "deepseek":
		switch model {
		case "deepseek-flash", "deepseek-v4-flash", "deepseek-v4-pro":
			return []string{"none", "low", "high", "max"}, "high"
		}
	case "glm":
		switch strings.ToLower(model) {
		case "glm-5.4", "glm-5.3", "glm-5.3-flash", "glm-5.3-flashx":
			return []string{"low", "high", "max"}, "max"
		case "glm-5.2":
			return []string{"none", "high", "max"}, "max"
		case "glm-5.1", "glm-5", "glm-4.7", "glm-4.7-flash", "glm-4.7-flashx", "glm-4.6", "glm-4.5", "glm-4.5-air":
			return []string{"none", "enabled"}, ""
		}
	case "gemini":
		switch model {
		case "gemini-helium":
			return []string{"minimal", "low", "medium", "high", "xhigh"}, "high"
		case "gemini-4-hydrogen", "gemini-4-neon":
			return []string{"low", "medium", "high", "xhigh"}, "high"
		case "gemini-4-carbon", "gemini-3.8-flash":
			return []string{"low", "medium", "high"}, "medium"
		case "gemini-3.6-flash":
			return []string{"minimal", "low", "medium", "high"}, "medium"
		case "gemini-3.5-flash-lite", "gemini-3.1-flash-lite":
			return []string{"minimal", "low", "medium", "high"}, "minimal"
		case "gemini-3.1-pro-preview":
			return []string{"low", "medium", "high"}, "high"
		case "gemini-3-flash-preview":
			return []string{"minimal", "low", "medium", "high"}, "high"
		case "gemini-3-pro-preview":
			return []string{"low", "high"}, "high"
		case "gemini-2.5-flash", "gemini-2.5-flash-lite":
			return []string{"none", "low", "medium", "high"}, ""
		case "gemini-2.5-pro":
			return []string{"low", "medium", "high"}, ""
		}
	}
	return nil, ""
}

// Each credential generation owns a separate catalog. A delayed HTTP reply
// can only populate its own generation, never the replacement account.
type accountCatalog struct {
	mu                 sync.RWMutex
	started, published uint64
	models             map[string]ModelInfo
	requireRefresh     bool
}

func (e *Engine) InvalidateCatalog(slot string) {
	e.announced.Store(slot, &accountCatalog{requireRefresh: true})
}

// Catalog uses the same fixed official API origin and exact key slot as Run.
// It never calls an inference endpoint or retries on a different account.
func (e *Engine) Catalog(ctx context.Context, target Target) (Catalog, error) {
	if err := ctx.Err(); err != nil {
		return Catalog{}, err
	}
	slot := target.CredentialSlot()
	raw, _ := e.announced.LoadOrStore(slot, &accountCatalog{})
	cache := raw.(*accountCatalog)
	cache.mu.Lock()
	cache.started++
	sequence := cache.started
	cache.mu.Unlock()
	key, err := e.apiCredential(target)
	if err != nil {
		return Catalog{}, err
	}
	catalog, err := e.listModels(ctx, target.Route, key)
	if err != nil {
		return Catalog{}, err
	}
	metadata := make(map[string]ModelInfo, len(catalog.Models))
	for _, model := range catalog.Models {
		model.Efforts = slices.Clone(model.Efforts)
		metadata[model.ID] = model
	}
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if current, _ := e.announced.Load(slot); current != cache || ctx.Err() != nil {
		return Catalog{}, ErrAuthorizationChanged
	}
	if sequence < cache.published {
		return Catalog{}, errors.New("模型列表已更新，请重新选择")
	}
	cache.models, cache.published, cache.requireRefresh = metadata, sequence, false
	return catalog, nil
}

func (e *Engine) listModels(ctx context.Context, route, key string) (Catalog, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	endpoint := strings.TrimSuffix(endpoints[route], "/chat/completions") + "/models"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return Catalog{}, errMalformed
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+key)
	res, err := e.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return Catalog{}, ctx.Err()
		}
		return Catalog{}, errors.New("无法获取模型目录，请检查网络")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return Catalog{}, statusError(res.StatusCode)
	}
	const maxCatalog = 2 << 20
	data, err := io.ReadAll(io.LimitReader(res.Body, maxCatalog+1))
	if ctx.Err() != nil {
		return Catalog{}, ctx.Err()
	}
	var reply struct {
		Data  []catalogModel `json:"data"`
		Error any            `json:"error"`
	}
	if err != nil || len(data) > maxCatalog || json.Unmarshal(data, &reply) != nil || reply.Error != nil {
		return Catalog{}, errMalformed
	}
	var out Catalog
	var images []ModelInfo
	seen := map[string]bool{}
	for _, model := range reply.Data {
		info, ok := model.textModel(route)
		if !ok || seen[info.ID] || strings.Contains(info.ID, key) {
			continue
		}
		if strings.Contains(info.Name, key) {
			info.Name = info.ID
		}
		seen[info.ID] = true
		if info.ImageOutput {
			images = append(images, info)
		} else {
			out.Models = append(out.Models, info)
		}
	}
	out.Models = append(out.Models, images...)
	if len(out.Models) == 0 {
		return Catalog{}, errors.New("当前账号未返回可供对话的模型")
	}
	return out, nil
}

func (e *Engine) modelMetadata(t Target) (ModelInfo, bool) {
	raw, ok := e.announced.Load(t.CredentialSlot())
	if !ok {
		return ModelInfo{}, false
	}
	cache := raw.(*accountCatalog)
	cache.mu.RLock()
	defer cache.mu.RUnlock()
	model, found := cache.models[t.Model]
	return model, found && !cache.requireRefresh
}

// EffectiveTarget is a local check used before scheduling a whole team. It
// fills in the service default for comparisons only. The stored participant
// and the continuation wire format stay unchanged.
func (e *Engine) EffectiveTarget(t Target) (Target, error) {
	if !IsAPI(t.Route) {
		return t, nil
	}
	levels, defaultLevel := knownEfforts(t.Route, t.Model)
	listed := false
	if raw, ok := e.announced.Load(t.CredentialSlot()); ok {
		cache := raw.(*accountCatalog)
		cache.mu.RLock()
		defer cache.mu.RUnlock()
		if cache.requireRefresh {
			return t, errors.New("账号已更新，请刷新模型列表后重试")
		}
		listed = cache.models != nil
		if listed {
			info, found := cache.models[t.Model]
			if !found {
				return t, errors.New("这个账号已无法使用原型号，请重新选择或交给其他 AI")
			}
			levels, defaultLevel = info.Efforts, info.DefaultEffort
		}
	}
	// An explicit level must be supported by the account and the selected
	// executor. In the absence of a live account list, built-in defaults
	// apply only to the native API path.
	known := listed || (t.Executor == "" && (len(levels) > 0 || t.Route != "deepseek"))
	if known && t.Effort != "" && !slices.Contains(levels, t.Effort) {
		return t, errors.New("该模型未声明所选推理档位，请刷新模型列表或改用默认设置")
	}
	if t.Executor == "" && t.Effort == "" {
		t.Effort = defaultLevel
	}
	return t, nil
}

func (e *Engine) checkEffort(ctx context.Context, target Target) error {
	if target.Route == "deepseek" && target.Effort != "" {
		// Future model IDs may declare options absent from the built-in list.
		if levels, _ := knownEfforts(target.Route, target.Model); len(levels) == 0 {
			raw, ok := e.announced.Load(target.CredentialSlot())
			if ok {
				cache := raw.(*accountCatalog)
				cache.mu.RLock()
				ok = cache.models != nil
				cache.mu.RUnlock()
			}
			if !ok {
				if _, err := e.Catalog(ctx, target); err != nil {
					return err
				}
			}
		}
	}
	_, err := e.EffectiveTarget(target)
	return err
}

func applyOptions(payload map[string]any, target Target) {
	if target.Route == "deepseek" || target.Route == "gemini" {
		payload["stream_options"] = map[string]bool{"include_usage": true}
	}
	if target.Effort == "" {
		return
	}
	if target.Route == "deepseek" || target.Route == "glm" {
		if target.Effort == "none" {
			payload["thinking"] = map[string]string{"type": "disabled"}
			return
		}
		payload["thinking"] = map[string]string{"type": "enabled"}
		if target.Effort == "enabled" {
			return
		}
	}
	payload["reasoning_effort"] = target.Effort
}

// Reuse the provider's account-specific model metadata. A restored menu may
// predate this engine, in which case fetch the catalog without user content.
func (e *Engine) CheckImageInput(ctx context.Context, t Target) error {
	info, ok := e.modelMetadata(t)
	if !ok {
		if _, err := e.Catalog(ctx, t); err != nil {
			return err
		}
		info, ok = e.modelMetadata(t)
	}
	if !ok || info.ImageInput != nil && !*info.ImageInput {
		return errNoImageInput
	}
	return ctx.Err()
}
