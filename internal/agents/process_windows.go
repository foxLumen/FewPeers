package agents

import (
	"os"
	"os/exec"
	"syscall"
)

func configureProcess(cmd *exec.Cmd) {
	// CommandContext retains its default cancellation of the direct child.
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
}

// CommandContext owns the direct child. No Unix process group was created.
func retireProcessGroup(*exec.Cmd) {}

func regularSessionFile(os.FileInfo) bool { return false }
