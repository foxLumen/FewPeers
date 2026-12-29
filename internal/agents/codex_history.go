package agents

import (
	"slices"
	"strings"
)

// The native reader may defer image bytes. Address only the item in the
// already verified thread, never a supplied local path, URI or file ID.
func (p *peerProcess) codexHistoryImage(thread, turn, item string, index int, data string) historyImage {
	if data != "" || !validID.MatchString(turn) || !validID.MatchString(item) {
		return historyImage{data: data}
	}
	return historyImage{read: func() string {
		result, err := p.call("thread/images/read", object{"threadId": thread, "turnId": turn, "itemId": item, "index": index}, nil)
		if err != nil {
			return ""
		}
		if data := str(result["result"]); data != "" {
			return data
		}
		return str(result["url"])
	}}
}

func codexHidden(part object) bool {
	display := obj(obj(part["moderation"])["display"])
	return display["mode"] == "hide" || display["mode"] == "block"
}

func codexVisibleText(part object) string {
	if codexHidden(part) {
		return ""
	}
	return str(part["text"])
}

func (p *peerProcess) codexHistory(h *visibleHistory, thread, turn string, items []any) {
	// A single native turn can include another user message. Only fold a
	// partial answer when the same question has an explicit final answer.
	for len(items) > 0 {
		end := 1
		for end < len(items) && obj(items[end])["type"] != "userMessage" {
			end++
		}
		group := items[:end]
		items = items[end:]
		final := slices.ContainsFunc(group, func(raw any) bool {
			part := obj(raw)
			return part["type"] == "agentMessage" && part["phase"] == "final_answer" && strings.TrimSpace(codexVisibleText(part)) != ""
		})
		for _, raw := range group {
			part := obj(raw)
			id, status := str(part["id"]), str(part["status"])
			switch str(part["type"]) {
			case "userMessage":
				var blocks []string
				var pictures []historyImage
				for index, value := range arr(part["content"]) {
					switch block := obj(value); block["type"] {
					case "text":
						blocks = append(blocks, str(block["text"]))
					case "image", "localImage":
						blocks = append(blocks, "〔图片〕")
						var picture historyImage
						if url := str(block["url"]); block["type"] == "image" && (url == "" || strings.HasPrefix(url, "data:image/")) {
							picture = p.codexHistoryImage(thread, turn, id, index, url)
						}
						pictures = append(pictures, picture)
					}
				}
				h.add("user", strings.Join(blocks, "\n"), pictures...)
			case "agentMessage":
				text := codexVisibleText(part)
				if part["phase"] == "commentary" || part["phase"] == "partial_answer" && final {
					h.step(text)
				} else {
					h.add("assistant", text)
				}
			case "reasoning":
				// Only the display summary. Never import raw reasoning content.
				for _, summary := range arr(part["summary"]) {
					h.step(str(summary))
				}
			case "plan":
				h.step(str(part["text"]))
			case "commandExecution":
				h.tool("执行命令", "", status)
			case "fileChange":
				h.tool("修改文件", "", status)
			case "mcpToolCall", "dynamicToolCall", "collabAgentToolCall":
				h.tool("调用工具", str(part["tool"]), status)
			case "webSearch":
				h.step("搜索网页")
			case "imageView":
				h.step("查看图片")
			case "imageGeneration":
				if status == "completed" {
					h.add("assistant", "〔图片〕", p.codexHistoryImage(thread, turn, id, 0, str(part["result"])))
				} else {
					h.tool("生成图片", "", status)
				}
			}
		}
	}
}
