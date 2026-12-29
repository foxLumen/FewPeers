package workbench

import (
	"errors"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"fewpeers/internal/agent"
)

var nativeIDPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._:@-]{0,180}$`)

// ValidHistoryPreview applies even to read-only previews that cannot resume.
// Only a private snapshot may supply a local image handle.
func ValidHistoryPreview(item agent.Session) bool {
	return validHistoryMessages(item.Messages, item.Details, false)
}

func validHistoryMessages(messages []agent.Message, details []agent.HistoryDetail, stored bool) bool {
	if len(messages) > 512 {
		return false
	}
	remaining := historyBudget
	for _, message := range messages {
		remaining -= utf8.RuneCountInString(message.Content)
		if remaining < 0 || (message.Role != "user" && message.Role != "assistant") || message.Content == "" {
			return false
		}
	}
	var pictures []agent.Material
	last, steps, budget := -1, 0, agent.MaxHistoryStepText
	for _, d := range details {
		if d.Index <= last || d.Index >= len(messages) || d.Missing < 0 || len(pictures)+len(d.Pictures) > agent.MaxFiles {
			return false
		}
		last = d.Index
		for _, step := range d.Steps {
			steps++
			budget -= utf8.RuneCountInString(step)
			if steps > agent.MaxHistorySteps || budget < 0 || strings.TrimSpace(step) == "" || strings.ContainsRune(step, 0) {
				return false
			}
		}
		for _, picture := range d.Pictures {
			if picture.Kind != "image" {
				return false
			}
			pictures = append(pictures, picture)
		}
	}
	if stored {
		return agent.CheckStoredFiles(pictures) == nil
	}
	return agent.CheckFiles(pictures) == nil
}

func usableOrigin(item agent.Session, stored bool) bool {
	return checkTarget(item.Target) == nil && !agent.IsAPI(item.Target.Route) && nativeIDPattern.MatchString(item.NativeID) &&
		required(item.Title, 120) && required(item.Version, 512) && validHistoryMessages(item.Messages, item.Details, stored)
}

// Old snapshots can be displayed without a login. Only a fresh read of an
// untouched origin may bind it to the verified account. Pi owns its login.
var errHistoryProgress = errors.New("无法核对原会话的进度，请引用所需内容新开对话")

func checkResume(target agent.Target, version string) error {
	if needsVerifiedLogin(target) {
		return errors.New("无法核对原会话的登录，请从「找对话」重新打开原会话，或引用到新对话")
	}
	if !agent.ValidNativeCheckpoint(target.Route, version) {
		return errHistoryProgress
	}
	return nil
}

// The live checkpoint belongs to the last completed reply, or to the
// imported origin if the user has not received a local answer yet.
type importBinding struct {
	chat   *Chat
	target agent.Target
}

// A native reader returns the verified login independently of the user's
// enabled slots. Only a new import or an untouched origin can use the named
// slot for that same login. Local replies keep their original connection.
func (st *State) historyTarget(t agent.Target, allowNamed bool) (agent.Target, error) {
	if st.Linked(t) && st.HasAccount(t) {
		return t, nil
	}
	if allowNamed && t.LoginID != "" {
		named := t.NativeLogin()
		if st.Linked(named) && st.HasAccount(named) {
			return named, nil
		}
	}
	return t, errors.New("这个 Agent 未启用原会话的账号，请检查设置或引用到新对话")
}

// Inspect the binding on preview, then check again in the import transaction.
func (s *Store) CheckImport(projectID string, item agent.Session) error {
	_, err := s.PreviewImport(projectID, "", item)
	return err
}

func (s *Store) PreviewImport(projectID, workspace string, item agent.Session) (agent.Target, error) {
	state := s.State()
	binding, err := state.checkImport(projectID, workspace, item)
	if err != nil {
		return item.Target, err
	}
	return binding.target, nil
}

func (st *State) checkImport(projectID, workspace string, item agent.Session) (*importBinding, error) {
	if !usableOrigin(item, false) {
		return nil, errHistoryProgress
	}
	if err := checkResume(item.Target, item.Version); err != nil {
		return nil, err
	}
	if !st.liveScope(projectID, workspace) {
		return nil, errors.New("未找到对应项目")
	}
	for i := range st.Chats {
		c := &st.Chats[i]
		if !usesSession(c, item) {
			continue
		}
		if c.ProjectID != projectID || c.WorkspaceID != workspace || c.Archived {
			return nil, errors.New("此会话已在另一工作区打开或已归档")
		}
		if c.running() {
			return nil, errBusy
		}
		var version string
		var author agent.Target
		var modelUsed string
		if c.Origin != nil && c.Origin.NativeID == item.NativeID && c.Origin.Target.Route == item.Target.Route {
			author, version = c.Origin.Target, c.Origin.Version
		}
		// A candidate or a judge in a group must never reopen the group as a
		// single native session. Doing so might silently send to extra providers.
		for i := range c.Turns {
			t := &c.Turns[i]
			if len(t.Replies) != 1 || t.Judge != nil {
				return nil, errors.New("这条原生记录参与了多方回答或评审。请引用到新对话，避免向整组发送。")
			}
			r := &t.Replies[0]
			if r.Status != "done" {
				continue
			}
			if r.Target.Route != item.Target.Route || r.NativeID != item.NativeID {
				return nil, errors.New("本地对话已切换原生会话，请引用到新对话")
			}
			author, version, modelUsed = r.Target, r.NativeVersion, r.sessionModel()
		}
		if !agent.MatchStoredCheckpoint(item.Target.Route, version, item.Version) {
			return nil, errors.New("原会话和本地记录进度不同，请引用所需内容新开对话")
		}
		if login := author.NativeLogin().AccountID; login != item.Target.NativeLogin().AccountID {
			if login != "" {
				return nil, errors.New("原会话使用了另一个登录，请切回原账号，或引用到新对话")
			}
			if len(c.Turns) > 0 {
				return nil, errors.New("旧记录未保存回答者的登录，无法确认是同一账号，请引用到新对话")
			}
		}
		if author.Route == "pi" {
			model, err := piResumeModel(author.Model, modelUsed)
			if err != nil || model != item.Target.Model {
				return nil, errors.New("原 Pi 会话的服务与型号不一致，请引用到新对话")
			}
		}
		untouched := len(c.Turns) == 0
		if author.Route == "codex" && item.Target.Model != "" {
			if author.Model != "" && author.Model != item.Target.Model ||
				modelUsed != "" && modelUsed != item.Target.Model {
				return nil, errors.New("原 Codex 会话的型号已变化，请引用到新对话")
			}
			if untouched {
				author.Model = item.Target.Model
			}
		}
		if untouched && author.NativeLogin().AccountID == "" {
			author.AccountID, author.LoginID = item.Target.AccountID, item.Target.LoginID
		}
		target, err := st.historyTarget(author, untouched)
		return &importBinding{chat: c, target: target}, err
	}
	target, err := st.historyTarget(item.Target, true)
	return &importBinding{target: target}, err
}

func (s *Store) Import(projectID string, item agent.Session) (Chat, error) {
	st := s.State()
	folder, _, err := st.ResolveWorkspace(projectID, "")
	if err != nil {
		return Chat{}, err
	}
	return s.ImportFromFolder(projectID, "", folder, item, nil)
}
func (s *Store) ImportFromFolder(projectID, workspace, original string, item agent.Session, expected *agent.Target) (Chat, error) {
	var opened Chat
	// The commit may replace each picture list with compact references.
	item.Details = slices.Clone(item.Details)
	err := s.change(func(st *State) error {
		if folder, _, err := st.ResolveWorkspace(projectID, workspace); err != nil || folder != original {
			return errors.New("工作目录已变更，请重新选择原会话")
		}
		binding, err := st.checkImport(projectID, workspace, item)
		if err != nil {
			return err
		}
		if expected != nil && binding.target != *expected {
			return errors.New("原会话的账号设置已变化，请刷新预览后再继续，或引用到新对话")
		}
		if binding.chat != nil {
			opened = *binding.chat
			if origin := opened.Origin; origin != nil && len(opened.Turns) == 0 {
				sameLogin := origin.Target.NativeLogin().AccountID == binding.target.NativeLogin().AccountID
				origin.Target = binding.target
				origin.Title, origin.Updated = item.Title, item.Updated
				if len(origin.Messages) == 0 && (len(item.Messages) > 0 || item.Preview != "") {
					origin.Messages, origin.Truncated, origin.Preview = item.Messages, item.Truncated, item.Preview
					origin.Details = item.Details
				} else if sameLogin && slices.Equal(origin.Messages, item.Messages) {
					origin.Details = s.refreshHistoryPictures(origin.Details, item.Details)
				}
			}
			return nil
		}
		item.Target = binding.target
		opened = Chat{ID: newID(), ProjectID: projectID, WorkspaceID: workspace, Title: strings.TrimSpace(item.Title), Updated: timestamp(), Origin: &item, Turns: []Turn{}}
		st.Chats = append(st.Chats, opened)
		return nil
	})
	if err != nil {
		return Chat{}, err
	}
	return opened, nil
}

func (s *Store) refreshHistoryPictures(prior, replay []agent.HistoryDetail) []agent.HistoryDetail {
	var refreshed []agent.HistoryDetail
	for _, row := range replay {
		i, found := slices.BinarySearchFunc(prior, row.Index, func(d agent.HistoryDetail, index int) int {
			return d.Index - index
		})
		if !found || !restoresHistoryPictures(prior[i], row) {
			continue
		}
		if refreshed == nil {
			refreshed = slices.Clone(prior)
		}
		refreshed[i].Pictures, refreshed[i].Missing = row.Pictures, row.Missing
	}
	if refreshed == nil {
		return prior
	}
	// Different messages can recover images on different reads. Keep the
	// combined snapshot within the same image limits as a single replay.
	var pictures []agent.Material
	for _, row := range refreshed {
		for _, picture := range row.Pictures {
			if picture.ImageID != "" {
				data, err := s.readPicture(picture.ImageID)
				if err != nil {
					return prior
				}
				picture.Image, picture.ImageID = data, ""
			}
			pictures = append(pictures, picture)
		}
	}
	if agent.CheckFiles(pictures) != nil {
		return prior
	}
	return refreshed
}

// A replay can report missing images without identifying their positions.
// Trust a supplementation only when the image count is stable and the
// new ordered list demonstrably contains every previously saved picture.
func restoresHistoryPictures(prior, replay agent.HistoryDetail) bool {
	added := len(replay.Pictures) - len(prior.Pictures)
	if added <= 0 || prior.Missing-added != replay.Missing {
		return false
	}
	matched := 0
	for _, picture := range replay.Pictures {
		if matched == len(prior.Pictures) {
			return true
		}
		old := prior.Pictures[matched]
		id := old.ImageID
		if id == "" {
			id = pictureID(old.Image)
		}
		if id == pictureID(picture.Image) {
			matched++
		}
	}
	return matched == len(prior.Pictures)
}

func usesSession(c *Chat, item agent.Session) bool {
	match := func(t agent.Target, id string) bool { return t.Route == item.Target.Route && id == item.NativeID }
	if c.Origin != nil && match(c.Origin.Target, c.Origin.NativeID) {
		return true
	}
	for _, turn := range c.Turns {
		for _, r := range turn.replies() {
			if match(r.Target, r.NativeID) {
				return true
			}
		}
	}
	return false
}

// FindOpenSession only publishes local IDs, never the external thread ID.
func (st *State) FindOpenSession(projectID, workspace string, item agent.Session) string {
	for i, c := range st.Chats {
		if c.ProjectID == projectID && c.WorkspaceID == workspace && usesSession(&st.Chats[i], item) {
			return c.ID
		}
	}
	return ""
}
