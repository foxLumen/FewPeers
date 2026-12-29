//go:build !windows

package workbench

import (
	"os"
	"syscall"
)

func lockWorkspace(f *os.File) error {
	return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
}
