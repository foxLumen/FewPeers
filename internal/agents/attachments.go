package agents

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"slices"
	"strings"

	"fewpeers/internal/agent"
)

var errNoImage = errors.New("所选助手或模型未启用图片输入，请换用支持图片的模型")
var errReturnedImage = errors.New("原应用返回的图片不可用或超过大小限制，请在原应用查看")

// An assistant without host tools needs a one-turn, explicit grant before
// converting a reference to text. Never store the expanded file in the chat.
func prepareReferences(ctx context.Context, q *agent.Request) error {
	if !agent.HasReferences(q.Files) || (q.Target.Platform() == "codex" && q.NativeID == "") {
		return nil
	}
	var names []string
	for _, f := range q.Files {
		if f.Reference() {
			names = append(names, f.Name)
		}
	}
	name := map[string]string{"codex": "Codex 原会话", "antigravity": "Antigravity", "grok": "Grok Build", "cursor": "Cursor", "pi": "Pi"}[q.Target.Platform()]
	if q.Approve == nil || !q.Approve(ctx, agent.Approval{
		Title:  "允许向 " + name + " 发送附件内容？",
		Detail: "此连接无法按需读取附件。本次将提供文件正文或 PDF 文字，文件夹只提供第一层清单。内容可能保留在原应用中。\n\n" + strings.Join(names, "、"),
	}) {
		return errors.New("未授权提供附件内容，本次没有发送给该助手")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	expanded := slices.Clone(q.Files)
	for index, f := range expanded {
		if !f.Reference() {
			continue
		}
		text, err := agent.ReadAttachment(ctx, *q, index+1, ".")
		if err != nil {
			return err
		}
		if f.Kind == "folder" {
			text = "文件夹第一层清单（未提供子文件内容）\n" + text
		}
		if strings.TrimSpace(text) == "" {
			text = "（空文件）"
		}
		expanded[index] = agent.Material{Name: f.Name, Text: text}
	}
	if err := agent.CheckFiles(expanded); err != nil {
		return err
	}
	q.Files = expanded
	return nil
}

func pictureBlocks(files []agent.Material) []object {
	var images []object
	for _, f := range files {
		if f.Kind == "image" {
			mime, data := f.ImageData()
			images = append(images, object{"type": "image", "mimeType": mime, "data": data})
		}
	}
	return images
}

// Replay can segment text differently. Use the same image marker at its
// position in the content stream, without saving a data URL in a preview.
func imageMarker(block object) string {
	return fmt.Sprintf("\x00image:%s:%x\x00", str(block["mimeType"]), sha256.Sum256([]byte(str(block["data"]))))
}

func emitPicture(emit func(agent.Progress), mime, data string) error {
	pic, err := returnedPicture(mime, data)
	if err != nil {
		return err
	}
	emit(agent.Progress{Document: &pic})
	return nil
}

func returnedPicture(mime, data string) (agent.Material, error) {
	if data == "" {
		return agent.Material{}, errReturnedImage
	}
	if !strings.HasPrefix(data, "data:") {
		if mime == "" {
			switch {
			case strings.HasPrefix(data, "iVBORw0KGgo"):
				mime = "image/png"
			case strings.HasPrefix(data, "/9j/"):
				mime = "image/jpeg"
			case strings.HasPrefix(data, "R0lGOD"):
				mime = "image/gif"
			default:
				return agent.Material{}, errReturnedImage
			}
		}
		data = "data:" + mime + ";base64," + data
	}
	pic, err := agent.Picture(data)
	if err != nil {
		return agent.Material{}, errReturnedImage
	}
	return pic, nil
}
