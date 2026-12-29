package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"
	"unicode/utf8"
)

var errPDFHelper = errors.New("无法提取 PDF 文字，请检查 FewPeers 安装是否完整")

type pdfOutput struct{ data bytes.Buffer }

func (out *pdfOutput) Write(data []byte) (int, error) {
	// Even JSON surrogate pairs for 80,000 characters fit in 1 MiB.
	if out.data.Len()+len(data) > 1<<20 {
		return 0, errPDFHelper
	}
	return out.data.Write(data)
}

func extractPDF(ctx context.Context, file *os.File) (string, error) {
	if runtime.GOOS != "darwin" {
		return "", errors.New("当前平台暂不支持提取 PDF 文字")
	}
	core, err := os.Executable()
	if err != nil {
		return "", errPDFHelper
	}
	core, err = filepath.EvalSymlinks(core)
	if err != nil || !filepath.IsAbs(core) {
		return "", errPDFHelper
	}
	helper := filepath.Join(filepath.Dir(core), "FewPeersSystem")
	if info, err := os.Lstat(helper); err != nil || !info.Mode().IsRegular() {
		return "", errPDFHelper
	}
	cmd := exec.CommandContext(ctx, helper, "--workspace-pdf")
	cmd.Dir = filepath.Dir(core)
	cmd.Env = []string{"LANG=en_US.UTF-8"}
	cmd.WaitDelay = 500 * time.Millisecond
	var output pdfOutput
	cmd.Stdin, cmd.Stdout = file, &output
	if err := cmd.Run(); err != nil {
		return "", errPDFHelper
	}
	var response struct {
		Text  string `json:"text"`
		Error string `json:"error"`
	}
	raw := output.data.Bytes()
	if !utf8.Valid(raw) || json.Unmarshal(raw, &response) != nil {
		return "", errPDFHelper
	}
	if response.Error != "" {
		return "", errors.New(response.Error)
	}
	return response.Text, nil
}
