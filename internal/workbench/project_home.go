package workbench

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

// Compare absent reservations too. On the default Mac filesystem case
// and canonically equivalent spellings can designate the same directory.
func reservedDirectory(path string) string {
	return norm.NFD.String(cases.Fold().String(norm.NFD.String(filepath.Clean(path))))
}

// For explicitly selected paths on case-sensitive volumes, distinct
// existing directories remain valid even when their folded keys coincide.
func sameDirectory(a, b string) bool {
	if a == b {
		return true
	}
	if a == "" || b == "" {
		return false
	}
	left, errA := os.Stat(a)
	right, errB := os.Stat(b)
	if errA == nil && errB == nil {
		return os.SameFile(left, right)
	}
	return reservedDirectory(a) == reservedDirectory(b)
}

// Only a new desktop project opts into a managed directory. In particular,
// keep the original working directory when editing a legacy, folderless item.
func (s *Store) SaveDesktopProject(project Project, home string) (Project, error) {
	if project.ID != "" || project.Folder != "" || len(project.Related) > 0 || !required(strings.TrimSpace(project.Name), 80) || project.Archived || len(project.Workspaces) > 0 {
		return s.SaveProject(project)
	}
	failure := errors.New("无法在 ~/.fewpeers/projects 中创建项目，请检查权限或另选文件夹")
	home, err := canonicalDirectory(home)
	if err != nil {
		return Project{}, failure
	}
	root, err := os.OpenRoot(home)
	if err != nil {
		return Project{}, failure
	}
	defer func() { root.Close() }()
	for _, name := range []string{".fewpeers", "projects"} {
		if err := root.Mkdir(name, 0700); err != nil && !os.IsExist(err) {
			return Project{}, failure
		}
		info, err := root.Lstat(name)
		if err != nil || !info.IsDir() {
			return Project{}, failure
		}
		sub, err := root.OpenRoot(name)
		if err != nil {
			return Project{}, failure
		}
		root.Close()
		root = sub
		opened, err := root.Stat(".")
		if err != nil || !os.SameFile(info, opened) {
			return Project{}, failure
		}
	}
	base := strings.Trim(strings.Map(func(r rune) rune {
		if strings.ContainsRune("/\\:", r) || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return '-'
		}
		return r
	}, project.Name), " .-")
	if base == "" {
		base = "项目"
	}
	for len(base) > 220 {
		runes := []rune(base)
		base = string(runes[:len(runes)-1])
	}
	// A moved directory still belongs to its original project. Check before
	// mkdir so even a temporary recreation cannot revive an old grant.
	reserved := make(map[string]bool)
	for _, p := range s.State().Projects {
		reserved[reservedDirectory(p.Folder)] = true
		for _, w := range p.Workspaces {
			reserved[reservedDirectory(w.Folder)] = true
		}
		for _, folder := range p.Related {
			reserved[reservedDirectory(folder)] = true
		}
	}
	for i := 1; i <= 1000; i++ {
		name := base
		if i > 1 {
			name = fmt.Sprintf("%s (%d)", base, i)
		}
		project.Folder = filepath.Join(home, ".fewpeers", "projects", name)
		if reserved[reservedDirectory(project.Folder)] {
			continue
		}
		if err := root.Mkdir(name, 0700); os.IsExist(err) {
			continue
		} else if err != nil {
			return Project{}, failure
		}
		info, err := root.Lstat(name)
		current, check := os.Lstat(project.Folder)
		path, valid := canonicalDirectory(project.Folder)
		if err != nil || check != nil || valid != nil || path != project.Folder || !info.IsDir() || !os.SameFile(info, current) {
			return Project{}, failure
		}
		saved, err := s.SaveProject(project)
		if err != nil {
			if now, e := root.Lstat(name); e == nil && os.SameFile(info, now) {
				_ = root.Remove(name)
			}
		}
		return saved, err
	}
	return Project{}, failure
}
