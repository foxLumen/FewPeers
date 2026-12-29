package agents

import (
	"slices"
	"strings"
	"unicode/utf8"

	"fewpeers/internal/agent"
)

const maxHistoryImageAttempts = agent.MaxFiles * 2

// A picture may need a read from the verified native thread. Never open
// an arbitrary URL, file ID or path in a message. Resolve only the bounded
// suffix that will be shown, not every image from a long conversation.
type historyImage struct {
	mime, data string
	read       func() string
	picture    *agent.Material
}

func (image historyImage) available() bool {
	if image.picture != nil {
		return image.picture.Image != ""
	}
	return image.data != "" || image.read != nil
}

func (image historyImage) material() (agent.Material, error) {
	if image.picture != nil {
		return *image.picture, nil
	}
	if image.read != nil {
		image.data = image.read()
	}
	return returnedPicture(image.mime, image.data)
}

type historyRow struct {
	role        string
	text, steps []string
	images      []historyImage
	missing     int
}

// Only protocol-supplied roles belong here. Rendered headings can also occur
// inside messages, so a plain text preview cannot be split back into roles.
type visibleHistory struct {
	rows      []historyRow
	pending   []string
	truncated bool
}

// Public progress is displayed separately from text that can be quoted.
// Bound even a single step before retaining anything from the replay.
func publicStep(text string) string {
	return clipped(strings.ReplaceAll(text, "\x00", ""), 640)
}

func (h *visibleHistory) step(text string) {
	text = publicStep(text)
	if text == "" {
		return
	}
	if len(h.pending) >= agent.MaxHistorySteps {
		h.truncated = true
		return
	}
	h.pending = append(h.pending, text)
}

func historyToolStatus(status string) string {
	switch status {
	case "completed", "succeeded":
		return " · 已完成"
	case "failed":
		return " · 失败"
	case "declined":
		return " · 已拒绝"
	case "cancelled", "canceled":
		return " · 已取消"
	case "in_progress", "inProgress":
		return " · 进行中"
	case "pending":
		return " · 等待中"
	}
	return ""
}

func (h *visibleHistory) tool(label, name, status string) {
	if validID.MatchString(name) {
		label += " · " + name
	}
	h.step(label + historyToolStatus(status))
}

// Unfinished turns can have a question and activity but no answer. Tie
// the activity to that question without inventing an assistant message.
func (h *visibleHistory) finishSteps() {
	if len(h.rows) > 0 && len(h.pending) > 0 {
		row := &h.rows[len(h.rows)-1]
		row.steps = append(row.steps, h.pending...)
	}
	h.pending = nil
}

func (h *visibleHistory) add(role, body string, images ...historyImage) {
	if (role != "user" && role != "assistant") || strings.TrimSpace(body) == "" {
		return
	}
	if role == "user" {
		h.finishSteps()
	}
	// Text and generated images from one reply share one author heading.
	if role == "user" || len(h.rows) == 0 || h.rows[len(h.rows)-1].role != "assistant" {
		if len(h.rows) == 512 {
			h.truncated = true
			h.rows[0] = historyRow{}
			h.rows = h.rows[1:]
		}
		h.rows = append(h.rows, historyRow{role: role})
	}
	row := &h.rows[len(h.rows)-1]
	row.text = append(row.text, body)
	for _, image := range images {
		if !image.available() {
			row.missing++
			continue
		}
		// A stream of deferred handles must not evict inline pictures.
		// Keep the newest bounded suffix of each kind, in source order.
		slots := maxHistoryImageAttempts
		for i, prior := range slices.Backward(row.images) {
			if (prior.read == nil) != (image.read == nil) {
				continue
			}
			slots--
			if slots == 0 {
				row.images = slices.Delete(row.images, i, i+1)
				row.missing++
				break
			}
		}
		row.images = append(row.images, image)
	}
	h.finishSteps()
}

type historyBudget struct {
	steps, runes     int
	inline, deferred int
	pictures         []agent.Material
}

func (b *historyBudget) detail(row historyRow) (agent.HistoryDetail, bool) {
	d := agent.HistoryDetail{Missing: row.missing}
	for _, step := range row.steps {
		size := utf8.RuneCountInString(step)
		if b.steps == 0 || size > b.runes {
			break
		}
		b.steps--
		b.runes -= size
		d.Steps = append(d.Steps, step)
	}
	for _, image := range slices.Backward(row.images) {
		attempts := &b.inline
		if image.read != nil {
			attempts = &b.deferred
		}
		if !image.available() || len(b.pictures) >= agent.MaxFiles || *attempts >= maxHistoryImageAttempts {
			d.Missing++
			continue
		}
		*attempts++
		picture, err := image.material()
		next := append(b.pictures, picture)
		if err != nil || agent.CheckFiles(next) != nil {
			d.Missing++
			continue
		}
		b.pictures = next
		d.Pictures = append(d.Pictures, picture)
	}
	slices.Reverse(d.Pictures)
	return d, len(d.Steps) < len(row.steps)
}

func (h *visibleHistory) store(item *agent.Session, assistant string) {
	h.finishSteps()
	label := func(role string) string {
		if role == "user" {
			return "我"
		}
		return assistant
	}
	// Both views describe the same bounded suffix. Resume validation uses the
	// original full transcript, independent of this presentation limit.
	remaining := 60000
	budget := historyBudget{steps: agent.MaxHistorySteps, runes: agent.MaxHistoryStepText}
	item.Truncated = h.truncated
	item.Messages, item.Details = nil, nil
	for i := len(h.rows) - 1; i >= 0; i-- {
		row := h.rows[i]
		remaining -= utf8.RuneCountInString(label(row.role)) + 1
		if i != len(h.rows)-1 {
			remaining -= 2
		}
		if remaining <= 0 {
			item.Truncated = true
			break
		}
		m := agent.Message{Role: row.role, Content: strings.Join(row.text, "\n\n")}
		size := utf8.RuneCountInString(m.Content)
		if size > remaining {
			item.Truncated = true
			// Copy only the suffix so a cached preview cannot pin megabytes of source.
			start := len(m.Content)
			for range remaining {
				_, width := utf8.DecodeLastRuneInString(m.Content[:start])
				start -= width
			}
			m.Content = strings.Clone(m.Content[start:])
		}
		detail, clipped := budget.detail(row)
		item.Truncated = item.Truncated || clipped
		if len(detail.Steps) > 0 || len(detail.Pictures) > 0 || detail.Missing > 0 {
			detail.Index = len(item.Messages)
			item.Details = append(item.Details, detail)
		}
		item.Messages = append(item.Messages, m)
		remaining -= size
		if remaining < 0 {
			break
		}
	}
	slices.Reverse(item.Messages)
	slices.Reverse(item.Details)
	for i := range item.Details {
		item.Details[i].Index = len(item.Messages) - 1 - item.Details[i].Index
	}
	var text strings.Builder
	if item.Truncated {
		text.WriteString("（仅展示最近部分）\n")
	}
	for i, m := range item.Messages {
		if i > 0 {
			text.WriteString("\n\n")
		}
		text.WriteString(label(m.Role))
		text.WriteByte('\n')
		text.WriteString(m.Content)
	}
	item.Preview = text.String()
}
