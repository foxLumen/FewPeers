package agents

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"

	"fewpeers/internal/agent"
)

func (p *peerProcess) initCodex() error {
	_, err := p.call("initialize", object{"clientInfo": nativeClientInfo(), "capabilities": object{"experimentalApi": true}}, nil)
	if err != nil {
		return err
	}
	if err = p.send(object{"jsonrpc": "2.0", "method": "initialized"}); err != nil {
		return err
	}
	if p.relay != nil {
		return nil
	}
	p.login, err = p.codexLogin()
	return err
}

func (p *peerProcess) codexLogin() (loginIdentity, error) {
	account, err := p.call("account/read", object{"refreshToken": false}, nil)
	if err != nil {
		return loginIdentity{}, err
	}
	profile := obj(account["account"])
	if str(profile["type"]) != "chatgpt" {
		return loginIdentity{}, errAuth
	}
	return identify("codex", str(account["userId"]), str(obj(account["workspaceRouting"])["chatgptAccountId"]), str(profile["email"])), nil
}

func (p *peerProcess) listCodex(folder string) ([]agent.Session, bool, error) {
	return p.historyPages("thread/list", "data", object{"cwd": folder, "currentAccountOnly": true, "modelProviders": []string{"openai"}, "sourceKinds": []string{"cli", "vscode", "appServer", "exec"}, "limit": 80, "archived": false, "sortKey": "updated_at"}, func(thread object) agent.Session {
		id := str(thread["id"])
		if !validID.MatchString(id) || !validFolder(str(thread["cwd"]), folder) || str(thread["modelProvider"]) != "openai" {
			return agent.Session{}
		}
		title := str(thread["name"])
		if title == "" {
			title = str(thread["preview"])
		}
		if strings.TrimSpace(title) == "" {
			title = "Codex 会话"
		}
		return agent.Session{Target: agent.Target{Route: "codex"}, NativeID: id, Title: clipped(title, 90), Updated: number(thread["updatedAt"]) * 1000}
	})
}

func codexCheckpoint(turns []any) string {
	var id string
	for _, value := range turns {
		turn := obj(value)
		id = str(turn["id"])
		view := str(turn["itemsView"])
		if !validID.MatchString(id) || arr(turn["items"]) == nil || view != "" && view != "full" {
			return ""
		}
	}
	if id == "" {
		return ""
	}
	// Hash ordered turns with their full protocol payload, including items
	// such as tool results and images that the text preview does not show.
	raw, err := json.Marshal(turns)
	if err != nil {
		return ""
	}
	return agent.NativeCheckpoint(id, sha256.Sum256(raw))
}

func verifyCodex(thread object, id, folder, version, provider string) (string, error) {
	if !validID.MatchString(str(thread["id"])) || (id != "" && id != str(thread["id"])) || !validFolder(str(thread["cwd"]), folder) {
		return "", errResume
	}
	if str(thread["modelProvider"]) != provider {
		return "", errProvider
	}
	state := str(obj(thread["status"])["type"])
	if state == "active" || state == "systemError" {
		return "", errConflict
	}
	turns := arr(thread["turns"])
	if n := len(turns); n > 0 && str(obj(turns[n-1])["status"]) == "inProgress" {
		return "", errConflict
	}
	current := codexCheckpoint(turns)
	if version != "" && !agent.MatchStoredCheckpoint("codex", version, current) {
		return "", errConflict
	}
	return current, nil
}

func (p *peerProcess) readCodex(item agent.Session, folder string) (agent.Session, error) {
	result, err := p.call("thread/read", object{"threadId": item.NativeID, "includeTurns": true}, nil)
	if err != nil {
		return item, err
	}
	th := obj(result["thread"])
	version, err := verifyCodex(th, item.NativeID, folder, item.Version, "openai")
	if err != nil {
		return item, err
	}
	if model := str(th["model"]); model != "" {
		if !modelID.MatchString(model) {
			return item, errModel
		}
		if item.Target.Model != "" && item.Target.Model != model {
			return item, errConflict
		}
		item.Target.Model = model
	}
	item.Version = version
	var history visibleHistory
	for _, raw := range arr(th["turns"]) {
		turn := obj(raw)
		p.codexHistory(&history, item.NativeID, str(turn["id"]), arr(turn["items"]))
	}
	history.store(&item, "Codex")
	if item.Preview == "" && len(arr(th["turns"])) == 0 {
		fallback := strings.TrimSpace(str(th["preview"]))
		item.Preview = preview(fallback)
		item.Truncated = item.Preview != fallback
	}
	return item, nil
}

// While resuming, a login recheck can consume notifications as well. Accept
// replays of the verified history, never progress from another turn.
func guardCodexResume(id string, turns []any) handler {
	known := make(map[string]object, len(turns))
	for _, turn := range turns {
		known[str(obj(turn)["id"])] = obj(turn)
	}
	return func(method string, params object) error {
		if str(params["threadId"]) != id {
			return nil
		}
		switch method {
		case "thread/status/changed":
			if state := str(obj(params["status"])["type"]); state == "active" || state == "systemError" {
				return errConflict
			}
		case "turn/started":
			return errConflict
		case "turn/completed":
			turn := obj(params["turn"])
			prior := known[str(turn["id"])]
			// Completion notices may omit the items. If supplied, they must
			// agree with the history we verified, even for a known turn ID.
			if prior == nil || str(turn["status"]) != str(prior["status"]) ||
				len(arr(turn["items"])) > 0 && !reflect.DeepEqual(turn["items"], prior["items"]) {
				return errConflict
			}
		}
		if turn := str(params["turnId"]); (turn != "" || strings.HasPrefix(method, "item/")) && known[turn] == nil {
			return errConflict
		}
		return nil
	}
}

func (p *peerProcess) runCodex(q agent.Request, emit func(agent.Progress)) (result agent.Result, runErr error) {
	var models []agent.ModelInfo
	withImage := agent.HasImages(q.Files)
	method := "thread/start"
	provider, folder := "openai", q.Folder
	isolated := q.NativeID == "" && (q.Permission != "" || q.Review || q.Parallel || q.Target.Executor != "" || agent.HasReferences(q.Files))
	if q.NativeID != "" {
		if !canResumeNative(q) {
			return result, errResume
		}
		if !agent.ValidNativeCheckpoint("codex", q.NativeVersion) {
			return result, errConflict
		}
	}
	if q.Target.Executor != "" {
		provider = "fewpeers-" + q.Target.Route
		folder = p.cmd.Dir
	} else if q.Target.Model != "" || withImage {
		var err error
		models, err = p.codexModels()
		if err != nil {
			return result, err
		}
		if withImage && q.Target.Model != "" {
			if err := codexImageInput(models, q.Target.Model); err != nil {
				return result, err
			}
		}
		if q.Target.Model != "" && !slices.ContainsFunc(models, func(model agent.ModelInfo) bool {
			return model.ID == q.Target.Model && (q.Target.Effort == "" || slices.Contains(model.Efforts, q.Target.Effort)) &&
				(q.Target.ServiceTier == "" || model.FastTier == q.Target.ServiceTier)
		}) {
			return result, errModel
		}
	}
	config := object{"web_search": "disabled", "features.shell_tool": false, "features.plugins": false, "features.hooks": false, "features.apps": false, "mcp_servers": object{}}
	params := object{"cwd": folder, "modelProvider": provider, "approvalPolicy": "never", "approvalsReviewer": "user", "sandbox": "read-only", "config": config}
	if isolated {
		isolateCodex(params, q)
		defer func() { result.NativeID = ""; result.NativeVersion = "" }()
	}
	if q.Target.Model != "" {
		params["model"] = q.Target.Model
	}
	if q.NativeID == "" {
		params["allowProviderModelFallback"] = false
	}
	if q.Target.Effort != "" {
		config["model_reasoning_effort"] = q.Target.Effort
	}
	if q.Target.ServiceTier != "" {
		params["serviceTier"] = q.Target.ServiceTier
	}
	var previousVersion, previousModel string
	var beforeWrite func() error
	if q.NativeID != "" {
		// A different app may have advanced the thread since we last saw it.
		read, err := p.call("thread/read", object{"threadId": q.NativeID, "includeTurns": true}, nil)
		if err != nil {
			return result, err
		}
		if previousVersion, err = verifyCodex(obj(read["thread"]), q.NativeID, folder, q.NativeVersion, provider); err != nil {
			return result, err
		}
		previousModel = str(obj(read["thread"])["model"])
		if previousModel != "" && q.Target.Model != "" && previousModel != q.Target.Model {
			return result, errConflict
		}
		p.resumeCodex = guardCodexResume(q.NativeID, arr(obj(read["thread"])["turns"]))
		defer func() { p.resumeCodex = nil }()
		beforeWrite = func() error {
			if p.stdout != nil || p.cmd != nil {
				if err := p.drainACP(nil); err != nil {
					result = agent.Result{}
					return err
				}
			}
			p.resumeCodex = nil
			return nil
		}
		method = "thread/resume"
		params["threadId"] = q.NativeID
	}
	opened, err := p.call(method, params, nil)
	if err != nil {
		return result, err
	}
	thread := obj(opened["thread"])
	if _, err = verifyCodex(thread, q.NativeID, folder, previousVersion, provider); err != nil {
		return result, err
	}
	if str(opened["modelProvider"]) != provider {
		return result, errProvider
	}
	// The host can override requested settings. Require the actual policy
	// returned by both thread/start and thread/resume before sending content.
	sandbox := obj(opened["sandbox"])
	if str(opened["approvalPolicy"]) != "never" || str(sandbox["type"]) != "readOnly" || sandbox["networkAccess"] != false {
		return result, errors.New("Codex 没有确认只读沙箱设置，已停止发送。请检查原应用的权限配置")
	}
	if isolated && (opened["isolatedDynamicTools"] != true || thread["ephemeral"] != true) {
		return result, errCodexIsolation
	}
	if q.Target.Effort != "" && str(opened["reasoningEffort"]) != q.Target.Effort ||
		q.Target.ServiceTier != "" && str(opened["serviceTier"]) != q.Target.ServiceTier {
		return result, errModel
	}
	result.NativeID = str(thread["id"])
	result.Model = str(opened["model"])
	if !modelID.MatchString(result.Model) || q.Target.Model != "" && q.Target.Model != result.Model {
		return result, errModel
	}
	if previousModel != "" && result.Model != previousModel {
		return result, errConflict
	}
	// The resumed or configured model may differ from the catalog default.
	// Check the effective model before constructing or writing any image.
	if withImage {
		if err := codexImageInput(models, result.Model); err != nil {
			return agent.Result{}, err
		}
	}
	if p.relay != nil {
		p.relay.allow()
	} else if err := p.confirmIdentity(q.Target.AccountID); err != nil {
		return agent.Result{}, err
	}
	input := []object{{"type": "text", "text": textPrompt(q), "text_elements": []string{}}}
	for _, file := range q.Files {
		if file.Kind == "image" {
			input = append(input, object{"type": "image", "url": file.Image})
		}
	}
	start := object{"threadId": result.NativeID, "input": input}
	if q.Target.Model != "" {
		start["model"] = q.Target.Model
	}
	if q.Target.Effort != "" {
		start["effort"] = q.Target.Effort
	}
	start["serviceTierForTurn"] = "default"
	if q.Target.ServiceTier != "" {
		start["serviceTierForTurn"] = q.Target.ServiceTier
	}
	seen := map[string]bool{}
	holdDelta := map[string]bool{}
	calls := map[string]bool{}
	pictures := map[string]bool{}
	var deferred []string
	var meter codexMeter
	defer meter.finish(&result)
	done := false
	var turnID string
	thisTurn := func(params object) bool {
		tid := str(params["turnId"])
		if tid == "" {
			tid = str(obj(params["turn"])["id"])
		}
		return tid != "" && tid == turnID && str(params["threadId"]) == result.NativeID
	}
	onEvent := func(method string, params object) error {
		if done || !thisTurn(params) {
			return nil
		}
		switch method {
		case "item/started":
			// The delta itself has no phase. Only withhold explicitly
			// classified streams, scoped to this exact native item.
			item := obj(params["item"])
			if id := str(item["id"]); id != "" && item["type"] == "agentMessage" {
				if codexHidden(item) {
					// Suppress both the stream and its completion replay.
					holdDelta[id], seen[id] = true, true
				} else if item["phase"] == "commentary" {
					holdDelta[id] = true
				}
			}
		case "item/agentMessage/delta":
			id, delta := str(params["itemId"]), str(params["delta"])
			if !holdDelta[id] && delta != "" {
				seen[id] = true
				emit(agent.Progress{Delta: delta})
			}
		case "item/completed":
			item := obj(params["item"])
			if item["type"] == "imageGeneration" && item["status"] == "completed" {
				id := str(item["id"])
				if id == "" {
					return errReturnedImage
				}
				if pictures[id] {
					return nil
				}
				if len(pictures) >= 4 {
					return errReturnedImage
				}
				pictures[id] = true
				if data := str(item["result"]); data != "" {
					return emitPicture(emit, "", data)
				}
				// Do not open a path reported by a model or app. Resolve the precise
				// generated item from this thread after the turn has settled.
				deferred = append(deferred, id)
			}
			if id := str(item["id"]); item["type"] == "agentMessage" && !seen[id] {
				if id != "" {
					seen[id] = true
				}
				text := codexVisibleText(item)
				phase := str(item["phase"])
				if phase == "commentary" || (phase == "" && holdDelta[id]) {
					if step := publicStep(text); step != "" {
						emit(agent.Progress{Action: step})
					}
				} else if text != "" {
					emit(agent.Progress{Delta: text})
				}
			}
		case "thread/tokenUsage/updated", "rawResponse/completed":
			meter.observe(method, params)
		case "model/rerouted":
			if model := str(params["toModel"]); modelID.MatchString(model) {
				result.Model = model
			}
			return errRerouted
		case "turn/completed":
			turn := obj(params["turn"])
			switch str(turn["status"]) {
			case "completed":
				done = true
			case "interrupted":
				return errors.New("Codex 已中断本次回答")
			default:
				return remoteError(turn["error"])
			}
		case "error":
			if params["willRetry"] != true {
				return remoteError(params["error"])
			}
		}
		return nil
	}
	type notification struct {
		method string
		params object
	}
	var early []notification
	buffered := 0
	started, err := p.callChecked("turn/start", start, func(method string, params object) error {
		if str(params["threadId"]) != result.NativeID {
			return nil
		}
		raw, _ := json.Marshal(params)
		buffered += len(raw)
		if buffered > 14<<20 || len(early) >= 256 {
			return errProtocol
		}
		early = append(early, notification{method, params})
		return nil
	}, beforeWrite)
	if err != nil {
		return result, err
	}
	turnID = str(obj(started["turn"])["id"])
	if !validID.MatchString(turnID) {
		return result, errProtocol
	}
	// An invalid image or a reroute may arrive before turn/start returns.
	// Account for the unconsumed queue before reading any further frames.
	defer func() {
		if done || runErr != errReturnedImage && runErr != errRerouted {
			return
		}
		observe := func(method string, params object) bool {
			if !thisTurn(params) {
				return true
			}
			meter.observe(method, params)
			return method != "turn/completed"
		}
		for _, msg := range early {
			if !observe(msg.method, msg.params) {
				return
			}
		}
		p.readFinalUsage(func(msg object) bool {
			return msg["id"] != nil || observe(str(msg["method"]), obj(msg["params"]))
		})
	}()
	for len(early) > 0 {
		msg := early[0]
		early = early[1:]
		if err := onEvent(msg.method, msg.params); err != nil {
			return result, err
		}
	}
	early = nil
	for !done {
		msg, err := p.next()
		if err != nil {
			return result, err
		}
		if isolated && str(msg["method"]) == "item/tool/call" {
			if err := p.codexTool(msg, q, result.NativeID, turnID, calls, emit); err != nil {
				return result, err
			}
			continue
		}
		if err = p.handle(msg, onEvent); err != nil {
			return result, err
		}
	}
	for _, id := range deferred {
		response, err := p.call("thread/images/read", object{"threadId": result.NativeID, "turnId": turnID, "itemId": id, "index": 0}, nil)
		if err != nil {
			return result, errReturnedImage
		}
		data := str(response["result"])
		if data == "" {
			data = str(response["url"])
		}
		if err := emitPicture(emit, "", data); err != nil {
			return result, err
		}
	}
	if !isolated {
		// Save a new revision only when the API confirms the whole transcript.
		result.NativeVersion = agent.UnverifiedNativeCheckpoint
		saved, err := p.call("thread/read", object{"threadId": result.NativeID, "includeTurns": true}, nil)
		if err == nil {
			thread := obj(saved["thread"])
			if version, err := verifyCodex(thread, result.NativeID, folder, "", provider); err == nil && agent.NativeCheckpointID(version) == turnID {
				turns := arr(thread["turns"])
				if last := len(turns) - 1; str(obj(turns[last])["status"]) == "completed" &&
					(previousVersion == "" || previousVersion == codexCheckpoint(turns[:last])) {
					result.NativeVersion = version
				}
			}
		}
	}
	return result, nil
}
