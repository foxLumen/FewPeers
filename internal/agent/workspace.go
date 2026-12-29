package agent

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

var (
	errScope   = errors.New("该文件或目录不在允许范围内，已停止操作")
	errRefused = errors.New("未获本次操作授权，已停止")
	errFile    = errors.New("文件无法访问或已发生变化，请重新检查")
	errText    = errors.New("仅支持最多 8 万字的 UTF-8 文本")
)

func approve(ctx context.Context, in Request, title, detail string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if in.Approve == nil || !in.Approve(ctx, Approval{Title: title, Detail: detail}) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errRefused
	}
	return ctx.Err()
}

func visibleName(name string) bool {
	if !utf8.ValidString(name) || len(name) > 255 || strings.HasPrefix(strings.TrimSpace(name), ".") ||
		strings.TrimSpace(name) == "" || strings.ContainsAny(name, "/\\:") ||
		strings.IndexFunc(name, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) >= 0 {
		return false
	}
	name = strings.ToLower(strings.TrimSpace(name))
	switch name {
	case "credentials", "credentials.json", "auth.json", "secrets.json", "id_rsa", "id_ecdsa", "id_ed25519":
		return false
	}
	switch filepath.Ext(name) {
	case ".key", ".pem", ".p12", ".pfx", ".keychain", ".keychain-db", ".env":
		return false
	}
	return true
}

// Root numbers are one-based and never reveal the selected directory paths.
// A missing number denotes the primary folder. Only full access can address an
// absolute path, with a separate, local approval even for a read.
func workspaceParent(ctx context.Context, in Request, root int, path string, listing bool) (*os.Root, string, error) {
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	if !localFileSupport || path == "" || len(path) > 4096 || filepath.Clean(path) != path || (!listing && path == ".") || root < 0 {
		return nil, "", errScope
	}
	base := in.Folder
	if root > 1 {
		if root-2 >= len(in.Related) {
			return nil, "", errScope
		}
		base = in.Related[root-2]
	}
	absolute := filepath.IsAbs(path)
	if absolute {
		if in.Access() != "full" || root > 1 || path == "/" {
			return nil, "", errScope
		}
		if listing {
			base = path
		} else {
			base = filepath.Dir(path)
		}
	}
	if !filepath.IsAbs(base) || filepath.Clean(base) != base || (!absolute && base == "/") {
		return nil, "", errScope
	}
	if path != "." {
		for _, part := range strings.Split(strings.TrimPrefix(path, "/"), "/") {
			if !visibleName(part) {
				return nil, "", errScope
			}
		}
	}
	dir, leaf := base, filepath.Base(path)
	if !absolute {
		if listing {
			dir = filepath.Join(base, path)
		} else {
			dir = filepath.Join(base, filepath.Dir(path))
		}
	}
	parent, err := openDirectory(dir)
	return parent, leaf, err
}

// Walk each component without accepting symlinks, including in selected roots
// that may have changed since the project was last checked by the workbench.
func openDirectory(path string) (*os.Root, error) {
	if !localFileSupport || !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, errScope
	}
	if runtime.GOOS == "darwin" {
		// These are macOS system aliases, including the temporary directory.
		for _, prefix := range []string{"/var", "/tmp", "/etc"} {
			if path == prefix || strings.HasPrefix(path, prefix+"/") {
				path = "/private" + path
				break
			}
		}
	}
	parent, err := os.OpenRoot("/")
	if err != nil {
		return nil, errFile
	}
	if path == "/" {
		return parent, nil
	}
	for _, part := range strings.Split(strings.TrimPrefix(path, "/"), "/") {
		before, err := parent.Lstat(part)
		if err != nil || !before.IsDir() {
			parent.Close()
			return nil, errScope
		}
		next, err := parent.OpenRoot(part)
		parent.Close()
		if err != nil {
			return nil, errScope
		}
		after, err := next.Stat(".")
		if err != nil || !os.SameFile(before, after) {
			next.Close()
			return nil, errScope
		}
		parent = next
	}
	return parent, nil
}

// An open directory may have been moved outside the selected tree while
// waiting for approval. Check its current identity before using the handle.
func stillSelected(parent *os.Root) bool {
	fresh, err := openDirectory(parent.Name())
	if err != nil {
		return false
	}
	defer fresh.Close()
	before, err := parent.Stat(".")
	if err != nil {
		return false
	}
	after, err := fresh.Stat(".")
	return err == nil && os.SameFile(before, after)
}

func openSingleFile(root *os.Root, name string) (*os.File, os.FileInfo, error) {
	before, err := root.Lstat(name)
	if err != nil || !singleFile(before) {
		return nil, nil, errFile
	}
	file, err := root.OpenFile(name, textReadFlags, 0)
	if err != nil {
		return nil, nil, errFile
	}
	after, err := file.Stat()
	if err != nil || !singleFile(after) || !os.SameFile(before, after) {
		file.Close()
		return nil, nil, errFile
	}
	return file, after, nil
}

func readText(root *os.Root, name string, maxRunes int) (string, error) {
	return readTextVersion(root, name, maxRunes, "")
}

func matchesFile(file *os.File, expected os.FileInfo) bool {
	actual, err := file.Stat()
	return err == nil && singleFile(actual) && stamp(actual) == stamp(expected)
}

func readTextVersion(root *os.Root, name string, maxRunes int, expected string) (string, error) {
	file, actual, err := openSingleFile(root, name)
	if err != nil {
		return "", errFile
	}
	defer file.Close()
	if expected != "" && stamp(actual) != expected {
		return "", errFile
	}
	raw, err := io.ReadAll(io.LimitReader(file, int64(maxRunes*utf8.UTFMax+1)))
	if err != nil || !matchesFile(file, actual) {
		return "", errFile
	}
	body := string(raw)
	if !validText(body, maxRunes) {
		return "", errText
	}
	return body, nil
}

func validText(body string, maxRunes int) bool {
	return len(body) <= maxRunes*utf8.UTFMax && utf8.ValidString(body) && !strings.ContainsRune(body, 0) && utf8.RuneCountInString(body) <= maxRunes
}

// ReadWorkspacePDF is for user-selected attachments only. The extractor gets
// the open file, never a path to resolve or a directory to browse.
func ReadWorkspacePDF(ctx context.Context, in Request, root int, path string, extract func(context.Context, *os.File) (string, error)) (string, error) {
	if filepath.IsAbs(path) || !strings.EqualFold(filepath.Ext(path), ".pdf") || !safeName(filepath.Base(path)) {
		return "", errScope
	}
	parent, name, err := workspaceParent(ctx, in, root, path, false)
	if err != nil {
		return "", err
	}
	defer parent.Close()
	if !stillSelected(parent) {
		return "", errScope
	}
	file, before, err := openSingleFile(parent, name)
	if err != nil {
		return "", err
	}
	defer file.Close()
	if in.selectedFileStamp != "" && stamp(before) != in.selectedFileStamp {
		return "", errFile
	}
	if before.Size() <= 0 || before.Size() > 20<<20 {
		return "", errors.New("请选择非空 PDF 文件，最多 20 MB")
	}
	var header [5]byte
	if _, err := file.ReadAt(header[:], 0); err != nil || string(header[:]) != "%PDF-" {
		return "", errors.New("无法识别此 PDF 文件")
	}
	body, err := extract(ctx, file)
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err != nil {
		return "", err
	}
	// A reference also grants the desktop access to the path. Reject it if
	// the file or directory changed while the helper was extracting text.
	current, err := parent.Lstat(name)
	if err != nil || !singleFile(current) || stamp(before) != stamp(current) || !matchesFile(file, before) || !stillSelected(parent) {
		return "", errFile
	}
	if !validText(body, MaxFileRunes) || strings.TrimSpace(body) == "" {
		return "", errors.New("请选择可复制文字且不超过 8 万字的 PDF 文件")
	}
	return body, nil
}

// ReadWorkspaceFile reads a regular, non-linked text file from an authorized root.
func ReadWorkspaceFile(ctx context.Context, in Request, root int, path string) (string, error) {
	parent, name, err := workspaceParent(ctx, in, root, path, false)
	if err != nil {
		return "", err
	}
	defer parent.Close()
	if filepath.IsAbs(path) {
		if err := approve(ctx, in, "允许读取并提供给模型？", path); err != nil {
			return "", err
		}
	}
	if !stillSelected(parent) {
		return "", errScope
	}
	body, err := readTextVersion(parent, name, MaxFileRunes, in.selectedFileStamp)
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	return body, err
}

// BrowseWorkspace returns bounded relative names only. It never follows links.
func BrowseWorkspace(ctx context.Context, in Request, root int, path string) ([]string, bool, error) {
	parent, _, err := workspaceParent(ctx, in, root, path, true)
	if err != nil {
		return nil, false, err
	}
	defer parent.Close()
	if filepath.IsAbs(path) {
		if err := approve(ctx, in, "允许将目录清单提供给模型？", path); err != nil {
			return nil, false, err
		}
	}
	if !stillSelected(parent) {
		return nil, false, errScope
	}
	dir, err := parent.Open(".")
	if err != nil {
		return nil, false, errFile
	}
	defer dir.Close()
	entries, err := dir.ReadDir(257)
	if err != nil && err != io.EOF {
		return nil, false, errFile
	}
	var names []string
	for _, entry := range entries[:min(256, len(entries))] {
		if ctx.Err() != nil {
			return nil, false, ctx.Err()
		}
		if !visibleName(entry.Name()) {
			continue
		}
		info, err := parent.Lstat(entry.Name())
		if err != nil {
			continue
		}
		if info.IsDir() {
			names = append(names, entry.Name()+"/")
		} else if singleFile(info) {
			names = append(names, entry.Name())
		}
	}
	slices.Sort(names)
	return names, len(entries) > 256, nil
}

func ListWorkspace(ctx context.Context, in Request, root int, path string) (string, error) {
	names, more, err := BrowseWorkspace(ctx, in, root, path)
	if err != nil {
		return "", err
	}
	if more {
		names = append(names, "（只列出前 256 项中的可用内容）")
	}
	if len(names) == 0 {
		return "此目录没有可列出的内容", nil
	}
	return strings.Join(names, "\n"), nil
}

// Some files such as a PDF with an ASCII header can pass a UTF-8 check.
func textDocument(name, body string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".pdf", ".doc", ".docx", ".xlsx", ".xls", ".ppt", ".pptx", ".pages", ".numbers", ".keynote",
		".png", ".jpg", ".jpeg", ".gif", ".heic", ".webp", ".mp3", ".mp4", ".mov", ".wav",
		".zip", ".gz", ".tar", ".7z", ".db", ".sqlite", ".sqlite3":
		return false
	}
	return !strings.HasPrefix(body, "%PDF-") && !strings.HasPrefix(body, "PK\x03\x04")
}

// WriteWorkspaceFile stages writes inside the selected parent. Linking a new
// file is exclusive, so approval for creation can never become an overwrite.
func WriteWorkspaceFile(ctx context.Context, in Request, root int, path, text string) error {
	access := in.Access()
	if access == "readonly" {
		return errScope
	}
	if !validText(text, MaxFileRunes) {
		return errText
	}
	parent, name, err := workspaceParent(ctx, in, root, path, false)
	if err != nil {
		return err
	}
	defer parent.Close()
	before, err := parent.Lstat(name)
	create := errors.Is(err, os.ErrNotExist)
	if !create && (err != nil || !singleFile(before) || before.Mode().Perm()&0222 == 0) {
		return errFile
	}
	if !textDocument(name, text) {
		return errText
	}
	var original string
	if !create {
		original, err = readTextVersion(parent, name, MaxFileRunes, stamp(before))
		if err != nil {
			return err
		}
		if !textDocument(name, original) {
			return errText
		}
	}
	ordinary := slices.Contains([]string{".md", ".txt"}, strings.ToLower(filepath.Ext(name))) &&
		!slices.Contains([]string{"agents.md", "skill.md", "gemini.md", "claude.md", "cmakelists.txt", "requirements.txt"}, strings.ToLower(name))
	if access == "ask" || access == "full" || (access == "smart" && (!create || !ordinary)) {
		title := "允许覆盖文件？"
		if create {
			title = "允许创建文件？"
		}
		label := path
		if !filepath.IsAbs(path) {
			label = fmt.Sprintf("目录 %d · %s", max(root, 1), path)
		}
		if err := approve(ctx, in, title, label+"\n\n"+text); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !stillSelected(parent) {
		return errScope
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return errFile
	}
	tmp := ".fewpeers-" + hex.EncodeToString(nonce[:])
	file, err := parent.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return errFile
	}
	defer parent.Remove(tmp)
	_, writeErr := file.WriteString(text)
	if writeErr == nil && !create {
		writeErr = file.Chmod(before.Mode().Perm())
	}
	if writeErr == nil {
		writeErr = file.Sync()
	}
	closeErr := file.Close()
	if writeErr != nil || closeErr != nil {
		return errFile
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !stillSelected(parent) {
		return errScope
	}
	if create {
		if err := parent.Link(tmp, name); err != nil {
			return errFile
		}
		return nil
	}
	current, err := parent.Lstat(name)
	if err != nil || !singleFile(current) || !os.SameFile(before, current) ||
		before.Mode() != current.Mode() || before.Size() != current.Size() || !before.ModTime().Equal(current.ModTime()) {
		return errFile
	}
	// A same-size update may preserve the modification time. Check the bytes
	// approved by the user against the open file, not just the path metadata.
	body, err := readTextVersion(parent, name, MaxFileRunes, stamp(before))
	if err != nil || body != original || !stillSelected(parent) {
		return errFile
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := parent.Rename(tmp, name); err != nil {
		return errFile
	}
	return nil
}
