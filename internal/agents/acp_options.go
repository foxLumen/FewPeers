package agents

import "fewpeers/internal/agent"

// ACP configuration may arrive in several notifications followed by a
// partial response. One reported field must never hide a conflicting value
// in another representation, or discard evidence about a different field.
type acpConfirmation struct {
	state                         object
	opening                       bool
	model, mode, effort, thinking string
}

func confirmValue(current *string, value any, conflict error) error {
	text := str(value)
	if text == "" || (*current != "" && *current != text) {
		return conflict
	}
	*current = text
	return nil
}

func (ack *acpConfirmation) add(frame object) error {
	if ack.state == nil {
		ack.state = object{}
	}
	if !ack.opening && unsafeACPMode(frame) {
		return errAccess
	}
	// Some ACP clients return a combined model ID in legacy metadata and a
	// separate, explicit model and effort in the same configOptions frame.
	base := str(acpOption(frame, "model")["currentValue"])
	level := str(acpOption(frame, "thought_level")["currentValue"])
	for _, source := range []object{frame, obj(frame["models"]), obj(frame["modes"])} {
		if value, ok := source["currentModelId"]; ok {
			if base != "" && level != "" && str(value) == base+"-"+level {
				value = base
			}
			if err := confirmValue(&ack.model, value, errModel); err != nil {
				return err
			}
		}
		if value, ok := source["currentModeId"]; ok {
			if err := confirmValue(&ack.mode, value, errAccess); err != nil {
				return err
			}
		}
	}
	for _, raw := range arr(frame["configOptions"]) {
		option := obj(raw)
		for _, key := range []string{str(option["category"]), str(option["id"])} {
			switch key {
			case "mode":
				if (!ack.opening && !readOnlyMode(str(option["currentValue"]))) || confirmValue(&ack.mode, option["currentValue"], errAccess) != nil {
					return errAccess
				}
			case "model":
				if err := confirmValue(&ack.model, option["currentValue"], errModel); err != nil {
					return err
				}
			case "thought_level":
				// Cursor reports both a thinking toggle and a graded effort using
				// the same category. Validate each independently, including conflicts.
				if option["id"] == "thinking" && (option["currentValue"] == "true" || option["currentValue"] == "false") {
					if err := confirmValue(&ack.thinking, option["currentValue"], errModel); err != nil {
						return err
					}
					continue
				}
				if err := confirmValue(&ack.effort, option["currentValue"], errModel); err != nil {
					return err
				}
			}
		}
	}
	if level := acpEffort(object{"models": frame["models"]}, ack.model); level != "" {
		if err := confirmValue(&ack.effort, level, errModel); err != nil {
			return err
		}
	}
	// Keep only one copy of each option even if the peer publishes many
	// snapshots. The response is authoritative for available choices.
	mergeACPOptions(ack.state, frame)
	return nil
}

func mergeACPOptions(dest, extra object) {
	for _, field := range []string{"currentModeId", "currentModelId", "modes", "models"} {
		if value, ok := extra[field]; ok {
			dest[field] = value
		}
	}
	items := arr(dest["configOptions"])
	for _, raw := range arr(extra["configOptions"]) {
		option := obj(raw)
		key := str(option["id"])
		if key == "" {
			key = str(option["category"])
		}
		idx := -1
		for i, old := range items {
			if str(obj(old)["id"]) == key || str(obj(old)["category"]) == key {
				idx = i
				break
			}
		}
		if idx < 0 {
			items = append(items, option)
		} else {
			items[idx] = option
		}
	}
	if len(items) > 0 {
		dest["configOptions"] = items
	}
}

func (p *peerProcess) changeACP(id, method string, params, previous object) (object, error) {
	params["sessionId"] = id
	var ack acpConfirmation
	// Antigravity may deliver a pending snapshot of the previous setting
	// before acknowledging a requested transition. Accept this one direction
	// only, never an unexpected third value or a change away from the new one.
	add := func(frame object) error {
		old, next := str(previous["currentValue"]), str(params["value"])
		if old != "" && next != "" && old != next {
			switch str(previous["id"]) {
			case "thought_level":
				if ack.effort == old && acpEffort(frame, ack.model) == next {
					ack.effort = ""
				}
			case "model":
				if ack.model == old && acpModel(frame) == next {
					ack.model, ack.effort = "", ""
				}
			}
		}
		return ack.add(frame)
	}
	result, err := p.call(method, params, func(method string, params object) error {
		if err := p.resumeACP.update(method, params); err != nil {
			return err
		}
		if method == "session/update" && str(params["sessionId"]) == id {
			switch candidate := obj(params["update"]); str(candidate["sessionUpdate"]) {
			case "config_option_update", "current_model_update", "current_mode_update":
				return add(candidate)
			}
		}
		return nil
	})
	if p.resumeACP != nil && p.resumeACP.id == id && (err == errConflict || acpBusy(result)) {
		return nil, p.resumeACP.reject()
	}
	if err != nil {
		return nil, err
	}
	if err := add(result); err != nil {
		return nil, err
	}
	return ack.state, nil
}

func acpOption(state object, category string) object {
	for _, raw := range arr(state["configOptions"]) {
		option := obj(raw)
		if str(option["category"]) == category || str(option["id"]) == category {
			return option
		}
	}
	return nil
}

func acpModel(state object) string {
	if model := acpOption(state, "model"); model != nil {
		return str(model["currentValue"])
	}
	if model := str(obj(state["models"])["currentModelId"]); model != "" {
		return model
	}
	return str(state["currentModelId"])
}

func acpEffort(state object, model string) string {
	if effort := acpOption(state, "thought_level"); effort != nil {
		return str(effort["currentValue"])
	}
	for _, raw := range arr(obj(state["models"])["availableModels"]) {
		if item := obj(raw); str(item["modelId"]) == model {
			return str(obj(item["_meta"])["reasoningEffort"])
		}
	}
	return ""
}

func (p *peerProcess) setACPOption(id string, option object, value string) (object, error) {
	configID := str(option["id"])
	if configID == "" {
		return nil, errModel
	}
	return p.changeACP(id, "session/set_config_option", object{"configId": configID, "value": value}, option)
}

func (p *peerProcess) selectACP(id string, state object, target agent.Target) (string, error) {
	model, _, err := p.selectACPState(id, state, target)
	return model, err
}

func (p *peerProcess) selectACPState(id string, state object, target agent.Target) (string, object, error) {
	if unsafeACPMode(state) {
		return "", nil, errAccess
	}
	if target.Route == "cursor" {
		if p.cursor != nil {
			if err := p.cursor.verify(state, true); err != nil {
				return "", nil, err
			}
			return p.cursor.id, state, nil
		}
		target = target.WireChoice()
	}
	// Antigravity can advertise one literal ID per effort or expose the
	// effort separately. Only collapse the choice if ACP itself lists it.
	if target.Route == "antigravity" && target.Effort != "" && acpOption(state, "thought_level") == nil {
		literal := target.Model + "-" + target.Effort
		for _, raw := range arr(acpOption(state, "model")["options"]) {
			if str(obj(raw)["value"]) == literal {
				target.Model, target.Effort = literal, ""
				break
			}
		}
	}
	current := acpModel(state)
	if target.Model != "" && current != target.Model {
		var err error
		if config := acpOption(state, "model"); config != nil {
			state, err = p.setACPOption(id, config, target.Model)
		} else {
			state, err = p.changeACP(id, "session/set_model", object{"modelId": target.Model}, nil)
		}
		if unsafeACPMode(state) {
			return "", nil, errAccess
		}
		current = acpModel(state)
		if err != nil || current != target.Model {
			return "", nil, errModel
		}
	}
	if !modelID.MatchString(current) {
		return "", nil, errModel
	}
	if target.Effort != "" && acpEffort(state, current) != target.Effort {
		option := acpOption(state, "thought_level")
		if option == nil && target.Route == "grok" && acpEffort(state, current) == "" && str(p.modelState["currentModelId"]) == current &&
			acpEffort(object{"models": p.modelState}, current) == target.Effort {
			return current, state, nil
		}
		updated, err := p.setACPOption(id, option, target.Effort)
		if unsafeACPMode(updated) {
			return "", nil, errAccess
		}
		if err != nil || acpModel(updated) != current || acpEffort(updated, current) != target.Effort {
			return "", nil, errModel
		}
		state = updated
	}
	return current, state, nil
}
