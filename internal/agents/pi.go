package agents

import (
	"errors"
	"slices"

	"fewpeers/internal/agent"
)

func (p *peerProcess) piCall(command string, params object) (object, error) {
	params["type"] = command
	params["id"] = command
	if err := p.send(params); err != nil {
		return nil, err
	}
	for {
		msg, err := p.next()
		if err != nil {
			return nil, err
		}
		if msg["type"] != "response" || msg["id"] != command {
			continue
		}
		if msg["success"] != true {
			return nil, errProtocol
		}
		return obj(msg["data"]), nil
	}
}

func (p *peerProcess) piState() (object, error) { return p.piCall("get_state", object{}) }

func (p *peerProcess) piLeaf(since string) (string, error) {
	params := object{}
	if since != "" {
		params["since"] = since
	}
	data, err := p.piCall("get_entries", params)
	if err != nil {
		return "", errResume
	}
	leaf := str(data["leafId"])
	if !validID.MatchString(leaf) {
		return "", errResume
	}
	return leaf, nil
}

func (m *Manager) runPi(p *peerProcess, q agent.Request, sessionPath string, emit func(agent.Progress)) (result agent.Result, err error) {
	state, err := p.piState()
	if err != nil {
		return result, err
	}
	result.NativeID = str(state["sessionId"])
	if !validID.MatchString(result.NativeID) || (q.NativeID != "" && result.NativeID != q.NativeID) {
		return result, errResume
	}
	if state["isStreaming"] == true || state["isCompacting"] == true || number(state["pendingMessageCount"]) != 0 {
		return result, errConflict
	}
	model := obj(state["model"])
	id := str(model["id"])
	if id == "" {
		return result, errors.New("Pi 未配置模型，请先在 Pi 中完成设置")
	}
	result.Model = piModelID(model)
	if result.Model == "" || q.Target.Model != "" && q.Target.Model != result.Model {
		return result, errModel
	}
	result.NativeModel = result.Model
	if q.Target.Effort != "" {
		levels, err := p.piCall("get_available_thinking_levels", object{})
		if err != nil || !slices.Contains(arr(levels["levels"]), any(q.Target.Effort)) || str(state["thinkingLevel"]) != q.Target.Effort {
			return result, errModel
		}
	}
	prompt := object{"type": "prompt", "id": "question", "message": textPrompt(q)}
	if images := pictureBlocks(q.Files); len(images) > 0 {
		if !slices.Contains(arr(model["input"]), any("image")) {
			return result, errNoImage
		}
		prompt["images"] = images
	}
	path := str(state["sessionFile"])
	previousLeaf := agent.NativeCheckpointID(q.NativeVersion)
	if q.NativeID != "" {
		if path != sessionPath || previousLeaf == "" {
			return result, errResume
		}
		leaf, err := p.piLeaf(previousLeaf)
		if err != nil {
			return result, err
		}
		if leaf != previousLeaf {
			return result, errConflict
		}
		// Confirm the live cursor and the complete persisted branch just before
		// the prompt. An edit can preserve every ID on that branch.
		record, err := m.piRecord(p.ctx, q.Folder, q.NativeID, q.NativeVersion, q.Target.Model, "")
		if err != nil {
			return result, err
		}
		if record.path != path {
			return result, errConflict
		}
	}
	if err = p.send(prompt); err != nil {
		return result, err
	}
	var meter piMeter
	// Every early exit keeps the last measured, unfinished message. A
	// terminal receipt consumes the snapshot before this deferred flush.
	defer meter.interrupted(&result)
	emitted, finished := false, false
	for {
		msg, err := p.next()
		if err != nil {
			return result, err
		}
		switch str(msg["type"]) {
		case "response":
			if msg["success"] != true {
				return result, remoteError(msg["error"])
			}
			if obj(msg["data"])["disposition"] == "handled" {
				return result, errProtocol
			}
		case "message_start":
			if message := obj(msg["message"]); message["role"] == "assistant" {
				meter.interrupted(&result)
				meter.observeModel(message)
				meter.update(obj(message["usage"]))
				emitted = false
				finished = false
			}
		case "message_update":
			update := obj(msg["assistantMessageEvent"])
			// Pi RPC lifts usage to the top level. The agent loop exposes
			// the same cumulative snapshot on both nested messages.
			message, partial := obj(msg["message"]), obj(update["partial"])
			meter.observeModel(partial, message, msg)
			meter.update(obj(msg["usage"]), obj(message["usage"]), obj(partial["usage"]))
			if update["type"] == "text_delta" {
				emit(agent.Progress{Delta: str(update["delta"])})
				emitted = true
			}
		case "message_end":
			m := obj(msg["message"])
			if m["role"] != "assistant" {
				continue
			}
			if !emitted {
				for _, c := range arr(m["content"]) {
					if obj(c)["type"] == "text" {
						emit(agent.Progress{Delta: str(obj(c)["text"])})
					}
				}
			}
			meter.finish(&result, m)
			// Some Pi responses only repeat one part of the selected pair.
			// Check every supplied field, but never complete a changed pair
			// using the previous provider or model.
			provider, hasProvider := m["provider"]
			reported, hasModel := m["model"]
			if hasProvider && str(provider) != str(model["provider"]) || hasModel && str(reported) != id {
				result.Model = piModelID(object{"id": reported, "provider": provider})
				return result, errRerouted
			}
			for _, c := range arr(m["content"]) {
				if block := obj(c); block["type"] == "image" {
					if err := emitPicture(emit, str(block["mimeType"]), str(block["data"])); err != nil {
						return result, err
					}
				}
			}
			switch str(m["stopReason"]) {
			case "stop":
				finished = true
			case "length":
				return result, errors.New("Pi 已达到输出上限，仅保留部分内容")
			case "error", "aborted":
				return result, remoteError(m["errorMessage"])
			default:
				return result, errProtocol
			}
		case "extension_ui_request":
			return result, errors.New("本次操作需要在 Pi 中确认")
		case "agent_settled":
			if !finished {
				return result, errors.New("Pi 未返回完整的结束消息，已保留收到的内容")
			}
			// The model has already answered. If the session cannot be
			// verified, preserve the answer and prevent an unsafe next send.
			result.NativeVersion = agent.UnverifiedNativeCheckpoint
			leaf, err := p.piLeaf(previousLeaf)
			if err == nil && leaf != previousLeaf {
				if path == "" {
					if saved, err := p.piState(); err == nil && str(saved["sessionId"]) == result.NativeID {
						path = str(saved["sessionFile"])
					}
				}
				if record, err := m.piRecord(p.ctx, q.Folder, result.NativeID, "", result.NativeModel, q.NativeVersion); err == nil &&
					record.path == path && agent.NativeCheckpointID(record.session.Version) == leaf {
					result.NativeVersion = record.session.Version
				}
			}
			return result, nil
		}
	}
}
