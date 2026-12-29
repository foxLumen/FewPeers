package agents

import (
	"errors"
	"os"
	"testing"
)

func TestACPChecksBothSourcesOfQueuedFrames(t *testing.T) {
	const response = `{"id":1,"result":{}}` + "\n"
	const notification = "\n" + `{"method":"session/update","params":{"sessionId":"s"}}` + "\n"
	for _, scenario := range []string{"scanner", "pipe", "partial"} {
		t.Run(scenario, func(t *testing.T) {
			t.Parallel()
			reader, writer, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer reader.Close()
			defer writer.Close()
			outgoing := &acpWire{}
			p := &peerProcess{ctx: t.Context(), in: outgoing}
			p.setOutput(reader)
			input := response
			if scenario == "scanner" {
				input += notification
			}
			if _, err := writer.WriteString(input); err != nil {
				t.Fatal(err)
			}
			if _, err := p.next(); err != nil {
				t.Fatal(err)
			}
			if (p.buffered > 0) != (scenario == "scanner") {
				t.Fatalf("unexpected scanner buffer size: %d", p.buffered)
			}
			if scenario != "scanner" {
				frame := notification
				if scenario == "partial" {
					frame = notification[:len(notification)/2]
				}
				if _, err := writer.WriteString(frame); err != nil {
					t.Fatal(err)
				}
			}
			changed := errors.New("queued configuration changed")
			check := func() error {
				return p.drainACP(func(method string, params object) error {
					if method != "session/update" || params["sessionId"] != "s" {
						t.Fatalf("unexpected notification: %s %v", method, params)
					}
					return changed
				})
			}
			expected := changed
			if scenario == "partial" {
				expected = errProtocol
			}
			if err := p.sendChecked(object{"method": "session/prompt"}, check); err != expected || outgoing.Len() != 0 {
				t.Fatalf("invalid pending frame did not prevent writing: %v, bytes=%d", err, outgoing.Len())
			}
		})
	}
}
