//go:build unix

package agents

import (
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"
)

func configureProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	// Context cancellation, the close deadline and successful Wait can all
	// reach cleanup. Only signal this group once, never from a late timer.
	cmd.Cancel = sync.OnceValue(func() error {
		if cmd.Process == nil || cmd.Process.Pid <= 1 {
			return os.ErrProcessDone
		}
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	})
}

func retireProcessGroup(cmd *exec.Cmd) {
	if cmd.Process == nil || cmd.Process.Pid <= 1 || cmd.SysProcAttr == nil || !cmd.SysProcAttr.Setpgid || cmd.SysProcAttr.Pgid != 0 {
		return
	}
	if cmd.Cancel == nil || cmd.Cancel() == syscall.ESRCH {
		return
	}
	// The group may outlive its leader. Give the OS a bounded interval to
	// retire remaining helpers before removing the private working directory.
	for deadline := time.Now().Add(500 * time.Millisecond); time.Now().Before(deadline); {
		// Darwin can report EPERM while a signalled process is still exiting.
		if syscall.Kill(-cmd.Process.Pid, 0) == syscall.ESRCH {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func regularSessionFile(info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && info.Mode().IsRegular() && stat.Nlink == 1
}
