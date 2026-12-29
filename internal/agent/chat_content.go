package agent

import (
	"encoding/json"
	"strings"
)

type contentBlock struct {
	Type     string    `json:"type"`
	Text     string    `json:"text,omitempty"`
	ImageURL *imageURL `json:"image_url,omitempty"`
}
type imageURL struct {
	URL string `json:"url"`
}

// Retain the exact text-only wire format for providers that don't accept
// multipart messages. Only a user message with images takes the array form.
func (m chatMessage) MarshalJSON() ([]byte, error) {
	type plain chatMessage
	if len(m.Pictures) == 0 {
		return json.Marshal(plain(m))
	}
	blocks := []contentBlock{{Type: "text", Text: m.Content}}
	for _, pic := range m.Pictures {
		blocks = append(blocks, contentBlock{Type: "image_url", ImageURL: &imageURL{pic.Image}})
	}
	return json.Marshal(struct {
		plain
		Content []contentBlock `json:"content"`
	}{plain(m), blocks})
}

func (m *chatMessage) UnmarshalJSON(raw []byte) error {
	type plain chatMessage
	var message struct {
		plain
		Content json.RawMessage `json:"content"`
		Images  []contentBlock  `json:"images"`
	}
	if err := json.Unmarshal(raw, &message); err != nil {
		return err
	}
	*m = chatMessage(message.plain)
	var blocks []contentBlock
	if len(message.Content) > 0 && json.Unmarshal(message.Content, &m.Content) != nil {
		if err := json.Unmarshal(message.Content, &blocks); err != nil {
			return err
		}
	}
	var text strings.Builder
	text.WriteString(m.Content)
	for _, block := range append(blocks, message.Images...) {
		switch block.Type {
		case "text", "output_text":
			text.WriteString(block.Text)
		case "image_url", "image":
			if block.ImageURL == nil || len(m.Pictures) >= 4 {
				return errMalformed
			}
			pic, err := Picture(block.ImageURL.URL)
			if err != nil {
				return err
			}
			m.Pictures = append(m.Pictures, pic)
		default:
			return errMalformed
		}
	}
	m.Content = text.String()
	return nil
}
