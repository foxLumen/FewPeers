//go:build unix

package agents

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestProcessGroupRetired(t *testing.T) {
	for _, mode := range []string{"eof", "cancel", "timeout", "login"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			helper := filepath.Join(dir, "peer")
			// The worker doesn't hold any protocol pipes open. The parent can
			// exit successfully, with no indication that the worker survived.
			const script = `#!/bin/sh
( trap '' TERM HUP; exec /bin/sleep 15 ) </dev/null >/dev/null 2>&1 &
echo "$$ $!" > pids
if [ "$1" = login ]; then
  echo 'Signed in as member@example.invalid (Google OAuth).'
  exit 0
fi
echo '{"ready":true}'
if [ "$1" = timeout ]; then exec /bin/sleep 15; fi
while read -r line; do :; done
echo done > eof
`
			if err := os.WriteFile(helper, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			manager := &Manager{home: dir, paths: map[string]string{"antigravity": helper}}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			if mode == "login" {
				if login, err := manager.checkLogin(ctx, "antigravity", dir); err != nil || login.id == "" {
					t.Fatal("probe failed", err)
				}
			} else {
				p, err := startProcess(ctx, manager.command(ctx, "antigravity", dir, mode))
				if err != nil {
					t.Fatal(err)
				}
				if msg, err := p.next(); err != nil || msg["ready"] != true {
					p.close()
					t.Fatal("startup failed", err)
				}
				if mode == "cancel" {
					cancel()
				}
				start := time.Now()
				p.close()
				if time.Since(start) > 2*time.Second {
					t.Error("unbounded cleanup")
				}
				if mode == "eof" {
					if _, err := os.Stat(filepath.Join(dir, "eof")); err != nil {
						t.Error("peer did not receive a graceful EOF")
					}
				}
			}
			ids, err := os.ReadFile(filepath.Join(dir, "pids"))
			var leader, worker int
			if _, scanErr := fmt.Sscan(string(ids), &leader, &worker); err != nil || scanErr != nil || leader <= 1 || worker <= 1 {
				t.Fatal("missing helper pids")
			}
			if syscall.Kill(worker, 0) != syscall.ESRCH {
				if group, err := syscall.Getpgid(worker); err == nil && group == leader {
					_ = syscall.Kill(-leader, syscall.SIGKILL)
				}
				t.Error("worker survived process cleanup")
			}
			if syscall.Kill(leader, 0) != syscall.ESRCH {
				t.Error("peer was not reaped")
			}
		})
	}
}
