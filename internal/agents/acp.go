package agents

import (
	"errors"
	"strings"
	"time"

	"fewpeers/internal/agent"
)

func (p *peerProcess) initACPFor(route string) error {
	caps := object{}
	if route == "cursor" {
		caps["_meta"] = object{"parameterizedModelPicker": true}
	}
	out, err := p.call("initialize", object{"protocolVersion": 1, "clientCapabilities": caps, "clientInfo": nativeClientInfo()}, nil)
	if err != nil {
		return err
	}
	if number(out["protocolVersion"]) != 1 {
		return errProtocol
	}
	p.modelState = obj(obj(out["_meta"])["modelState"])
	cap := obj(out["agentCapabilities"])
	p.canLoad = cap["loadSession"] == true
	p.canImage = obj(cap["promptCapabilities"])["image"] == true
	p.canList = obj(cap["sessionCapabilities"])["list"] != nil
	return nil
}
func (p *peerProcess) listACP(route, folder string) ([]agent.Session, bool, error) {
	if !p.canList || !p.canLoad {
		return nil, false, errResume
	}
	return p.historyPages("session/list", "sessions", object{"cwd": folder}, func(session object) agent.Session {
		id := str(session["sessionId"])
		if !validID.MatchString(id) || !validFolder(str(session["cwd"]), folder) {
			return agent.Session{}
		}
		title := str(session["title"])
		if strings.TrimSpace(title) == "" {
			title = "本机对话"
		}
		var updated int64
		if t, err := time.Parse(time.RFC3339, str(session["updatedAt"])); err == nil {
			updated = t.UnixMilli()
		}
		return agent.Session{Target: agent.Target{Route: route}, NativeID: id, Title: clipped(title, 90), Updated: updated}
	})
}
func (p *peerProcess) openACP(id, folder string, h handler) (string, object, error) {
	params := object{"cwd": folder, "mcpServers": []object{}}
	method := "session/new"
	if id != "" {
		if !p.canLoad {
			return "", nil, errResume
		}
		method = "session/load"
		params["sessionId"] = id
	}
	// A new session's ID may only arrive after its first mode/model events.
	// Collect configuration events only and bind them to the returned ID.
	var pending []object
	result, err := p.call(method, params, func(method string, params object) error {
		if method == "session/update" && (id == "" || id == str(params["sessionId"])) {
			switch str(obj(params["update"])["sessionUpdate"]) {
			case "config_option_update", "current_mode_update", "current_model_update":
				if len(pending) >= 32 {
					return errProtocol
				}
				pending = append(pending, params)
			}
		}
		if h != nil {
			return h(method, params)
		}
		return nil
	})
	if err != nil {
		return "", nil, err
	}
	// A load may legitimately return an empty object. A missing, null or
	// non-object result cannot carry an authoritative session state.
	if result == nil {
		return "", nil, errProtocol
	}
	returned := str(result["sessionId"])
	if id == "" {
		id = returned
	}
	if (returned != "" && returned != id) || !validID.MatchString(id) {
		return "", nil, errResume
	}
	if len(pending) > 0 {
		initial := acpConfirmation{opening: true}
		for _, notification := range pending {
			if str(notification["sessionId"]) == id {
				if err := initial.add(obj(notification["update"])); err != nil {
					return "", nil, err
				}
			}
		}
		if err := initial.add(result); err != nil {
			return "", nil, err
		}
		// Preserve status and other response metadata used by resume checks.
		for field, value := range initial.state {
			result[field] = value
		}
	}
	return id, result, nil
}

func messageACP(method string, params object, id string) (string, string) {
	if method != "session/update" || str(params["sessionId"]) != id {
		return "", ""
	}
	update := obj(params["update"])
	role := str(update["sessionUpdate"])
	content := obj(update["content"])
	if str(content["type"]) != "text" || (role != "agent_message_chunk" && role != "user_message_chunk") {
		return "", ""
	}
	return role, str(content["text"])
}

func (p *peerProcess) readACP(item agent.Session, folder string) (agent.Session, error) {
	if err := p.checkACPFolder(item.NativeID, folder); err != nil {
		return item, err
	}
	replay := transcript{id: item.NativeID}
	_, state, err := p.openACP(item.NativeID, folder, replay.update)
	if err != nil {
		return item, err
	}
	if acpBusy(state) {
		return item, errConflict
	}
	choice := p.confirmedACPSelection(state, item.Target.Route)
	item.Target = choice.target(item.Target)
	item.Version = choice.checkpoint(replay.checkpoint())
	if p.stdout != nil {
		guard := acpResumeGuard{id: item.NativeID}
		if err := p.drainACP(func(method string, params object) error {
			if err := guard.update(method, params); err != nil {
				return err
			}
			if choice.model != "" && method == "session/update" && str(params["sessionId"]) == guard.id &&
				!choice.matchesUpdate(obj(params["update"]), item.Target.Route) {
				return errConflict
			}
			return nil
		}); err != nil {
			return item, err
		}
	}
	replay.history.store(&item, "AI")
	return item, nil
}

func (p *peerProcess) runACP(q agent.Request, emit func(agent.Progress)) (agent.Result, error) {
	var result agent.Result
	if agent.HasImages(q.Files) && !p.canImage {
		return result, errNoImage
	}
	if q.NativeID != "" {
		if q.NativeVersion == "" {
			return result, errResume
		}
		if !agent.ValidNativeCheckpoint(q.Target.Route, q.NativeVersion) {
			return result, errConflict
		}
		if err := p.checkACPFolder(q.NativeID, q.Folder); err != nil {
			return result, err
		}
	}
	if err := p.workspace.check(); err != nil {
		return result, err
	}
	replay := transcript{id: q.NativeID, checkpointOnly: true}
	id, state, err := p.openACP(q.NativeID, q.Folder, replay.update)
	if err != nil {
		return result, err
	}
	if acpBusy(state) {
		return result, errConflict
	}
	var choice acpSelection
	var previousTranscript string
	if q.NativeID != "" {
		previousTranscript = replay.checkpoint()
		choice = p.confirmedACPSelection(state, q.Target.Route)
		checkpoint := choice.checkpoint(previousTranscript)
		if q.NativeVersion != checkpoint || !choice.matches(q.Target) {
			return result, errConflict
		}
		p.resumeACP = &acpResumeGuard{id: id}
		defer func() { p.resumeACP = nil }()
	}
	state, err = p.readOnlyACP(id, state)
	if p.resumeACP != nil && p.resumeACP.conflicted {
		return result, errConflict
	}
	if err != nil {
		return result, err
	}
	var confirmed acpConfirmation
	if err := confirmed.add(state); err != nil {
		return result, err
	}
	model := choice.model
	if p.resumeACP != nil {
		if p.confirmedACPSelection(state, q.Target.Route) != choice {
			return result, errConflict
		}
	} else {
		model, state, err = p.selectACPState(id, state, q.Target)
		if err != nil {
			return result, err
		}
		choice = p.confirmedACPSelection(state, q.Target.Route)
	}
	result.NativeID = id
	result.Model = model
	effort := q.Target.Effort
	if effort == "" && acpModel(state) == model {
		effort = acpEffort(state, model)
	}
	verifyUpdate := func(method string, params object) error {
		if method != "session/update" || str(params["sessionId"]) != id {
			return nil
		}
		update := obj(params["update"])
		switch str(update["sessionUpdate"]) {
		case "config_option_update", "current_model_update", "current_mode_update":
		default:
			return nil
		}
		if unsafeACPMode(update) {
			return errors.New("原应用更改了只读权限，已停止本次回答")
		}
		if p.resumeACP != nil {
			if !choice.matchesUpdate(update, q.Target.Route) {
				return errConflict
			}
			return nil
		}
		if err := p.cursor.verify(update, false); err != nil {
			return err
		}
		var change acpConfirmation
		if err := change.add(update); err != nil {
			return err
		}
		if actual := acpModel(update); actual != "" && actual != model {
			if modelID.MatchString(actual) {
				result.Model = actual
			}
			return errRerouted
		}
		if reported := acpEffort(update, model); p.cursor == nil && effort != "" && reported != "" && reported != effort {
			return errModel
		}
		return nil
	}
	prompt := textPrompt(q)
	var answer strings.Builder
	blocks := []object{{"type": "text", "text": prompt}}
	for _, pic := range pictureBlocks(q.Files) {
		blocks = append(blocks, pic)
		prompt += imageMarker(pic)
	}
	params := object{"sessionId": id, "prompt": blocks}
	if err := p.workspace.check(); err != nil {
		return agent.Result{}, err
	}
	if p.checkBilling != nil {
		if err := p.checkBilling(); err != nil {
			return agent.Result{}, err
		}
	}
	if p.relay != nil {
		p.relay.allow()
	} else if err := p.confirmIdentity(q.Target.AccountID); err != nil {
		return agent.Result{}, err
	}
	var beforeWrite func() error
	if p.checkBilling != nil || p.stdout != nil {
		beforeWrite = func() error {
			if err := p.drainACP(func(method string, params object) error {
				if err := p.resumeACP.update(method, params); err != nil {
					return err
				}
				return verifyUpdate(method, params)
			}); err != nil {
				result = agent.Result{}
				return err
			}
			return nil
		}
	}
	rejectedUpdate := false
	handle := func(method string, params object) error {
		if err := verifyUpdate(method, params); err != nil {
			rejectedUpdate = true
			return err
		}
		if method == "session/update" && str(params["sessionId"]) == id {
			update := obj(params["update"])
			if str(update["sessionUpdate"]) == "agent_message_chunk" {
				if block := obj(update["content"]); block["type"] == "image" {
					answer.WriteString(imageMarker(block))
					return emitPicture(emit, str(block["mimeType"]), str(block["data"]))
				}
			}
		}
		role, text := messageACP(method, params, id)
		if role == "agent_message_chunk" && text != "" {
			answer.WriteString(text)
			emit(agent.Progress{Delta: text})
		}
		return nil
	}
	out, err := p.callChecked("session/prompt", params, handle, beforeWrite)
	if err == errReturnedImage || rejectedUpdate {
		// Only a rejection after session/prompt was written can leave a
		// pending receipt. Keep it without displaying or replying to events.
		p.readFinalUsage(func(msg object) bool {
			if msg["method"] != nil || msg["id"] != float64(p.seq) {
				return true
			}
			reply := obj(msg["result"])
			if msg["error"] == nil && reply != nil && (reply["sessionId"] == nil || reply["sessionId"] == id) {
				recordACPUsage(&result, q.Target.Route, reply)
			}
			return false
		})
	}
	if err != nil {
		return result, err
	}
	recordACPUsage(&result, q.Target.Route, out)
	switch str(out["stopReason"]) {
	case "end_turn", "stop_sequence":
		result.NativeVersion = choice.checkpoint(advance(advance(previousTranscript, "user_message_chunk", prompt), "agent_message_chunk", answer.String()))
		if q.NativeID == "" && result.NativeVersion == "" {
			result.NativeID = ""
		}
		return result, nil
	case "max_tokens", "max_turn_requests":
		return result, errors.New("原应用已达到生成上限，内容可能不完整")
	case "cancelled":
		return result, errors.New("原应用已停止本次回答")
	case "refusal":
		return result, errors.New("原应用拒绝了本次请求")
	default:
		return result, errProtocol
	}
}
