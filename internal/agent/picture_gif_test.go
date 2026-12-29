package agent

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/gif"
	"testing"
)

func TestPictureChecksEveryGIFFrame(t *testing.T) {
	palette := color.Palette{color.Black, color.White}
	one := image.NewPaletted(image.Rect(0, 0, 1, 1), palette)
	two := image.NewPaletted(image.Rect(0, 0, 1, 1), palette)
	two.Pix[0] = 1
	encode := func(frames int, canvas int) []byte {
		t.Helper()
		g := &gif.GIF{Config: image.Config{ColorModel: palette, Width: canvas, Height: canvas}}
		for i := 0; i < frames; i++ {
			g.Image = append(g.Image, []*image.Paletted{one, two}[i%2])
			g.Delay = append(g.Delay, 10)
		}
		var b bytes.Buffer
		if err := gif.EncodeAll(&b, g); err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}
	valid := encode(2, 1)
	for name, input := range map[string][]byte{
		"valid": valid, "single": encode(1, 1), "truncated": valid[:len(valid)-4],
		"missing-trailer": valid[:len(valid)-1], "trailing-data": append(bytes.Clone(valid), 1),
		"frames": encode(257, 1), "animation-budget": encode(4, 4000),
	} {
		t.Run(name, func(t *testing.T) {
			data := "data:image/gif;base64," + base64.StdEncoding.EncodeToString(input)
			got, err := Picture(data)
			if name == "valid" || name == "single" {
				if err != nil || got.Image != data {
					t.Fatal("rejected or changed valid GIF", err)
				}
			} else if err == nil {
				t.Error("accepted broken or excessively large GIF")
			}
		})
	}
}
