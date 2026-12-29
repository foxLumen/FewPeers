package agent

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"
)

type call struct {
	Index    int    `json:"index,omitempty"`
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
	// Some Gemini tools carry an opaque continuation token; echo only in this request cycle.
	Extra json.RawMessage `json:"extra_content,omitempty"`
}
type chatMessage struct {
	Pictures     []Material      `json:"-"`
	Continuation string          `json:"reasoning_content,omitempty"`
	Role         string          `json:"role"`
	Content      string          `json:"content"`
	ToolCalls    []call          `json:"tool_calls,omitempty"`
	Legacy       json.RawMessage `json:"function_call,omitempty"`
	CallID       string          `json:"tool_call_id,omitempty"`
}
type completion struct {
	Model   string `json:"model"`
	Choices []struct {
		Delta   *json.RawMessage `json:"delta"`
		Message *json.RawMessage `json:"message"`
		Reason  string           `json:"finish_reason"`
	} `json:"choices"`
	Error any        `json:"error"`
	Usage tokenUsage `json:"usage"`
}

type streamReply struct {
	images        int
	continuation  strings.Builder
	answer        strings.Builder
	calls         []call
	done          bool
	terminalFrame bool
	usage         Result
}

var (
	errMalformed = errors.New("服务返回了无法解析的内容，请检查模型名称和接口")
	errPartial   = errors.New("回复没有完整结束，已保留收到的部分")
	errTooLong   = errors.New("本次回复过长，请分成几次生成")
)

func (s *streamReply) add(data string, emit func(Progress)) error {
	s.terminalFrame = false
	if data == "[DONE]" {
		if len(s.calls) > 0 && !s.done {
			return errPartial
		}
		s.done = true
		return nil
	}
	var c completion
	if !uniqueJSON(data) || json.Unmarshal([]byte(data), &c) != nil {
		return errMalformed
	}
	// A late choice cannot overwrite the completed answer's usage.
	if s.done && len(c.Choices) != 0 {
		return errMalformed
	}
	c.Usage.update(&s.usage)
	if c.Error != nil {
		return errors.New("模型未能完成请求，请检查授权和模型可用性")
	}
	if nativeModelID.MatchString(c.Model) {
		s.usage.Model = c.Model
	}
	if len(c.Choices) == 0 {
		return nil
	}
	if len(c.Choices) != 1 {
		return errMalformed
	}
	choice := c.Choices[0]
	// Record the finish reason before decoding content. A rejected image or
	// local limit must not discard a separate, bounded usage-only tail.
	switch choice.Reason {
	case "length", "max_tokens", "content_filter", "safety", "stop", "tool_calls":
		s.terminalFrame = true
	}
	raw := choice.Delta
	if raw == nil {
		raw = choice.Message
	} else if choice.Message != nil {
		return errMalformed
	}
	if raw != nil {
		var message chatMessage
		if err := json.Unmarshal(*raw, &message); err != nil {
			return errMalformed
		}
		// Opaque, request-local continuation for the same provider only.
		if s.continuation.Len()+len(message.Continuation) > 1<<20 {
			return errTooLong
		}
		s.continuation.WriteString(message.Continuation)
		for _, pic := range message.Pictures {
			if s.images >= 4 {
				return errTooLong
			}
			s.images++
			emit(Progress{Document: &pic})
		}
		if message.Content != "" {
			if s.answer.Len()+len(message.Content) > 240000 {
				return errTooLong
			}
			s.answer.WriteString(message.Content)
			emit(Progress{Delta: message.Content})
		}
		if len(message.Legacy) != 0 && string(message.Legacy) != "null" {
			return errMalformed
		}
		for i, delta := range message.ToolCalls {
			if delta.Type != "" && delta.Type != "function" {
				return errMalformed
			}
			idx := delta.Index
			if choice.Delta == nil {
				idx = i
			}
			if idx < 0 || idx >= 8 || idx > len(s.calls) {
				return errMalformed
			}
			if idx == len(s.calls) {
				s.calls = append(s.calls, call{Type: "function"})
			}
			current := &s.calls[idx]
			if delta.ID != "" {
				if current.ID != "" && current.ID != delta.ID {
					return errMalformed
				}
				current.ID = delta.ID
			}
			if len(delta.Extra) > 0 {
				current.Extra = delta.Extra
			}
			current.Function.Name += delta.Function.Name
			current.Function.Arguments += delta.Function.Arguments
			if len(current.Function.Name) > 100 || len(current.ID) > 512 || len(current.Function.Arguments) > 150000 || len(current.Extra) > 65536 {
				return errTooLong
			}
		}
	}
	switch choice.Reason {
	case "length", "max_tokens":
		return errTooLong
	case "content_filter", "safety":
		return errors.New("模型拒绝了本次请求，请调整内容后重试")
	case "stop":
		if len(s.calls) > 0 {
			return errMalformed
		}
		s.done = true
	case "tool_calls":
		if len(s.calls) == 0 {
			return errPartial
		}
		s.done = true
	case "function_call":
		return errMalformed
	case "":
		// Wait for an explicit finish reason or an SSE [DONE] marker.
	default:
		return errPartial
	}
	return nil
}

// Some services bill a truncated or filtered answer in a separate frame.
// Only accept metadata here. Neither a late choice nor a bad connection may
// change the terminal error, trigger a tool or keep the request alive.
func (s *streamReply) readFinalUsage(scanner *bufio.Scanner, limited *io.LimitedReader, abort func()) {
	timer := time.AfterFunc(500*time.Millisecond, abort)
	defer timer.Stop()
	remaining := 32 << 10
	limited.N = min(limited.N, int64(remaining))
	for range 16 {
		if !scanner.Scan() {
			return
		}
		remaining -= len(scanner.Bytes()) + 1
		if remaining < 0 {
			return
		}
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(line[5:])
		if data == "" {
			continue
		}
		var meta completion
		if data == "[DONE]" || !uniqueJSON(data) || json.Unmarshal([]byte(data), &meta) != nil || len(meta.Choices) != 0 || meta.Error != nil {
			return
		}
		meta.Usage.update(&s.usage)
		if nativeModelID.MatchString(meta.Model) {
			s.usage.Model = meta.Model
		}
	}
}

func readCompletion(body io.Reader, stream bool, abort func(), emit func(Progress)) (*streamReply, error) {
	s := &streamReply{}
	const maxBody = 8 << 20
	limited := &io.LimitedReader{R: body, N: maxBody + 1}
	if stream {
		scanner := bufio.NewScanner(limited)
		scanner.Buffer(make([]byte, 4096), 6<<20)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if !strings.HasPrefix(line, "data:") {
				continue
			}
			data := strings.TrimSpace(line[5:])
			if data == "" {
				continue
			}
			if err := s.add(data, emit); err != nil {
				if s.terminalFrame {
					s.readFinalUsage(scanner, limited, abort)
				}
				return s, err
			}
			if data == "[DONE]" {
				break
			}
		}
		if scanner.Err() != nil {
			return s, errPartial
		}
	} else {
		b, err := io.ReadAll(limited)
		if err != nil {
			return s, errPartial
		}
		if err := s.add(string(b), emit); err != nil {
			return s, err
		}
	}
	if limited.N == 0 {
		return s, errTooLong
	}
	if !s.done {
		return s, errPartial
	}
	if len(s.calls) == 0 && s.images == 0 && strings.TrimSpace(s.answer.String()) == "" {
		return s, errors.New("没有收到可显示的文本，请检查所选模型")
	}
	ids := make(map[string]bool, len(s.calls))
	for _, c := range s.calls {
		args := strings.TrimSpace(c.Function.Arguments)
		if strings.TrimSpace(c.ID) == "" || ids[c.ID] || strings.TrimSpace(c.Function.Name) == "" ||
			!strings.HasPrefix(args, "{") || !json.Valid([]byte(args)) {
			return s, errMalformed
		}
		ids[c.ID] = true
	}
	return s, nil
}
