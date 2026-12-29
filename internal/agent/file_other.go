//go:build !unix

package agent

import "os"

// Local file tools require verified no-follow, regular-file and hard-link checks.
const localFileSupport = false
const textReadFlags = os.O_RDONLY

func singleFile(os.FileInfo) bool { return false }

func stamp(os.FileInfo) string { return "" }
