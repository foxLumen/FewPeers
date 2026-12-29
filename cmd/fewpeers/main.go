// The desktop uses anonymous pipes and no public listener. Closing stdin cancels work.
package main

import (
	"encoding/json"
	"os"
	"path/filepath"

	"fewpeers/internal/agents"
	"fewpeers/internal/workbench"
)

func main() {
	base, err := os.UserConfigDir()
	if err != nil {
		fatal()
		return
	}
	dir := filepath.Join(base, "FewPeers")
	store, err := workbench.OpenDesktop(dir)
	if err != nil {
		fatal()
		return
	}
	defer store.Close()
	b := newBridge(store, agents.New(dir), os.Stdout)
	defer b.close()
	b.projectHome, err = os.UserHomeDir()
	if err != nil || b.projectHome == "" {
		fatal()
		return
	}
	b.serve(os.Stdin)
}

func fatal() {
	message := "无法打开本地工作台。请检查是否已经打开、文件是否完整，以及是否有读写权限。原数据未覆盖。"
	_ = json.NewEncoder(os.Stdout).Encode(map[string]any{"event": map[string]string{"kind": "fatal", "error": message}})
}
