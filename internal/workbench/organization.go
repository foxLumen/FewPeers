package workbench

import (
	"errors"
	"slices"
	"strings"

	"fewpeers/internal/agent"
)

// A reference keeps only what the user can see; unlike Origin it cannot resume
// a native thread in a different folder.
type Reference struct {
	Details   []agent.HistoryDetail `json:"details,omitempty"`
	Target    agent.Target          `json:"target"`
	Title     string                `json:"title"`
	Preview   string                `json:"preview,omitempty"`
	Messages  []agent.Message       `json:"messages,omitempty"`
	Truncated bool                  `json:"truncated,omitempty"`
}

func (st *State) liveScope(projectID, workspaceID string) bool {
	p := st.project(projectID)
	if p == nil || p.Archived {
		return false
	}
	if workspaceID == "" {
		return true
	}
	w := p.workspace(workspaceID)
	return w != nil && !w.Archived
}

// Revocation belongs to the same transaction as the scope edit. Moving
// a chat back, or re-adding a removed root, must not re-authorize a turn.
func (st *State) revokeDetachedReferences(projectID string) {
	p := st.project(projectID)
	for i := range st.Chats {
		c := &st.Chats[i]
		if c.ProjectID != projectID {
			continue
		}
		location := agent.Request{ProjectID: c.ProjectID, WorkspaceID: c.WorkspaceID, Folder: p.Folder, Related: p.Related}
		if w := p.workspace(c.WorkspaceID); w != nil {
			location.Folder = w.Folder
		}
		live := st.liveScope(c.ProjectID, c.WorkspaceID)
		for _, turn := range c.Turns {
			for _, file := range turn.Files {
				if file.Source != nil && (!live || file.CheckSource(location) != nil) {
					file.Source.Revoked = true
				}
			}
		}
	}
}
func (st *State) busyScope(projectID, workspaceID string) bool {
	for _, c := range st.Chats {
		if c.ProjectID == projectID && (workspaceID == "" || c.WorkspaceID == workspaceID) && c.running() {
			return true
		}
	}
	return false
}

func bound(c *Chat) bool {
	if c.Origin != nil {
		return true
	}
	for i := range c.Turns {
		for _, r := range c.Turns[i].replies() {
			if r.NativeID != "" {
				return true
			}
		}
	}
	return false
}

func (st *State) checkFolder(projectID, workspaceID, folder string) error {
	if folder == "" {
		return nil
	}
	for _, p := range st.Projects {
		if sameDirectory(p.Folder, folder) && (p.ID != projectID || workspaceID != "") {
			return errors.New("这个文件夹已是其他项目的主工作区")
		}
		for _, w := range p.Workspaces {
			if sameDirectory(w.Folder, folder) && (p.ID != projectID || w.ID != workspaceID) {
				return errors.New("这个文件夹已关联到其他工作区")
			}
		}
	}
	for i, c := range st.Chats {
		if c.ProjectID == projectID && c.WorkspaceID == workspaceID && bound(&st.Chats[i]) {
			return errors.New("这里有原生会话。请添加新的工作区，再移动需要的对话")
		}
	}
	return nil
}

func (s *Store) SaveProject(p Project) (Project, error) {
	p.Name = strings.TrimSpace(p.Name)
	if !required(p.Name, 80) {
		return Project{}, errors.New("请输入 1 至 80 字的项目名")
	}
	if p.Archived || len(p.Workspaces) != 0 || len(p.Related) > 16 || len(p.Related) > 0 && p.Folder == "" {
		return Project{}, errors.New("请先选主目录，再选择最多 16 个关联目录")
	}
	if p.Folder != "" {
		var err error
		p.Folder, err = canonicalDirectory(p.Folder)
		if err != nil {
			return Project{}, err
		}
	}
	p.Related = slices.Clone(p.Related)
	seen := []string{p.Folder}
	for i, folder := range p.Related {
		path, err := canonicalDirectory(folder)
		if err != nil {
			return Project{}, err
		}
		if slices.ContainsFunc(seen, func(other string) bool { return sameDirectory(other, path) }) {
			return Project{}, errors.New("请移除重复的文件夹")
		}
		seen = append(seen, path)
		p.Related[i] = path
	}
	err := s.change(func(st *State) error {
		if p.ID == "" {
			p.ID = newID()
			if err := st.checkFolder(p.ID, "", p.Folder); err != nil {
				return err
			}
			st.Projects = append(st.Projects, p)
			return nil
		}
		current := st.project(p.ID)
		if current == nil || current.Archived {
			return errors.New("项目不存在或已归档")
		}
		if current.Folder != p.Folder || !slices.Equal(current.Related, p.Related) {
			st.revokeScope("project/"+p.ID, func(c *Chat) bool {
				return c.WorkspaceID != "" || current.Folder == p.Folder
			})
			if st.busyScope(p.ID, "") {
				return errBusy
			}
			if current.Folder != p.Folder {
				if p.Folder == "" {
					return errors.New("请选择新的主目录")
				}
				if err := st.checkFolder(p.ID, "", p.Folder); err != nil {
					return err
				}
			}
		}
		p.Workspaces = current.Workspaces
		*current = p
		st.revokeDetachedReferences(p.ID)
		return nil
	})
	return p, err
}

func (s *Store) SaveWorkspace(projectID string, w Workspace) (Workspace, error) {
	w.Name = strings.TrimSpace(w.Name)
	if w.Archived || !required(w.Name, 80) {
		return Workspace{}, errors.New("请输入 1 至 80 字的工作区名称")
	}
	path, err := canonicalDirectory(w.Folder)
	if err != nil {
		return Workspace{}, err
	}
	w.Folder = path
	err = s.change(func(st *State) error {
		p := st.project(projectID)
		if p == nil || p.Archived {
			return errors.New("找不到可用的项目")
		}
		for _, other := range p.Workspaces {
			if other.ID != w.ID && other.Name == w.Name {
				return errors.New("此项目下已有同名工作区")
			}
		}
		if w.ID == "" {
			w.ID = newID()
			if err := st.checkFolder(projectID, w.ID, w.Folder); err != nil {
				return err
			}
			p.Workspaces = append(p.Workspaces, w)
			return nil
		}
		item := p.workspace(w.ID)
		if item == nil || item.Archived {
			return errors.New("工作区不存在或已归档")
		}
		if w.Folder != item.Folder {
			st.revokeScope("workspace/"+w.ID, nil)
			if st.busyScope(projectID, w.ID) {
				return errBusy
			}
			if err := st.checkFolder(projectID, w.ID, w.Folder); err != nil {
				return err
			}
		}
		*item = w
		st.revokeDetachedReferences(projectID)
		return nil
	})
	return w, err
}

func (s *Store) EditProject(id, action string) error { return s.editScope(id, "", action) }
func (s *Store) EditWorkspace(project, id, action string) error {
	if id == "" {
		return errors.New("请在项目设置中管理主工作区")
	}
	return s.editScope(project, id, action)
}
func (s *Store) editScope(project, id, action string) error {
	return s.change(func(st *State) error {
		p := st.project(project)
		if p == nil {
			return errors.New("找不到项目")
		}
		if st.busyScope(project, id) {
			return errBusy
		}
		archived := &p.Archived
		if id != "" {
			w := p.workspace(id)
			if w == nil {
				return errors.New("找不到工作区")
			}
			archived = &w.Archived
		}
		switch action {
		case "archive", "restore":
			*archived = action == "archive"
			if *archived {
				scope := "project/" + project
				if id != "" {
					scope = "workspace/" + id
				}
				st.revokeScope(scope, nil)
				st.revokeDetachedReferences(project)
			}
		case "delete":
			// Remove only local records with matching ownership. No filesystem access.
			inScope := func(proj, space string) bool { return proj == project && (id == "" || space == id) }
			st.Cards = slices.DeleteFunc(st.Cards, func(c Card) bool { return inScope(c.ProjectID, c.WorkspaceID) })
			st.ModelRules = slices.DeleteFunc(st.ModelRules, func(r ModelRule) bool { return inScope(r.ProjectID, r.WorkspaceID) })
			st.Extensions = slices.DeleteFunc(st.Extensions, func(ext agent.Extension) bool { return inScope(ext.ProjectID, ext.WorkspaceID) })
			st.Chats = slices.DeleteFunc(st.Chats, func(c Chat) bool { return inScope(c.ProjectID, c.WorkspaceID) })
			for i, c := range st.Chats {
				if c.SourceID != "" && st.chat(c.SourceID) == nil {
					st.Chats[i].SourceID = ""
				}
			}
			if id == "" {
				st.Projects = slices.DeleteFunc(st.Projects, func(x Project) bool { return x.ID == project })
			} else {
				p.Workspaces = slices.DeleteFunc(p.Workspaces, func(x Workspace) bool { return x.ID == id })
			}
		default:
			return errors.New("未知操作")
		}
		if id == "" && action != "restore" {
			index := slices.IndexFunc(st.Projects, func(x Project) bool { return !x.Archived })
			if index < 0 {
				return errors.New("请至少保留一个可用项目，可以先新建一个")
			}
			if st.ActiveProject == project {
				st.ActiveProject = st.Projects[index].ID
			}
		}
		return nil
	})
}

func (s *Store) MoveChat(id, project, workspace string, detach bool) error {
	return s.change(func(st *State) error {
		c := st.chat(id)
		if c == nil || c.Archived {
			return errors.New("请先打开可用的对话")
		}
		if c.running() {
			return errBusy
		}
		if c.ProjectID == project && c.WorkspaceID == workspace {
			return nil
		}
		if _, _, err := st.resolveWorkspace(project, workspace); err != nil {
			return err
		}
		if bound(c) {
			if !detach {
				return errors.New("原生会话绑定了之前的目录，移动后只能作为本地记录继续")
			}
			if origin := c.Origin; origin != nil {
				c.Reference = &Reference{
					Target: origin.Target, Title: origin.Title, Preview: origin.Preview,
					Messages: origin.Messages, Details: origin.Details, Truncated: origin.Truncated,
				}
				c.Origin = nil
			}
			for i := range c.Turns {
				for _, r := range c.Turns[i].replies() {
					r.NativeID = ""
					r.NativeVersion = ""
					r.NativeModel = ""
				}
			}
		}
		if project != c.ProjectID {
			c.SourceID = ""
			for i := range st.Chats {
				if st.Chats[i].SourceID == id {
					st.Chats[i].SourceID = ""
				}
			}
		}
		st.revokeScope("chat/"+id, nil)
		c.ProjectID, c.WorkspaceID = project, workspace
		st.revokeDetachedReferences(project)
		for i := range st.Cards {
			card := &st.Cards[i]
			if card.ChatID == id {
				card.ProjectID, card.WorkspaceID = project, workspace
			}
		}
		return nil
	})
}
