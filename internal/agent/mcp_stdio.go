//go:build unix

package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
)

type mcpStdio struct {
	cmd    *exec.Cmd
	input  io.WriteCloser
	output io.ReadCloser
	reader *bufio.Scanner
	cancel context.CancelFunc
}

func startStdio(ctx context.Context, ext Extension, folder string) (mcpTransport, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	info, err := os.Stat(ext.Path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 {
		return nil, errMCP
	}
	if folder == "" {
		folder = "/"
	}
	if !filepath.IsAbs(folder) {
		return nil, errScope
	}
	lifetime, cancel := context.WithCancel(ctx)
	cmd := exec.CommandContext(lifetime, ext.Path, ext.Args...)
	cmd.Dir = folder
	cmd.Env = []string{"PATH=/usr/bin:/bin:/usr/sbin:/sbin:/opt/homebrew/bin:/usr/local/bin", "LANG=en_US.UTF-8", "TERM=dumb", "NO_COLOR=1"}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 500 * time.Millisecond
	in, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		return nil, errMCP
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		in.Close()
		return nil, errMCP
	}
	if err := cmd.Start(); err != nil {
		cancel()
		in.Close()
		out.Close()
		return nil, errMCP
	}
	// A descendant can inherit either pipe. Ensure an expired operation
	// unblocks even if that descendant keeps the descriptors open.
	context.AfterFunc(lifetime, func() { in.Close(); out.Close() })
	reader := bufio.NewScanner(out)
	reader.Buffer(make([]byte, 4096), mcpMaxFrame)
	return &mcpStdio{cmd: cmd, input: in, output: out, reader: reader, cancel: cancel}, nil
}

func (local *mcpStdio) exchange(ctx context.Context, msg mcpMessage, _ string) (json.RawMessage, error) {
	stop := context.AfterFunc(ctx, local.cancel)
	defer stop()
	if err := json.NewEncoder(local.input).Encode(msg); err != nil {
		return nil, errMCP
	}
	if msg.ID == 0 {
		return nil, nil
	}
	for count := 0; count < 64 && local.reader.Scan(); count++ {
		result, err := mcpResponse(local.reader.Bytes(), msg.ID)
		if err != nil || result != nil {
			return result, err
		}
	}
	return nil, errMCPProtocol
}

func (local *mcpStdio) filter(text string) string { return text }
func (local *mcpStdio) close() {
	local.input.Close()
	// Reap the entire ordinary process group, including children which kept
	// working after their parent closed stdout. Never wait indefinitely for EOF.
	_ = local.cmd.Cancel()
	local.cancel()
	local.output.Close()
	_ = local.cmd.Wait()
}
