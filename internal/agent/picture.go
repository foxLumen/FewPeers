package agent

import (
	"bytes"
	"encoding/base64"
	"errors"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"strings"
)

const MaxImageBytes = 4 << 20
const MaxImageBatch = 8 << 20

var errImage = errors.New("图片损坏或过大，请使用 PNG、JPEG 或 GIF（单张最多 4 MB）")

// Data URLs are never fetched. Match the declared type to a bounded decoded
// image before it can reach a remote service or an image element.
func Picture(url string) (Material, error) {
	prefix, encoded, ok := strings.Cut(url, ",")
	if !ok || len(encoded) > base64.StdEncoding.EncodedLen(MaxImageBytes) || strings.ContainsAny(encoded, "\n\r") {
		return Material{}, errImage
	}
	data, err := base64.StdEncoding.Strict().DecodeString(encoded)
	if err != nil || len(data) > MaxImageBytes {
		return Material{}, errImage
	}
	conf, kind, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || prefix != "data:image/"+kind+";base64" || conf.Width <= 0 || conf.Height <= 0 || conf.Width > 8192 || conf.Height > 8192 || conf.Height*conf.Width > 24_000_000 {
		return Material{}, errImage
	}
	if kind == "gif" {
		if !validGIF(data, conf.Width, conf.Height) {
			return Material{}, errImage
		}
	} else if _, actual, err := image.Decode(bytes.NewReader(data)); err != nil || actual != kind {
		return Material{}, errImage
	}
	return Material{Name: "图片." + kind, Kind: "image", Image: url}, nil
}

func (m Material) ImageData() (mime, encoded string) {
	prefix, encoded, _ := strings.Cut(m.Image, ",")
	return strings.TrimSuffix(strings.TrimPrefix(prefix, "data:"), ";base64"), encoded
}

func HasImages(files []Material) bool {
	for _, f := range files {
		if f.Kind == "image" {
			return true
		}
	}
	return false
}

var errNoImageInput = errors.New("所选模型不能看图，请更换模型或移除图片后再发送")

// Do not let a mixed batch silently drop a photo or change the provider.
// The native protocols also verify advertised capabilities before prompting.
func CheckMedia(t Target, files []Material) error {
	if t.Route == "gemini" && geminiImageModel(t.Model) && (t.Executor != "" || HasReferences(files)) {
		return errors.New("请用 FewPeers 直连所选图片模型，仅附图片或引用文字")
	}
	if !HasImages(files) {
		return nil
	}
	if t.Executor == "" || t.Executor == "fewpeers" {
		switch t.Route {
		case "gemini", "codex", "pi", "antigravity", "cursor", "grok":
			return nil
		case "glm":
			id := strings.ToLower(t.Model)
			if strings.Contains(id, "v-") || strings.HasSuffix(id, "v") || id == "glm-5.3-flash" || id == "glm-5.4" {
				return nil
			}
		}
	}
	return errors.New("所选连接不支持图片，请换用可看图的模型，或移除图片后再发送")
}
