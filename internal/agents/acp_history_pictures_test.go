package agents

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/png"
	"strings"
	"testing"

	"fewpeers/internal/agent"
)

func TestACPReplayKeepsNewestValidPictures(t *testing.T) {
	data := acpHistoryTestPNG(t, 3072, 1024)
	middle := len(data) / 2
	broken := data[:middle] + strings.Repeat("A", 32) + data[middle+32:]
	if broken == data {
		broken = data[:middle] + strings.Repeat("B", 32) + data[middle+32:]
	}
	if _, err := returnedPicture("image/png", broken); err == nil {
		t.Fatal("corruption fixture decoded as an image")
	}
	for _, scenario := range []string{"older-valid", "older-damaged", "newest-damaged"} {
		t.Run(scenario, func(t *testing.T) {
			old, last := data, data
			switch scenario {
			case "older-damaged":
				old = broken
			case "newest-damaged":
				last = broken
			}
			replay := transcript{id: "sample"}
			version := ""
			for _, frame := range []struct {
				role string
				data string
			}{
				{"user_message_chunk", old}, {"agent_message_chunk", ""},
				{"user_message_chunk", data}, {"agent_message_chunk", last},
			} {
				content, checkpoint := object{"type": "text", "text": "答复"}, "答复"
				if frame.data != "" {
					content = object{"type": "image", "data": frame.data, "mimeType": "image/png"}
					checkpoint = imageMarker(content)
				}
				update := object{"sessionUpdate": frame.role, "content": content}
				if err := replay.update("session/update", object{"sessionId": replay.id, "update": update}); err != nil {
					t.Fatal(err)
				}
				if replay.imageBytes > agent.MaxImageBatch || len(replay.recent) > agent.MaxFiles {
					t.Fatal("replay exceeded its inline picture budget")
				}
				version = advance(version, frame.role, checkpoint)
			}
			if replay.checkpoint() != version {
				t.Fatal("picture selection modified the transcript checkpoint")
			}
			var item agent.Session
			replay.history.store(&item, "AI")
			if len(item.Messages) != 4 || len(item.Details) != 3 {
				t.Fatalf("lost transcript rows: %d messages, %d details", len(item.Messages), len(item.Details))
			}
			for i, index := range []int{0, 2, 3} {
				detail := item.Details[i]
				wantPicture := index > 0
				if scenario == "newest-damaged" {
					wantPicture = index < 3
				}
				if detail.Index != index || len(detail.Pictures)+detail.Missing != 1 || (len(detail.Pictures) == 1) != wantPicture {
					t.Fatalf("message %d: got %d photos and %d missing", detail.Index, len(detail.Pictures), detail.Missing)
				}
			}
		})
	}
}

func TestACPReplayPrefersLaterPicturesInOneMessage(t *testing.T) {
	replay := transcript{id: "sample"}
	photos := make([]string, agent.MaxFiles+3)
	for i := range photos {
		photos[i] = acpHistoryTestPNG(t, i+1, 1)
		update := object{"sessionUpdate": "user_message_chunk", "content": object{
			"type": "image", "mimeType": "image/png", "data": photos[i],
		}}
		if err := replay.update("session/update", object{"sessionId": replay.id, "update": update}); err != nil {
			t.Fatal(err)
		}
	}
	replay.checkpoint()
	var item agent.Session
	replay.history.store(&item, "AI")
	if len(item.Details) != 1 || len(item.Details[0].Pictures) != agent.MaxFiles || item.Details[0].Missing != 3 {
		t.Fatal("wrong image budget or missing count")
	}
	for i, picture := range item.Details[0].Pictures {
		if picture.Image != "data:image/png;base64,"+photos[i+3] {
			t.Fatal("did not retain the latest pictures in replay order")
		}
	}
}

func acpHistoryTestPNG(t *testing.T, width, height int) string {
	t.Helper()
	var raw bytes.Buffer
	encoder := png.Encoder{CompressionLevel: png.NoCompression}
	if err := encoder.Encode(&raw, image.NewGray(image.Rect(0, 0, width, height))); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(raw.Bytes())
}
