package workbench

import (
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"unicode/utf8"
)

// Store serializes mutations. A caller never receives references into a pending write.
type Store struct {
	scopeClock    atomic.Int64
	lastScopeEdit map[string]int
	mu            sync.Mutex
	lock          *os.File
	path          string
	raw           []byte
	db            *sql.DB
	dbRevision    int
	pictureIDs    map[string]bool
}

func lockStore(dir, name string) (*Store, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	lock, err := os.OpenFile(filepath.Join(dir, "workspace.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := lockWorkspace(lock); err != nil {
		lock.Close()
		return nil, errors.New("这个本地工作台正在使用中。请回到已打开的窗口。")
	}
	return &Store{lock: lock, path: filepath.Join(dir, name)}, nil
}

// Open provides the JSON-backed store used by test fixtures.
func Open(dir string) (*Store, error) {
	store, err := lockStore(dir, "workspace.json")
	if err != nil {
		return nil, err
	}
	if err := store.load(); err != nil {
		store.Close()
		return nil, err
	}
	return store, nil
}

func (s *Store) load() error {
	raw, err := os.ReadFile(s.path)
	if os.IsNotExist(err) {
		init := freshState()
		return s.commit(&init)
	}
	if err != nil {
		return err
	}
	var st State
	if !decodeDisk(raw, &st) {
		return errors.New("工作台文件无法解析，原文件已保留。")
	}
	if err := st.validate(); err != nil {
		return err
	}
	if st.recover() {
		return s.commit(&st)
	}
	s.raw = raw
	return nil
}

func (s *Store) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db != nil {
		s.db.Close()
		s.db = nil
	}
	if s.lock != nil {
		s.lock.Close()
		s.lock = nil
	}
}

func (s *Store) State() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.snapshot()
}

func (s *Store) snapshot() State {
	var state State
	// All three sources of raw bytes (open, bootstrap, mutation) validate before publishing.
	if err := json.Unmarshal(s.raw, &state); err != nil {
		panic("broken workspace snapshot invariant")
	}
	return state
}

// Reusing a write grant requires the entire scope to be unchanged. A
// relative picture link depends only on its original primary directory.
func (st *State) revokeScope(scope string, sameLocation func(*Chat) bool) {
	st.revokedScope = scope
	for i := range st.Chats {
		c := &st.Chats[i]
		if scope != "project/"+c.ProjectID && scope != "workspace/"+c.WorkspaceID && scope != "chat/"+c.ID {
			continue
		}
		moved := sameLocation == nil || !sameLocation(c)
		if moved && c.Origin != nil {
			c.OriginLocationRevoked = true
		}
		for j := range c.Turns {
			c.Turns[j].ScopeRevoked = true
			if moved {
				c.Turns[j].LocationRevoked = true
			}
		}
	}
}

func (s *Store) change(fn func(*State) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lock == nil {
		return errors.New("工作台已关闭")
	}
	next := s.snapshot()
	if err := fn(&next); err != nil {
		return err
	}
	if err := s.commit(&next); err != nil {
		return err
	}
	if next.revokedScope != "" {
		if s.lastScopeEdit == nil {
			s.lastScopeEdit = make(map[string]int)
		}
		s.lastScopeEdit[next.revokedScope] = next.Revision
		s.scopeClock.Store(int64(next.Revision))
	}
	return nil
}

func (s *Store) commit(next *State) error {
	if err := next.validate(); err != nil {
		return err
	}
	var pictures pictureCommit
	if s.db != nil {
		pictures = s.compactPictures(next)
	}
	next.Revision++
	raw, err := json.Marshal(next)
	if err != nil {
		return err
	}
	if s.db != nil {
		return s.saveDatabase(raw, next.Revision, pictures)
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.path), ".workspace-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(raw)
	if err == nil {
		err = tmp.Sync()
	}
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err = os.Rename(tmp.Name(), s.path); err != nil {
		return err
	}
	s.raw = raw
	return nil
}

// Record only the chosen project, never the open conversation or an unsent draft.
func (s *Store) SelectProject(id string) error {
	return s.change(func(st *State) error {
		if project := st.project(id); project == nil || project.Archived {
			return errors.New("找不到这个项目")
		}
		st.ActiveProject = id
		return nil
	})
}

func (s *Store) EditChat(id, action, title string) error {
	return s.change(func(st *State) error {
		c := st.chat(id)
		if c == nil {
			return errors.New("未找到对话")
		}
		switch action {
		case "rename":
			title = strings.TrimSpace(title)
			if !required(title, 120) {
				return errors.New("请输入 1 至 120 字的标题")
			}
			c.Title = title
		case "pin":
			c.Pinned = !c.Pinned
		case "archive", "restore":
			if c.running() {
				return errBusy
			}
			c.Archived = action == "archive"
			if c.Archived {
				st.revokeScope("chat/"+id, nil)
			}
		case "delete":
			if c.running() {
				return errors.New("请先停止回复")
			}
			st.Chats = slices.DeleteFunc(st.Chats, func(x Chat) bool { return x.ID == id })
			for i := range st.Cards {
				if st.Cards[i].ChatID == id {
					st.Cards[i].ChatID = ""
				}
			}
			for i := range st.Chats {
				if st.Chats[i].SourceID == id {
					st.Chats[i].SourceID = ""
				}
			}
		default:
			return errors.New("未知对话操作")
		}
		return nil
	})
}

var errCardConflict = errors.New("这项任务刚有其他修改，请重新打开后核对")

// Dragging changes only the stage. A chat may have been linked since the UI
// rendered the card, even if that request has not been acknowledged yet.
func (s *Store) MoveCard(id, stage string) (Card, error) {
	var updated Card
	if !validStage(stage) {
		return updated, errors.New("请选择有效的任务进度")
	}
	err := s.change(func(st *State) error {
		for i, c := range st.Cards {
			if c.ID != id {
				continue
			}
			if !st.liveScope(c.ProjectID, c.WorkspaceID) {
				return errors.New("任务所属的项目或工作区不可用")
			}
			c.Stage, c.Updated = stage, max(timestamp(), c.Updated+1)
			st.Cards[i], updated = c, c
			return nil
		}
		return errors.New("找不到卡片")
	})
	return updated, err
}

func (s *Store) SaveCard(c Card) (Card, error) { return s.SaveCardEdit(c, nil) }

// Merge an edit with the latest card inside the transaction. A different
// change to the same field must be resolved by the user.
func mergeCard(previous, current, edit Card) (Card, error) {
	if previous.ID != current.ID || previous.ProjectID != current.ProjectID {
		return Card{}, errCardConflict
	}
	// A stale editor must not undo a hide, nor can hiding undo a move.
	if previous.Hidden != edit.Hidden {
		current.Hidden = edit.Hidden
	}
	for _, f := range []struct {
		before, after string
		dest          *string
	}{
		{previous.Title, edit.Title, &current.Title}, {previous.Detail, edit.Detail, &current.Detail},
		{previous.Stage, edit.Stage, &current.Stage}, {previous.WorkspaceID, edit.WorkspaceID, &current.WorkspaceID},
		{previous.ChatID, edit.ChatID, &current.ChatID},
	} {
		if f.before == f.after {
			continue
		}
		if *f.dest != f.before && *f.dest != f.after {
			return Card{}, errCardConflict
		}
		*f.dest = f.after
	}
	return current, nil
}

func (s *Store) SaveCardEdit(c Card, previous *Card) (Card, error) {
	c.Title = strings.TrimSpace(c.Title)
	if !required(c.Title, 120) || !validStage(c.Stage) || utf8.RuneCountInString(c.Detail) > 5000 {
		return Card{}, errors.New("请检查卡片标题、内容长度和列名")
	}
	err := s.change(func(st *State) error {
		index := -1
		if c.ID != "" {
			index = slices.IndexFunc(st.Cards, func(old Card) bool { return old.ID == c.ID && old.ProjectID == c.ProjectID })
			if index < 0 {
				return errors.New("找不到这个项目中的卡片")
			}
			old := st.Cards[index]
			if previous != nil {
				merged, err := mergeCard(*previous, old, c)
				if err != nil {
					return err
				}
				c = merged
			} else if c.Updated != old.Updated {
				return errCardConflict
			}
			c.Updated = max(timestamp(), old.Updated+1)
		} else {
			if previous != nil {
				return errCardConflict
			}
			c.ID, c.Updated = newID(), timestamp()
		}
		if !st.liveScope(c.ProjectID, c.WorkspaceID) {
			return errors.New("请选择可用的项目和工作区")
		}
		if c.ChatID != "" {
			chat := st.chat(c.ChatID)
			if chat == nil || chat.ProjectID != c.ProjectID || chat.WorkspaceID != c.WorkspaceID {
				return errors.New("只能关联同一工作区的对话")
			}
		}
		if index < 0 {
			st.Cards = append(st.Cards, c)
		} else {
			st.Cards[index] = c
		}
		return nil
	})
	return c, err
}

func (s *Store) DeleteCard(id string) error {
	return s.change(func(st *State) error {
		before := len(st.Cards)
		st.Cards = slices.DeleteFunc(st.Cards, func(c Card) bool { return c.ID == id })
		if before == len(st.Cards) {
			return errors.New("找不到卡片")
		}
		return nil
	})
}
