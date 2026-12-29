package agent

import (
	"cmp"
	"context"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.org/x/text/unicode/norm"
)

// SearchWorkspace is for the @ picker. ListWorkspace, exposed to models, stays
// single-directory. Return names relative to path, never file contents.
func SearchWorkspace(ctx context.Context, in Request, root int, path, query string) ([]string, bool, error) {
	const maxEntries, maxDirs, maxHits = 50000, 2048, 256
	fold := func(s string) string { return strings.ToLower(norm.NFC.String(s)) }
	needle := fold(strings.TrimSpace(query))
	if needle == "" || len(needle) > 512 || filepath.IsAbs(path) {
		return nil, false, errScope
	}
	pending := []string{"."}
	remaining := maxEntries
	until := time.Now().Add(2 * time.Second)
	var hits []string
	more := false
	// Breadth first so a large dependency tree cannot swallow all nearby hits.
	for i := 0; i < len(pending); i++ {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		if i >= maxDirs || remaining <= 0 || time.Now().After(until) {
			more = true
			break
		}
		sub := pending[i]
		current := path
		if i > 0 {
			current = filepath.Join(path, sub)
		}
		parent, _, err := workspaceParent(ctx, in, root, current, true)
		if err != nil {
			if i == 0 {
				return nil, false, err
			}
			more = true
			continue
		}
		dir, err := parent.Open(".")
		if err != nil {
			parent.Close()
			if i == 0 {
				return nil, false, errFile
			}
			more = true
			continue
		}
		entries, err := dir.ReadDir(remaining + 1)
		dir.Close()
		if err != nil && err != io.EOF {
			more = true
		}
		if len(entries) > remaining {
			more = true
			entries = entries[:remaining]
		}
		remaining -= len(entries)
		for _, entry := range entries {
			if ctx.Err() != nil || time.Now().After(until) {
				more = true
				break
			}
			name := entry.Name()
			if !visibleName(name) {
				continue
			}
			match := strings.Contains(fold(name), needle)
			if !match && !entry.IsDir() {
				continue
			}
			info, err := parent.Lstat(name)
			if err != nil {
				continue
			}
			rel := filepath.Join(sub, name)
			if info.IsDir() {
				if len(pending) < maxDirs {
					pending = append(pending, rel)
				} else {
					more = true
				}
				rel += "/"
			} else if !match || !singleFile(info) {
				continue
			}
			if match {
				hits = append(hits, rel)
			}
		}
		selected := stillSelected(parent)
		parent.Close()
		if !selected {
			return nil, false, errScope
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	rank := func(name string) int {
		base := fold(filepath.Base(name))
		if base == needle {
			return 0
		}
		if strings.HasPrefix(base, needle) {
			return 1
		}
		return 2
	}
	slices.SortFunc(hits, func(a, b string) int {
		return cmp.Or(cmp.Compare(rank(a), rank(b)), cmp.Compare(strings.Count(a, "/"), strings.Count(b, "/")), cmp.Compare(a, b))
	})
	return hits[:min(len(hits), maxHits)], more || len(hits) > maxHits, nil
}
