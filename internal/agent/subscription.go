package agent

import (
	"context"
	"errors"
	"slices"
)

// A subscription is available only through its installed, authenticated
// client. FewPeers owns the conversation, so the transport gets a fresh
// request with the visible context and never an existing native thread.
func (e *Engine) RunSubscription(ctx context.Context, request Request, client Runner, emit func(Progress)) (Result, error) {
	if request.Target.Executor != "fewpeers" || request.Target.ValidateOptions() != nil || request.APIKey != "" || request.NativeID != "" || request.NativeVersion != "" || len(request.Messages) == 0 || client == nil {
		return Result{}, errors.New("请为 FewPeers 选择受支持的本机订阅")
	}
	if err := ValidateAttachments(request.Files); err != nil {
		return Result{}, err
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	request.Target.Executor = ""
	request.Messages = slices.Clone(request.Messages)
	// No credentials, executable extensions or MCP sessions cross this bridge.
	request.Extensions = nil
	request.Permission = request.Access()
	if request.Target.Route == "antigravity" {
		request.Permission = "readonly"
	}
	emit(Progress{Action: map[string]string{"codex": "通过 Codex 使用 ChatGPT 订阅", "antigravity": "通过 Antigravity 使用 Google 订阅"}[request.Target.Route]})
	result, err := client.Run(ctx, request, emit)
	result.NativeID, result.NativeVersion, result.NativeModel = "", "", ""
	return result, err
}
