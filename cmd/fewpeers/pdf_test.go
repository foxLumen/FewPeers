package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkspacePDFNeverExposesSource(t *testing.T) {
	b, _, _ := newTestBridge(t)
	dir := t.TempDir()
	project := invoke(t, b, "project.save", data{"name": "资料", "folder": dir})["id"].(string)
	for _, name := range []string{"错误.pdf", "错误.PdF"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("%PDF-1.4\nprivate-raw-content"), 0600); err != nil {
			t.Fatal(err)
		}
		result, err := b.files("files.read", project, "", 1, name, "", pictureScope{})
		if result != nil || err == nil || strings.Contains(err.Error(), dir) || strings.Contains(err.Error(), "private-raw-content") {
			t.Error("malformed PDF must not be attached as plain text or leak raw data")
		}
	}
}
