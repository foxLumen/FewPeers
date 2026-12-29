// These two offline executables answer only the CLI/ACP requests used by the
// consent test. They contain no client SDK, credentials or network transport.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

type object = map[string]any

const cursorModel = "cursor-fixture-4.7"
const grokModel = "grok-fixture-4"
const cursorChoice = cursorModel + "[context=256k,reasoning_effort=low,fast=true]"
const cursorArgs = "acp --mode ask --sandbox enabled"
const grokArgs = "--no-auto-update --permission-mode plan --no-memory --no-subagents --disable-web-search --tools Read agent --no-leader"

func require(ok bool, message string) {
	if !ok {
		panic(message)
	}
}

func emit(out *json.Encoder, message object) {
	require(out.Encode(message) == nil, "cannot write fixture reply")
}

func option(id, category, current string, values ...string) object {
	choices := make([]object, 0, len(values))
	for _, value := range values {
		choices = append(choices, object{"value": value, "name": value})
	}
	return object{"type": "select", "id": id, "category": category, "currentValue": current, "options": choices}
}

func cursorOptions(level, fast string) []object {
	return []object{
		option("context", "model_config", "256k", "256k", "500k"),
		option("reasoning_effort", "thought_level", level, "low", "high"),
		option("fast", "model_config", fast, "false", "true"),
	}
}

func grokModels(level string) object {
	return object{"currentModelId": grokModel, "availableModels": []object{{
		"modelId": grokModel, "name": "Grok 4（测试）",
		"_meta": object{"supportsReasoningEffort": true, "reasoningEffort": level, "reasoningEfforts": []object{
			{"id": "low"}, {"id": "high", "default": true},
		}},
	}, {"modelId": "grok-fixture-basic", "name": "Grok Basic（测试）"}}}
}

func waitForRelease(profile string) {
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(filepath.Join(profile, "release")); err == nil {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	panic("fixture stream was not released")
}

func main() {
	name, home := filepath.Base(os.Args[0]), os.Getenv("HOME")
	require(name == "cursor-agent" || name == "grok", "unknown fixture binary")
	require(filepath.IsAbs(home) && strings.HasPrefix(filepath.Base(home), "fp-client-consent-"), "unexpected test HOME")
	cursor := name == "cursor-agent"
	profile, email, route := filepath.Join(home, ".grok"), "grok@example.invalid", "grok"
	if cursor {
		profile, email, route = filepath.Join(home, ".cursor"), "cursor@example.invalid", "cursor"
	}
	marker, err := os.ReadFile(filepath.Join(profile, "fixture"))
	require(err == nil && string(marker) == "offline-consent-test", "fixture profile missing")
	cwd, err := os.Getwd()
	require(err == nil && (cwd == home || strings.HasPrefix(cwd, home+"/")), "unexpected fixture cwd")
	args := os.Args[1:]
	command := strings.Join(args, " ")
	trace := func(kind string, extra object) {
		event := object{"kind": kind, "route": route, "args": args, "cwd": cwd}
		for key, value := range extra {
			event[key] = value
		}
		log, err := os.OpenFile(filepath.Join(profile, "trace.jsonl"), os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0600)
		require(err == nil, "cannot open fixture trace")
		defer log.Close()
		emit(json.NewEncoder(log), event)
	}
	out := json.NewEncoder(os.Stdout)
	switch command {
	case "status --format json", "--no-auto-update whoami --format json":
		require(cursor == strings.HasPrefix(command, "status"), "unexpected login command")
		user := object{"email": email}
		if !cursor {
			user["userId"] = json.Number("9007199254740993")
		}
		trace("login", object{"email": email})
		emit(out, object{"status": "authenticated", "authMethod": "oauth", "isAuthenticated": true,
			"hasAccessToken": true, "hasRefreshToken": true, "userInfo": user})
		return
	case "about --format json":
		require(cursor, "unexpected billing command")
		trace("billing", object{"email": email, "plan": "fixture-pro"})
		emit(out, object{"cliVersion": "2026.12.15", "userEmail": email, "subscriptionTier": "fixture-pro"})
		return
	case "--no-auto-update usage --json":
		require(!cursor, "unexpected usage command")
		used := 15.5
		if _, err := os.Stat(filepath.Join(profile, "exhausted")); err == nil {
			used = 100
		}
		trace("billing", object{"used": used, "plan": "fixture-premium"})
		emit(out, object{"status": "ok", "period": "weekly", "plan": "fixture-premium", "usedPercent": used,
			"payAsYouGo": object{"mode": "unlimited", "usedCents": 0}})
		return
	}

	var selected bool
	if cursor {
		selected = command == "--trust "+cursorArgs+" --model "+cursorChoice
		require(selected || command == cursorArgs, "unexpected Cursor ACP arguments")
		require(selected == (os.Getenv("CURSOR_DATA_DIR") != ""), "unexpected Cursor trust profile")
	} else {
		selected = command == grokArgs+" --model "+grokModel+" --reasoning-effort low stdio"
		require(selected || command == grokArgs+" stdio", "unexpected Grok ACP arguments")
	}
	trace("acp-start", object{"selected": selected})
	id, opened := route+"-fixture-session", false
	in := json.NewDecoder(os.Stdin)
	for {
		var request object
		if err := in.Decode(&request); err != nil {
			require(errors.Is(err, io.EOF), "invalid fixture request")
			return
		}
		params, _ := request["params"].(object)
		reply := func(result object) {
			emit(out, object{"jsonrpc": "2.0", "id": request["id"], "result": result})
		}
		switch request["method"] {
		case "initialize":
			require(params["protocolVersion"] == float64(1), "unexpected ACP version")
			result := object{"protocolVersion": 1, "agentCapabilities": object{}}
			if cursor {
				caps, _ := params["clientCapabilities"].(object)
				meta, _ := caps["_meta"].(object)
				require(meta["parameterizedModelPicker"] == true, "Cursor model options capability missing")
			} else {
				result["_meta"] = object{"modelState": grokModels("high")}
			}
			reply(result)
		case "cursor/list_available_models":
			require(cursor && !selected, "model discovery launched a trusted Cursor process")
			trace("catalog", nil)
			reply(object{"models": []object{
				{"value": "default", "name": "Auto"},
				{"value": cursorModel, "name": "Cursor 4.7（测试）", "configOptions": cursorOptions("high", "false")},
			}})
		case "session/new":
			servers, _ := params["mcpServers"].([]any)
			require(selected && !opened && cwd == filepath.Join(home, "项目") && params["cwd"] == cwd && len(servers) == 0, "unexpected session scope")
			require(errors.Is(os.WriteFile(filepath.Join(cwd, "protected.txt"), []byte("changed"), 0600), os.ErrPermission), "workspace write was allowed")
			opened = true
			if cursor {
				scratch := os.Getenv("CURSOR_DATA_DIR")
				require(strings.HasPrefix(scratch, home+"/fewpeers-acp-") && scratch == os.Getenv("TMPDIR"), "trust profile is not temporary")
				require(errors.Is(os.WriteFile(filepath.Join(profile, "projects", ".workspace-trusted"), nil, 0600), os.ErrPermission), "persistent trust was allowed")
				require(os.WriteFile(filepath.Join(scratch, "fixture-trust"), nil, 0600) == nil, "could not simulate temporary trust")
				trace("session", object{"mode": "ask", "scratch": scratch, "workspaceWriteDenied": true})
				options := append(cursorOptions("low", "true"), option("mode", "mode", "ask", "ask"))
				reply(object{"sessionId": id, "models": object{"currentModelId": cursorModel}, "configOptions": options})
			} else {
				trace("session", object{"mode": "plan", "workspaceWriteDenied": true})
				reply(object{"sessionId": id, "models": grokModels("low"), "modes": object{"currentModeId": "plan"}})
			}
		case "session/prompt":
			blocks, _ := params["prompt"].([]any)
			require(opened && params["sessionId"] == id && len(blocks) == 1, "unexpected prompt frame")
			block, _ := blocks[0].(object)
			require(block["type"] == "text", "unexpected prompt type")
			trace("prompt", object{"text": block["text"]})
			for _, text := range []string{"分段", "回答已完成"} {
				emit(out, object{"jsonrpc": "2.0", "method": "session/update", "params": object{"sessionId": id, "update": object{
					"sessionUpdate": "agent_message_chunk", "content": object{"type": "text", "text": text},
				}}})
				if text == "分段" {
					waitForRelease(profile)
				}
			}
			reply(object{"stopReason": "end_turn"})
		default:
			trace("unexpected", object{"method": request["method"]})
			panic(fmt.Sprintf("unexpected ACP request (trusted: %t)", slices.Contains(args, "--trust")))
		}
	}
}
