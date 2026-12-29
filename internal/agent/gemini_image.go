package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
)

// These models use a different wire protocol. Only surface entries actually
// returned by the chosen account, never invent an entitlement or reroute text.
// https://ai.google.dev/gemini-api/docs/image-generation
func geminiImageModel(id string) bool {
	switch id {
	case "gemini-nano-banana-3", "gemini-nano-banana-2.1", "gemini-3.1-flash-lite-image", "gemini-3.1-flash-image", "gemini-3-pro-image", "gemini-2.5-flash-image":
		return true
	}
	return false
}

type interactionPart struct {
	Type string `json:"type"`
	Text string `json:"text,omitempty"`
	MIME string `json:"mime_type,omitempty"`
	Data string `json:"data,omitempty"`
}

type interactionStep struct {
	Type    string            `json:"type"`
	Content []interactionPart `json:"content"`
}

func imageSteps(in Request, redact *strings.Replacer) ([]interactionStep, error) {
	var steps []interactionStep
	for _, m := range in.Messages {
		kind := "user_input"
		switch m.Role {
		case "assistant":
			kind = "model_output"
		case "user":
		default:
			return nil, errMalformed
		}
		steps = append(steps, interactionStep{Type: kind, Content: []interactionPart{{Type: "text", Text: redact.Replace(m.Content)}}})
	}
	if len(steps) == 0 || steps[len(steps)-1].Type != "user_input" {
		return nil, errMalformed
	}
	last := &steps[len(steps)-1]
	for _, f := range in.Files {
		if f.Reference() {
			return nil, errors.New("图片生成模型不能使用本地文件工具，请改附图片或引用文字")
		}
		if f.Kind == "" {
			note := fmt.Sprintf("\n参考资料 %q\n%q", f.Name, f.Text)
			last.Content = append(last.Content, interactionPart{Type: "text", Text: redact.Replace(note)})
		}
	}
	for _, f := range in.Files {
		if f.Kind == "image" {
			mime, data := f.ImageData()
			last.Content = append(last.Content, interactionPart{Type: "image", MIME: mime, Data: data})
		}
	}
	return steps, nil
}

// The Interactions endpoint is stateless for FewPeers. Only user and visible
// model steps cross the boundary; no tools or provider-side conversation ID.
// https://ai.google.dev/api/interactions-api
func (e *Engine) generateImage(ctx context.Context, in Request, key string, emit func(Progress), timer *runTimer) (Result, error) {
	var result Result
	// A new process must re-check availability, including on a direct retry.
	info, found := e.modelMetadata(in.Target)
	if !found {
		if _, err := e.Catalog(ctx, in.Target); err != nil {
			return result, err
		}
		info, found = e.modelMetadata(in.Target)
	}
	if !found || !info.ImageOutput {
		return result, errors.New("该账号未提供所选图片模型，请刷新列表")
	}
	if info.ImageInput != nil && !*info.ImageInput && HasImages(in.Files) {
		return result, errNoImageInput
	}
	tools := newRunTools(in, key)
	steps, err := imageSteps(in, tools.redact)
	if err != nil {
		return result, err
	}
	raw, err := json.Marshal(map[string]any{"model": in.Target.Model, "store": false, "input": steps})
	if err != nil || len(raw) > 14<<20 {
		return result, errors.New("图片和文字合计过长，请减少材料")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://generativelanguage.googleapis.com/v1beta/interactions", bytes.NewReader(raw))
	if err != nil {
		return result, errMalformed
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Api-Revision", "2026-05-20")
	req.Header.Set("X-Goog-Api-Key", key)
	if err = e.checkAccess(ctx, in.Target, key); err != nil {
		return result, err
	}
	end := timer.beginRequest()
	response, err := e.client.Do(req)
	if err != nil {
		end()
		if ctx.Err() != nil {
			return result, ctx.Err()
		}
		return result, errors.New("图片服务没有响应，请检查连接。未自动重发")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		end()
		return result, statusError(response.StatusCode)
	}
	const maxResponse = 14 << 20
	data, err := io.ReadAll(io.LimitReader(response.Body, maxResponse+1))
	end()
	if ctx.Err() != nil {
		return result, ctx.Err()
	}
	if err != nil || len(data) > maxResponse {
		return result, errImage
	}
	var out struct {
		Model, Status string
		Steps         []interactionStep
		Usage         struct {
			Input  *int `json:"total_input_tokens"`
			Output *int `json:"total_output_tokens"`
			Read   *int `json:"total_cached_tokens"`
		}
	}
	if json.Unmarshal(data, &out) != nil {
		return result, errMalformed
	}
	var part Result
	tokenUsage{Prompt: out.Usage.Input, Completion: out.Usage.Output, Hit: out.Usage.Read}.update(&part)
	AddUsage(&result, part, false)
	// Keep verified model attribution even when the operation fails or
	// returns a different model. Never publish the rejected payload.
	reported := strings.TrimPrefix(out.Model, "models/")
	if nativeModelID.MatchString(reported) && tools.redact.Replace(reported) == reported {
		result.Model = reported
	}
	if out.Status != "completed" {
		return result, errors.New("图片服务未完成这次请求，未自动重发")
	}
	if out.Model != "" && result.Model != in.Target.Model {
		return result, errors.New("图片服务返回的型号与所选型号不一致，已停止")
	}
	var updates []Progress
	var pictures []Material
	textBytes := 0
	for _, step := range out.Steps {
		if step.Type != "model_output" {
			continue
		}
		for _, block := range step.Content {
			switch block.Type {
			case "text":
				if strings.TrimSpace(block.Text) == "" {
					continue
				}
				textBytes += len(block.Text)
				if textBytes > 480000 {
					return result, errMalformed
				}
				updates = append(updates, Progress{Delta: tools.redact.Replace(block.Text)})
			case "image":
				if !slices.Contains([]string{"image/png", "image/jpeg", "image/gif"}, block.MIME) || len(pictures) >= 4 {
					return result, errImage
				}
				pic, err := Picture("data:" + block.MIME + ";base64," + block.Data)
				if err != nil {
					return result, err
				}
				pictures = append(pictures, pic)
				updates = append(updates, Progress{Document: &pic})
			default:
				return result, errMalformed
			}
		}
	}
	if len(updates) == 0 {
		return result, errors.New("没有收到可显示的图片或文字，未自动重发")
	}
	if err = CheckFiles(pictures); err != nil {
		return result, err
	}
	if err = e.checkAccess(ctx, in.Target, key); err != nil {
		return result, err
	}
	for _, update := range updates {
		emit(update)
	}
	return result, nil
}
