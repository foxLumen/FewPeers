package agent

import (
	"crypto/sha256"
	"strings"
	"testing"
)

func TestMatchStoredCheckpoint(t *testing.T) {
	const leaf = "step-1"
	current := NativeCheckpoint(leaf, sha256.Sum256([]byte("original")))
	acp := "acp1/" + strings.Repeat("a", 64)
	changed := NativeCheckpoint(leaf, sha256.Sum256([]byte("changed")))
	for _, test := range []struct {
		route, stored, current string
		want                   bool
	}{
		{"pi", leaf, current, false},
		{"codex", leaf, current, false},
		{"codex", current, current, true},
		{"pi", current, changed, false},
		{"pi", "old-leaf", current, false},
		{"pi", current, leaf, false},
		{"pi", leaf, leaf, false},
		{"pi", leaf, "v1/" + leaf + "/" + strings.Repeat("z", 64), false},
		{"codex", leaf, "v2/" + leaf + "/" + strings.Repeat("a", 64), false},
		{"codex", UnverifiedNativeCheckpoint, UnverifiedNativeCheckpoint, false},
		{"cursor", leaf, current, false},
		{"cursor", "acp-opaque/checkpoint", "acp-opaque/checkpoint", false},
		{"cursor", strings.Repeat("a", 64), strings.Repeat("a", 64), false},
		{"cursor", acp, acp, true},
		{"cursor", acp, current, false},
	} {
		if got := MatchStoredCheckpoint(test.route, test.stored, test.current); got != test.want {
			t.Errorf("MatchStoredCheckpoint(%q, %q, %q) = %t, want %t", test.route, test.stored, test.current, got, test.want)
		}
	}
}
