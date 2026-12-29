package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"testing"
)

func TestValidatePictureDoesNotNeedAStore(t *testing.T) {
	var b bridge
	const prefix = "data:image/png;base64,"
	pngURL := func(width int) string {
		var buf bytes.Buffer
		if err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, width, 1))); err != nil {
			t.Fatal(err)
		}
		return prefix + base64.StdEncoding.EncodeToString(buf.Bytes())
	}
	validate := func(url string) (any, error) {
		payload, _ := json.Marshal(data{"image": url})
		return b.dispatch("pictures.validate", payload)
	}
	for _, url := range []string{"https://example.invalid/0", prefix + "iVBORw0KGgo=", pngURL(8193)} {
		if _, err := validate(url); err == nil {
			t.Fatal("accepted invalid image")
		}
	}
	if out, err := validate(pngURL(17)); err != nil || out.(data)["ok"] != true {
		t.Fatalf("valid preview rejected %v %v", out, err)
	}
}
