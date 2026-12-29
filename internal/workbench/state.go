// Package workbench owns persistent user-facing conversations independent of any one agent.
package workbench

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"fewpeers/internal/agent"
)

const formatVersion = 1

type State struct {
	// Published only after this transaction commits. Not persisted.
	revokedScope  string
	AgentLinks    map[string][]string `json:"agentLinks,omitempty"`
	ModelRules    []ModelRule         `json:"modelRules,omitempty"`
	Preferences   Preferences         `json:"preferences"`
	Extensions    []agent.Extension   `json:"extensions,omitempty"`
	Accounts      []Account           `json:"accounts,omitempty"`
	ActiveProject string              `json:"activeProject,omitempty"`
	Models        map[string]string   `json:"models,omitempty"`
	Default       *agent.Target       `json:"default,omitempty"`
	Version       int                 `json:"version"`
	Revision      int                 `json:"revision"`
	Projects      []Project           `json:"projects"`
	Chats         []Chat              `json:"chats"`
	Cards         []Card              `json:"cards"`
}

type Project struct {
	Related    []string    `json:"related,omitempty"`
	Workspaces []Workspace `json:"workspaces,omitempty"`
	Archived   bool        `json:"archived,omitempty"`
	ID         string      `json:"id"`
	Name       string      `json:"name"`
	Folder     string      `json:"folder,omitempty"`
}

type Chat struct {
	OriginLocationRevoked bool           `json:"originLocationRevoked,omitempty"`
	Reference             *Reference     `json:"reference,omitempty"`
	WorkspaceID           string         `json:"workspaceID,omitempty"`
	Archived              bool           `json:"archived,omitempty"`
	ID                    string         `json:"id"`
	ProjectID             string         `json:"projectID"`
	Title                 string         `json:"title"`
	Updated               int64          `json:"updated"`
	Pinned                bool           `json:"pinned"`
	SourceID              string         `json:"sourceID,omitempty"`
	Origin                *agent.Session `json:"origin,omitempty"`
	Turns                 []Turn         `json:"turns"`
}

type Turn struct {
	ScopeRevoked    bool             `json:"scopeRevoked,omitempty"`
	LocationRevoked bool             `json:"locationRevoked,omitempty"`
	Permission      string           `json:"permission,omitempty"`
	ExtraJudges     []Reply          `json:"extraJudges,omitempty"`
	ExtraRequested  []agent.Target   `json:"extraRequested,omitempty"`
	PriorUsage      []Attempt        `json:"priorUsage,omitempty"`
	ID              string           `json:"id"`
	Prompt          string           `json:"prompt"`
	At              int64            `json:"at"`
	Context         string           `json:"context,omitempty"`
	Files           []agent.Material `json:"files,omitempty"`
	Replies         []Reply          `json:"replies"`
	Criteria        string           `json:"criteria,omitempty"`
	RequestedJudge  *agent.Target    `json:"requestedJudge,omitempty"`
	Judge           *Reply           `json:"judge,omitempty"`
}

type Reply struct {
	DisplayOnly   bool             `json:"displayOnly,omitempty"`
	At            int64            `json:"at,omitempty"`
	Metrics       agent.Metrics    `json:"metrics"`
	Backup        *retryBackup     `json:"backup,omitempty"`
	ID            string           `json:"id"`
	Target        agent.Target     `json:"target"`
	ModelUsed     string           `json:"modelUsed,omitempty"`
	NativeID      string           `json:"nativeID,omitempty"`
	NativeVersion string           `json:"nativeVersion,omitempty"`
	NativeModel   string           `json:"nativeModel,omitempty"`
	Status        string           `json:"status"`
	Text          string           `json:"text"`
	Error         string           `json:"error,omitempty"`
	Actions       []string         `json:"actions,omitempty"`
	Documents     []agent.Material `json:"documents,omitempty"`
	InputTokens   int              `json:"inputTokens,omitempty"`
	OutputTokens  int              `json:"outputTokens,omitempty"`
}

type Card struct {
	Hidden      bool   `json:"hidden,omitempty"`
	WorkspaceID string `json:"workspaceID,omitempty"`
	ID          string `json:"id"`
	ProjectID   string `json:"projectID"`
	ChatID      string `json:"chatID,omitempty"`
	Title       string `json:"title"`
	Detail      string `json:"detail"`
	Stage       string `json:"stage"`
	Updated     int64  `json:"updated"`
}

func freshState() State {
	return State{Version: formatVersion, Projects: []Project{{ID: newID(), Name: "我的空间"}}, Chats: []Chat{}, Cards: []Card{}}
}

func newID() string {
	var id [16]byte
	rand.Read(id[:])
	return hex.EncodeToString(id[:])
}

func timestamp() int64 { return time.Now().UnixMilli() }

func required(s string, limit int) bool {
	return strings.TrimSpace(s) != "" && utf8.RuneCountInString(s) <= limit && !strings.ContainsRune(s, 0)
}

func (s *State) project(id string) *Project {
	for i := range s.Projects {
		if s.Projects[i].ID == id {
			return &s.Projects[i]
		}
	}
	return nil
}

func (s *State) chat(id string) *Chat {
	for i := range s.Chats {
		if s.Chats[i].ID == id {
			return &s.Chats[i]
		}
	}
	return nil
}

func (turn *Turn) replies() []*Reply {
	out := make([]*Reply, 0, len(turn.Replies)+1)
	for i := range turn.Replies {
		out = append(out, &turn.Replies[i])
	}
	if turn.Judge != nil {
		out = append(out, turn.Judge)
	}
	for i := range turn.ExtraJudges {
		out = append(out, &turn.ExtraJudges[i])
	}
	return out
}

func (c *Chat) running() bool {
	for i := range c.Turns {
		for _, r := range c.Turns[i].replies() {
			if r.Status == "running" {
				return true
			}
		}
	}
	return false
}

func (s *State) recover() bool {
	changed := false
	for i := range s.Chats {
		for j := range s.Chats[i].Turns {
			turn := &s.Chats[i].Turns[j]
			for _, r := range turn.replies() {
				if r.Status == "running" {
					r.Status = "stopped"
					r.Error = "上次退出时回复未完成。这里只显示已保存的内容，未自动重发。"
					turn.settleReply(r, turn.isJudge(r))
					changed = true
				}
			}
		}
	}
	return changed
}

func (s *State) validate() error {
	if s.Version != formatVersion {
		return errors.New("工作台数据版本不匹配。为保护原记录，已停止写入。")
	}
	invalid := errors.New("工作台数据不完整，已保留原文件。")
	if !s.validLinks() || !s.validSettings() || !s.Preferences.valid() || len(s.Projects) == 0 || s.Chats == nil || s.Cards == nil || s.Revision < 0 {
		return invalid
	}
	if s.ActiveProject != "" && s.project(s.ActiveProject) == nil {
		return invalid
	}
	for route, model := range s.Models {
		if checkTarget(agent.Target{Route: route, Model: model}) != nil {
			return invalid
		}
	}
	if !s.validAccounts() || (s.Default != nil && (checkTarget(*s.Default) != nil || !s.HasAccount(*s.Default) || !s.Linked(*s.Default))) {
		return invalid
	}
	ids := map[string]bool{}
	take := func(id string) bool {
		if !nativeIDPattern.MatchString(id) || ids[id] {
			return false
		}
		ids[id] = true
		return true
	}
	owners := map[string]string{}
	folders := map[string]bool{}
	for _, p := range s.Projects {
		if p.Folder != "" {
			if !filepath.IsAbs(p.Folder) || filepath.Clean(p.Folder) != p.Folder || p.Folder == "/" || folders[p.Folder] {
				return invalid
			}
			folders[p.Folder] = true
		}
		if len(p.Related) > 16 || (len(p.Related) > 0 && p.Folder == "") {
			return invalid
		}
		usedRoots := map[string]bool{p.Folder: true}
		for _, root := range p.Related {
			if !cleanDirectory(root) || usedRoots[root] {
				return invalid
			}
			usedRoots[root] = true
		}
		for _, w := range p.Workspaces {
			if !take(w.ID) || !required(w.Name, 80) || !cleanDirectory(w.Folder) || folders[w.Folder] {
				return invalid
			}
			folders[w.Folder] = true
		}
		if !take(p.ID) || !required(p.Name, 80) {
			return invalid
		}
	}
	for _, c := range s.Chats {
		if !take(c.ID) || !required(c.Title, 120) || s.project(c.ProjectID) == nil || c.Turns == nil || (c.WorkspaceID != "" && s.project(c.ProjectID).workspace(c.WorkspaceID) == nil) ||
			(c.SourceID != "" && owners[c.SourceID] != c.ProjectID) ||
			(c.Origin != nil && (!usableOrigin(*c.Origin, true) || c.SourceID != "")) {
			return invalid
		}
		if c.Reference != nil && (c.Origin != nil || checkTarget(c.Reference.Target) != nil || !required(c.Reference.Title, 120) || !validHistoryMessages(c.Reference.Messages, c.Reference.Details, true)) {
			return invalid
		}
		owners[c.ID] = c.ProjectID
		for i := range c.Turns {
			t := &c.Turns[i]
			if !take(t.ID) || len(t.Replies) == 0 || len(t.Replies) > 4 || !required(t.Prompt, maxPrompt) ||
				utf8.RuneCountInString(t.Context) > maxQuote || utf8.RuneCountInString(t.Criteria) > 3000 ||
				agent.CheckStoredFiles(t.Files) != nil ||
				(c.Origin != nil && (len(t.Replies) != 1 || t.Replies[0].Target != c.Origin.Target)) {
				return invalid
			}
			for _, attempt := range t.PriorUsage {
				if !slices.Contains([]string{"", "failed", "stopped"}, attempt.Status) || attempt.At < 0 || checkTarget(attempt.Target) != nil || attempt.Target.ValidateOptions() != nil || !validMetrics(attempt.InputTokens, attempt.OutputTokens, attempt.Metrics) {
					return invalid
				}
			}
			targets := make([]agent.Target, 0, len(t.Replies))
			seen := map[agent.Target]bool{}
			completed := 0
			for _, r := range t.Replies {
				if seen[r.Target] {
					return invalid
				}
				seen[r.Target] = true
				targets = append(targets, r.Target)
				if r.Status == "done" {
					completed++
				}
			}
			if !t.validReviewState(completed, seen) || !slices.Contains([]string{"", "readonly", "ask", "smart", "auto", "full"}, t.Permission) {
				return invalid
			}
			if i > 0 && !sameTeam(c.Turns[i-1].Replies, targets) {
				return invalid
			}
			for _, r := range t.replies() {
				if r.DisplayOnly && ((r.Status != "failed" && r.Status != "stopped") || len(t.PriorUsage) == 0 || r.InputTokens != 0 || r.OutputTokens != 0 || r.Metrics != (agent.Metrics{})) {
					return invalid
				}
				if !take(r.ID) || r.At < 0 || !validMetrics(r.InputTokens, r.OutputTokens, r.Metrics) || !r.validBackup(t.isJudge(r)) || checkTarget(r.Target) != nil ||
					(r.Status == "done" && strings.TrimSpace(r.Text) == "" && len(r.Documents) == 0) ||
					(r.NativeID != "" && (r.Target.Executor == "fewpeers" || agent.IsAPI(r.Target.Route) || !nativeIDPattern.MatchString(r.NativeID) || !required(r.NativeVersion, 512))) ||
					(r.NativeID == "" && r.NativeVersion != "") ||
					(r.NativeModel != "" && (r.NativeID == "" || r.Target.Route != "pi" || !modelID.MatchString(r.NativeModel) || !strings.Contains(r.NativeModel, "/"))) ||
					len(r.Documents) > 4 || agent.CheckStoredFiles(r.Documents) != nil ||
					!slices.Contains([]string{"done", "failed", "running", "stopped"}, r.Status) {
					return invalid
				}
			}
		}
	}
	for _, card := range s.Cards {
		if !take(card.ID) || !required(card.Title, 120) || utf8.RuneCountInString(card.Detail) > 5000 || s.project(card.ProjectID) == nil || (card.WorkspaceID != "" && s.project(card.ProjectID).workspace(card.WorkspaceID) == nil) || !validStage(card.Stage) || (card.ChatID != "" && (owners[card.ChatID] != card.ProjectID || s.chat(card.ChatID).WorkspaceID != card.WorkspaceID)) {
			return invalid
		}
	}
	return s.validateNativeBindings()
}

func validStage(s string) bool {
	return slices.Contains([]string{"todo", "doing", "review", "done"}, s)
}
