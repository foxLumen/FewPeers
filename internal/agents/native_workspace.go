package agents

import (
	"errors"
	"os"
	"path/filepath"
)

var errNativeWorkspaceChanged = errors.New("授权的工作目录已变化，请检查原位置后重新发送")

// Hold the original directory open so a removed directory's inode cannot
// be reused while the user is deciding whether to allow the request.
type nativeWorkspace struct {
	path string
	dir  *os.File
	info os.FileInfo
}

func openNativeWorkspace(path string) (*nativeWorkspace, error) {
	dir, err := os.Open(path)
	if err != nil {
		return nil, errNativeWorkspaceChanged
	}
	info, err := dir.Stat()
	if err != nil || !info.IsDir() {
		dir.Close()
		return nil, errNativeWorkspaceChanged
	}
	workspace := &nativeWorkspace{path: path, dir: dir, info: info}
	if err := workspace.check(); err != nil {
		dir.Close()
		return nil, err
	}
	return workspace, nil
}

func (w *nativeWorkspace) check() error {
	if w == nil {
		return nil
	}
	canonical, err := filepath.EvalSymlinks(w.path)
	if err != nil || canonical != w.path {
		return errNativeWorkspaceChanged
	}
	current, err := os.Lstat(w.path)
	if err != nil || !current.IsDir() || !os.SameFile(w.info, current) {
		return errNativeWorkspaceChanged
	}
	return nil
}
