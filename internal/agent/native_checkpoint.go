package agent

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
)

const nativeLeafPattern = `[a-zA-Z0-9][a-zA-Z0-9._:@-]{0,180}`

var (
	nativeContentVersion = regexp.MustCompile(`^v1/(` + nativeLeafPattern + `)/[a-f0-9]{64}$`)
	acpContentVersion    = regexp.MustCompile(`^acp1/[a-f0-9]{64}$`)
)

// UnverifiedNativeCheckpoint preserves a delivered answer's native binding
// when the provider did not confirm the new durable revision.
const UnverifiedNativeCheckpoint = "v1/unverified"

// NativeCheckpoint combines a native cursor with a digest of its transcript.
func NativeCheckpoint(id string, digest [sha256.Size]byte) string {
	return "v1/" + id + "/" + hex.EncodeToString(digest[:])
}

// NativeCheckpointID extracts the turn or leaf from a complete checkpoint.
func NativeCheckpointID(version string) string {
	if parts := nativeContentVersion.FindStringSubmatch(version); parts != nil {
		return parts[1]
	}
	return ""
}

// ValidNativeCheckpoint recognizes the current format for a native client.
func ValidNativeCheckpoint(route, version string) bool {
	switch route {
	case "codex", "pi":
		return nativeContentVersion.MatchString(version)
	case "antigravity", "cursor", "grok":
		return acpContentVersion.MatchString(version)
	default:
		return false
	}
}

// MatchStoredCheckpoint compares two checkpoints for the current protocol.
func MatchStoredCheckpoint(route, stored, current string) bool {
	return stored == current && ValidNativeCheckpoint(route, current)
}
