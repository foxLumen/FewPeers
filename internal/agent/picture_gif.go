package agent

import (
	"bytes"
	"encoding/binary"
	"image/gif"
)

// image.Decode stops after the first GIF frame. Scan the block envelope
// before DecodeAll can allocate a slice of frames. Budget even small updates
// as full canvases since the renderer may composite a full image per frame.
func validGIF(data []byte, width, height int) bool {
	const maxFrames = 256
	const maxRenderedPixels = 48_000_000
	tableBytes := func(flags byte) int {
		if flags&0x80 == 0 {
			return 0
		}
		return 3 << (1 + (flags & 7))
	}
	if len(data) < 13 {
		return false
	}
	pos, frames := 13+tableBytes(data[10]), 0
	for pos < len(data) {
		block := data[pos]
		pos++
		switch block {
		case 0x21: // extension label followed by sub-blocks
			pos++
		case 0x2c: // frame descriptor, local palette, LZW code size
			if len(data)-pos < 9 {
				return false
			}
			size := binary.LittleEndian.Uint16
			w, h := int(size(data[pos+4:])), int(size(data[pos+6:]))
			frames++
			if w == 0 || h == 0 || w > width || h > height || frames > maxFrames || width*height > maxRenderedPixels/frames {
				return false
			}
			pos += 9 + tableBytes(data[pos+8]) + 1
		case 0x3b: // trailer
			if pos != len(data) || frames == 0 {
				return false
			}
			g, err := gif.DecodeAll(bytes.NewReader(data))
			return err == nil && len(g.Image) == frames
		default:
			return false
		}
		for {
			if pos >= len(data) {
				return false
			}
			n := int(data[pos])
			pos++
			if n == 0 {
				break
			}
			pos += n
		}
	}
	return false
}
