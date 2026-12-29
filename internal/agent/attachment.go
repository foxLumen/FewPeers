package agent

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
)

func (file Material) Reference() bool { return file.Kind == "file" || file.Kind == "folder" }

func WorkspaceAttachment(ctx context.Context, req Request, root int, path string) (Material, error) {
	if filepath.IsAbs(path) || path == "." {
		return Material{}, errScope
	}
	parent, name, err := workspaceParent(ctx, req, root, path, false)
	if err != nil {
		return Material{}, err
	}
	defer parent.Close()
	info, err := parent.Lstat(name)
	if err != nil || !safeName(name) || !stillSelected(parent) {
		return Material{}, errFile
	}
	file := Material{Kind: "file", Path: filepath.Join(parent.Name(), name), Name: name, Stamp: stamp(info)}
	if info.IsDir() {
		file.Kind = "folder"
		return file, nil
	}
	if !singleFile(info) {
		return Material{}, errFile
	}
	// Pictures are a previewable, immutable input. All other files remain
	// references until the assistant explicitly requests the contents.
	var mime string
	switch strings.ToLower(filepath.Ext(name)) {
	case ".png":
		mime = "image/png"
	case ".jpg", ".jpeg":
		mime = "image/jpeg"
	case ".gif":
		mime = "image/gif"
	default:
		return file, nil
	}
	stream, actual, err := openSingleFile(parent, name)
	if err != nil {
		return Material{}, errFile
	}
	defer stream.Close()
	if stamp(actual) != file.Stamp || info.Size() > MaxImageBytes {
		return Material{}, errImage
	}
	raw, err := io.ReadAll(io.LimitReader(stream, MaxImageBytes+1))
	if err != nil || !matchesFile(stream, info) || !stillSelected(parent) {
		return Material{}, errFile
	}
	pic, err := Picture("data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(raw))
	pic.Name = name
	return pic, err
}

func (file Material) validReference() bool {
	return file.Reference() && file.Image == "" && file.Text == "" && file.Stamp != "" && len(file.Stamp) <= 128 &&
		filepath.IsAbs(file.Path) && filepath.Clean(file.Path) == file.Path && file.Path != "/" && filepath.Base(file.Path) == file.Name && visibleName(file.Name)
}

var errReferenceExpired = errors.New("附件的工作区授权已失效，请在当前工作区重新选择后发送")

// Recheck the exact root that supplied this pick, even when another root
// covers the same path. A move or removal permanently revokes the old pick.
func (file Material) CheckSource(req Request) error {
	src := file.Source
	if src == nil {
		return nil
	}
	if !file.Reference() || src.Revoked || src.ProjectID == "" || src.ProjectID != req.ProjectID ||
		src.WorkspaceID != req.WorkspaceID || src.Folder != req.Folder ||
		(src.Root != req.Folder && !slices.Contains(req.Related, src.Root)) ||
		!filepath.IsAbs(src.Root) || filepath.Dir(src.Root) == src.Root {
		return errReferenceExpired
	}
	rel, err := filepath.Rel(src.Root, file.Path)
	if err != nil || rel == "." || !filepath.IsLocal(rel) {
		return errReferenceExpired
	}
	return nil
}

func (file Material) CheckReference() error {
	if file.Source != nil && file.Source.Revoked {
		return errReferenceExpired
	}
	if !file.validReference() {
		return errScope
	}
	parent, err := openDirectory(filepath.Dir(file.Path))
	if err != nil {
		return err
	}
	defer parent.Close()
	info, err := parent.Lstat(file.Name)
	if err != nil || stamp(info) != file.Stamp || file.Kind == "folder" && !info.IsDir() || file.Kind == "file" && !singleFile(info) || !stillSelected(parent) {
		return errFile
	}
	return nil
}

// Every attachment is read-only, even in a full-access chat. The model
// addresses its ordinal, never the original local path or a sibling.
func ReadAttachment(ctx context.Context, req Request, index int, path string) (string, error) {
	if index < 1 || index > len(req.Files) || filepath.IsAbs(path) || path == "" || filepath.Clean(path) != path {
		return "", errScope
	}
	file := req.Files[index-1]
	if err := file.CheckSource(req); err != nil {
		return "", err
	}
	if err := file.CheckReference(); err != nil {
		return "", err
	}
	scope := Request{Folder: file.Path, Permission: "readonly"}
	if file.Kind == "file" {
		if path != "." {
			return "", errScope
		}
		scope.Folder = filepath.Dir(file.Path)
		scope.selectedFileStamp = file.Stamp
		path = file.Name
	}
	var output string
	var err error
	if file.Kind == "folder" {
		// Look up a possible child via the same no-follow traversal as file reads.
		directory := path == "."
		if !directory {
			parent, name, e := workspaceParent(ctx, scope, 1, path, false)
			if e != nil {
				return "", e
			}
			info, e := parent.Lstat(name)
			parent.Close()
			if e != nil {
				return "", errFile
			}
			directory = info.IsDir()
		}
		if directory {
			output, err = ListWorkspace(ctx, scope, 1, path)
			if err == nil {
				err = file.CheckReference()
			}
			return output, err
		}
	}
	if strings.EqualFold(filepath.Ext(path), ".pdf") {
		if req.ExtractPDF == nil {
			return "", errors.New("此客户端无法读取 PDF")
		}
		output, err = ReadWorkspacePDF(ctx, scope, 1, path, req.ExtractPDF)
	} else {
		output, err = ReadWorkspaceFile(ctx, scope, 1, path)
		if err == nil && !textDocument(path, output) {
			return "", errText
		}
	}
	if err != nil {
		return "", err
	}
	if err := file.CheckReference(); err != nil {
		return "", err
	}
	return output, nil
}

func HasReferences(files []Material) bool {
	for _, f := range files {
		if f.Reference() {
			return true
		}
	}
	return false
}

func ReferenceLabel(i int, file Material) string {
	kind := "文件"
	if file.Kind == "folder" {
		kind = "文件夹"
	}
	return fmt.Sprintf("\n%d. %s %q（使用 read_attachment，path 从 . 开始）", i+1, kind, file.Name)
}

// Validation during ingestion and before dispatch may touch the filesystem.
// Loading history uses CheckFiles alone so detached drives never lock out chats.
func ValidateAttachments(files []Material) error {
	if err := CheckFiles(files); err != nil {
		return err
	}
	for _, file := range files {
		if file.Reference() {
			if err := file.CheckReference(); err != nil {
				return err
			}
		}
		if file.Kind == "image" {
			if _, err := Picture(file.Image); err != nil {
				return err
			}
		}
	}
	return nil
}
