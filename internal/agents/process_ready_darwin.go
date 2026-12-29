package agents

import (
	"os"

	"golang.org/x/sys/unix"
)

func processOutputReady(pipe *os.File) (bool, error) {
	conn, err := pipe.SyscallConn()
	if err != nil {
		return false, err
	}
	var ready bool
	var pollErr error
	err = conn.Control(func(fd uintptr) {
		poll := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
		for {
			var count int
			count, pollErr = unix.Poll(poll, 0)
			if pollErr != unix.EINTR {
				// Treat a closed pipe as ready so the reader reports EOF.
				ready = count > 0
				return
			}
		}
	})
	if err != nil {
		return false, err
	}
	return ready, pollErr
}
