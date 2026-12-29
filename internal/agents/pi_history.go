package agents

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"fewpeers/internal/agent"
)

const (
	maxPiSessionBytes   = 16 << 20
	maxPiSessionEntries = 50000
)

var errPiSessionEntryLimit = errors.New("Pi session entry limit reached")

// Pi replaces each path separator with a dash. This is not reversible, so
// directory selection is only a first filter: the session header must match.
func (m *Manager) piDirectory(folder string) (string, error) {
	if _, err := m.Folder("", folder); err != nil || !filepath.IsAbs(m.home) {
		return "", errResume
	}
	path := strings.NewReplacer("/", "-", "\\", "-", ":", "-").Replace(strings.TrimLeft(folder, "/\\"))
	return filepath.Join(m.home, ".pi", "agent", "sessions", "--"+path+"--"), nil
}

type piRecord struct {
	session agent.Session
	path    string
}

func (m *Manager) piHistory(ctx context.Context, folder, id, previousVersion string) ([]piRecord, bool, error) {
	if !m.Available("pi") {
		return nil, false, errMissing
	}
	base, err := m.piDirectory(folder)
	if err != nil {
		return nil, false, err
	}
	resolved, err := filepath.EvalSymlinks(base)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil || resolved != base {
		return nil, false, errResume
	}
	root, err := os.OpenRoot(base)
	if err != nil {
		return nil, false, errResume
	}
	defer root.Close()
	names, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return nil, false, errResume
	}
	var files []os.FileInfo
	limited := false
	for _, entry := range names {
		if ctx.Err() != nil {
			return nil, false, ctx.Err()
		}
		if !entry.Type().IsRegular() || !strings.HasSuffix(entry.Name(), ".jsonl") ||
			id != "" && !strings.HasSuffix(entry.Name(), "_"+id+".jsonl") {
			continue
		}
		info, err := entry.Info()
		if err != nil || info.Size() > maxPiSessionBytes {
			limited = true
			continue
		}
		if regularSessionFile(info) && info.Size() > 0 {
			files = append(files, info)
		}
	}
	slices.SortFunc(files, func(a, b os.FileInfo) int { return b.ModTime().Compare(a.ModTime()) })
	var records []piRecord
	budget := 128 << 20
	for _, info := range files {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		budget -= int(info.Size())
		if len(records) >= agent.MaxHistoryTitles || budget < 0 {
			limited = true
			break
		}
		file, err := root.Open(info.Name())
		if err != nil {
			limited = true
			continue
		}
		opened, err := file.Stat()
		if err != nil || !os.SameFile(info, opened) || !regularSessionFile(opened) {
			file.Close()
			limited = true
			continue
		}
		item, err := decodePiSession(ctx, io.LimitReader(file, info.Size()), folder, info.Name(), previousVersion, id != "")
		after, statErr := file.Stat()
		file.Close()
		if statErr != nil || !regularSessionFile(after) || info.Size() != after.Size() || !info.ModTime().Equal(after.ModTime()) {
			limited = true
			continue
		}
		if err != nil {
			// errResume filters files outside the expected format or folder.
			if err != errResume {
				limited = true
			}
			continue
		}
		if id != "" && item.NativeID != id {
			continue
		}
		item.Updated = info.ModTime().UnixMilli()
		records = append(records, piRecord{item, filepath.Join(base, info.Name())})
	}
	return records, limited, ctx.Err()
}

func (m *Manager) piRecord(ctx context.Context, folder, id, version, model, previousVersion string) (piRecord, error) {
	if !validID.MatchString(id) {
		return piRecord{}, errResume
	}
	if version != "" && !agent.ValidNativeCheckpoint("pi", version) {
		return piRecord{}, errConflict
	}
	records, _, err := m.piHistory(ctx, folder, id, previousVersion)
	if err != nil {
		return piRecord{}, err
	}
	if len(records) != 1 {
		return piRecord{}, errResume
	}
	record := records[0]
	if version != "" && !agent.MatchStoredCheckpoint("pi", version, record.session.Version) {
		return piRecord{}, errConflict
	}
	if model != "" && record.session.Target.Model != model {
		return piRecord{}, errProvider
	}
	return record, nil
}

type piEntry struct {
	Type, ID, ParentID, Provider, ModelID, Name string
	digest                                      [sha256.Size]byte
	Message                                     struct {
		Role, Provider, Model, StopReason string
		Content                           any
	}
}

func decodePiSession(ctx context.Context, reader io.Reader, folder, filename, previousVersion string, includeHistory bool) (agent.Session, error) {
	var item agent.Session
	scanner := bufio.NewScanner(reader)
	// Pi stores all base64 images for a message on one JSONL line.
	scanner.Buffer(make([]byte, 32<<10), maxPiSessionBytes)
	var header struct {
		Type, ID, Cwd string
		Version       int
	}
	if !scanner.Scan() || json.Unmarshal(scanner.Bytes(), &header) != nil || header.Type != "session" || header.Version != 3 ||
		!validID.MatchString(header.ID) || !strings.HasSuffix(filename, "_"+header.ID+".jsonl") || !validFolder(header.Cwd, folder) {
		if err := scanner.Err(); err != nil {
			return item, err
		}
		return item, errResume
	}
	// Reconstruct the active branch only. Follow parent IDs, never the
	// session header's parentSession filename or any path inside a message.
	entries := map[string]*piEntry{}
	var leaf *piEntry
	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return item, err
		}
		var entry piEntry
		if json.Unmarshal(scanner.Bytes(), &entry) != nil || !validID.MatchString(entry.ID) ||
			entries[entry.ID] != nil || entry.ParentID != "" && entries[entry.ParentID] == nil {
			if err := scanner.Err(); err != nil {
				return item, err
			}
			return item, errResume
		}
		if len(entries) >= maxPiSessionEntries {
			return item, errPiSessionEntryLimit
		}
		entry.digest = sha256.Sum256(scanner.Bytes())
		entries[entry.ID] = &entry
		leaf = &entry
	}
	if err := scanner.Err(); err != nil {
		return item, err
	}
	if leaf == nil {
		return item, errResume
	}
	var branch []*piEntry
	for cursor := leaf; cursor != nil; cursor = entries[cursor.ParentID] {
		branch = append(branch, cursor)
	}
	slices.Reverse(branch)
	item.NativeID = header.ID
	item.Target.Route = "pi"
	var visible visibleHistory
	var complete bool
	var firstQuestion string
	for _, entry := range branch {
		switch entry.Type {
		case "session_info":
			item.Title = clipped(entry.Name, 90)
		case "model_change":
			item.Target.Model = piModelID(object{"provider": entry.Provider, "id": entry.ModelID})
		case "message":
			msg := entry.Message
			if msg.Role != "assistant" && msg.Role != "user" {
				continue
			}
			var text strings.Builder
			var pictures []historyImage
			progress := msg.Role == "assistant" && msg.StopReason == "toolUse"
			if progress {
				visible.step(str(msg.Content))
			} else {
				text.WriteString(str(msg.Content))
			}
			for _, part := range arr(msg.Content) {
				switch block := obj(part); block["type"] {
				case "text":
					if progress {
						visible.step(str(block["text"]))
					} else {
						text.WriteString(str(block["text"]))
					}
				case "toolCall":
					if msg.Role == "assistant" {
						visible.tool("调用工具", str(block["name"]), "")
					}
				case "image":
					text.WriteString("〔图片〕")
					pictures = append(pictures, historyImage{mime: str(block["mimeType"]), data: str(block["data"])})
				}
			}
			body := text.String()
			complete = msg.Role == "assistant" && msg.StopReason == "stop"
			if msg.Role == "assistant" {
				item.Target.Model = piModelID(object{"provider": msg.Provider, "id": msg.Model})
			} else if firstQuestion == "" {
				firstQuestion = clipped(body, 90)
			}
			if includeHistory {
				visible.add(msg.Role, body, pictures...)
			}
		}
	}
	if firstQuestion == "" {
		return item, errResume
	}
	if item.Title == "" {
		item.Title = firstQuestion
	}
	// Do not decode or return pictures while discovering titles.
	if includeHistory {
		visible.store(&item, "Pi")
	}
	if complete && item.Target.Model != "" {
		// History affects the next prompt even when an entry is hidden in the
		// preview. Hash the original rows along the active branch in order.
		version := sha256.New()
		previousLeaf := agent.NativeCheckpointID(previousVersion)
		previousMatches := previousVersion == ""
		for _, entry := range branch {
			version.Write(entry.digest[:])
			if entry.ID == previousLeaf {
				previousMatches = agent.NativeCheckpoint(entry.ID, [sha256.Size]byte(version.Sum(nil))) == previousVersion
			}
		}
		if previousMatches {
			item.Version = agent.NativeCheckpoint(leaf.ID, [sha256.Size]byte(version.Sum(nil)))
		}
	}
	return item, nil
}
