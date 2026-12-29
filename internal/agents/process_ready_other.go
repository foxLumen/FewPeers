//go:build !darwin

package agents

import "os"

// The OS-level ACP process sandbox is required before this path can run.
func processOutputReady(*os.File) (bool, error) { return false, errPrivateProcess }
