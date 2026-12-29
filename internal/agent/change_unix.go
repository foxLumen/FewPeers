//go:build unix && !darwin && !freebsd && !netbsd

package agent

import "syscall"

func changedAt(st *syscall.Stat_t) int64 {
	return int64(st.Ctim.Sec)*1_000_000_000 + int64(st.Ctim.Nsec)
}
