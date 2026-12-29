package workbench

import (
	"errors"
	"os"
	"path/filepath"
	"slices"

	"fewpeers/internal/agent"
)

// The main workspace has no separate ID. This preserves existing chats whose
// project was the only directory before multiple workspaces were available.
type Workspace struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Folder   string `json:"folder"`
	Archived bool   `json:"archived,omitempty"`
}

type Preferences struct {
	AnswerLimit       int    `json:"answerLimit,omitempty"`
	ReviewLimit       int    `json:"reviewLimit,omitempty"`
	HistoryDays       int    `json:"historyDays,omitempty"`
	Permission        string `json:"permission,omitempty"`
	DiscoveryDisabled bool   `json:"discoveryDisabled,omitempty"`
}

type Attempt struct {
	Status       string        `json:"status,omitempty"`
	Target       agent.Target  `json:"target"`
	ModelUsed    string        `json:"modelUsed,omitempty"`
	InputTokens  int           `json:"inputTokens,omitempty"`
	OutputTokens int           `json:"outputTokens,omitempty"`
	Metrics      agent.Metrics `json:"metrics"`
	Review       bool          `json:"review,omitempty"`
	At           int64         `json:"at"`
}

func (st *State) limits() (int, int) {
	answers, reviews := st.Preferences.AnswerLimit, st.Preferences.ReviewLimit
	if answers == 0 {
		answers = 3
	}
	if reviews == 0 {
		reviews = 2
	}
	return answers, reviews
}

func (p Preferences) valid() bool {
	return p.AnswerLimit >= 0 && p.AnswerLimit <= 4 && p.ReviewLimit >= 0 && p.ReviewLimit <= 4 &&
		slices.Contains([]int{0, 1, 3, 7}, p.HistoryDays) && slices.Contains([]string{"", "readonly", "ask", "smart", "auto"}, p.Permission)
}

func (p *Project) workspace(id string) *Workspace {
	for i := range p.Workspaces {
		if p.Workspaces[i].ID == id {
			return &p.Workspaces[i]
		}
	}
	return nil
}

func cleanDirectory(folder string) bool {
	return filepath.IsAbs(folder) && filepath.Clean(folder) == folder && filepath.Dir(folder) != folder
}

func canonicalDirectory(folder string) (string, error) {
	actual, err := filepath.EvalSymlinks(folder)
	if err == nil && cleanDirectory(actual) {
		if info, statErr := os.Stat(actual); statErr == nil && info.IsDir() {
			return actual, nil
		}
	}
	return "", errors.New("所选文件夹已移动或不可用，请检查原位置")
}

// No I/O in State.validate: a disconnected drive should not lock users out of
// all other local projects. At execution time recheck all granted roots.
func (st *State) resolveWorkspace(projectID, workspaceID string) (string, []string, error) {
	p := st.project(projectID)
	if p == nil || p.Archived {
		return "", nil, errors.New("项目不可用或已归档")
	}
	folder := p.Folder
	if workspaceID != "" {
		w := p.workspace(workspaceID)
		if w == nil || w.Archived {
			return "", nil, errors.New("工作区不可用或已归档")
		}
		folder = w.Folder
	}
	roots := slices.Clone(p.Related)
	roots = slices.DeleteFunc(roots, func(root string) bool { return root == folder })
	for _, root := range append(slices.Clone(roots), folder) {
		if root == "" {
			continue
		}
		if actual, err := canonicalDirectory(root); err != nil || actual != root {
			return "", nil, errors.New("工作目录或关联目录已移动，请在项目中重新检查")
		}
	}
	return folder, roots, nil
}

func (st *State) ResolveWorkspace(projectID, workspaceID string) (string, []string, error) {
	return st.resolveWorkspace(projectID, workspaceID)
}

func (turn *Turn) isJudge(reply *Reply) bool {
	if reply == turn.Judge {
		return true
	}
	for i := range turn.ExtraJudges {
		if reply == &turn.ExtraJudges[i] {
			return true
		}
	}
	return false
}

func (turn *Turn) validReviewState(completed int, responders map[agent.Target]bool) bool {
	if len(turn.ExtraRequested) > 3 || len(turn.ExtraJudges) > 3 ||
		(turn.RequestedJudge == nil && len(turn.ExtraRequested) > 0) ||
		(turn.Judge == nil && len(turn.ExtraJudges) > 0) ||
		(turn.Judge != nil && (turn.RequestedJudge != nil || completed == 0)) {
		return false
	}
	seen := map[agent.Target]bool{}
	if turn.RequestedJudge != nil {
		for _, t := range append([]agent.Target{*turn.RequestedJudge}, turn.ExtraRequested...) {
			if seen[t] || responders[t] || checkTarget(t) != nil {
				return false
			}
			seen[t] = true
		}
	}
	if turn.Judge != nil {
		seen[turn.Judge.Target] = true
		for _, r := range turn.ExtraJudges {
			if seen[r.Target] {
				return false
			}
			seen[r.Target] = true
		}
	}
	return true
}

func validMetrics(input, output int, metrics agent.Metrics) bool {
	if input < 0 || output < 0 || metrics.ModelMS < 0 || metrics.DurationMS < 0 || metrics.FirstTokenMS < 0 || metrics.Requests < 0 || (metrics.CostUSD != nil && *metrics.CostUSD < 0) {
		return false
	}
	// Cache totals may exceed the reported input across different requests.
	// Only the subtotal that actually came with input can be bounded by it.
	if metrics.PairedInput < 0 || metrics.PairedInput > input {
		return false
	}
	remaining := input
	for _, bucket := range []struct {
		total    *int
		unpaired int
	}{
		{metrics.CacheRead, metrics.UnpairedRead},
		{metrics.CacheWrite, metrics.UnpairedWrite},
		{metrics.Uncached, metrics.UnpairedUncached},
	} {
		if bucket.unpaired < 0 || (bucket.total == nil && bucket.unpaired != 0) ||
			(bucket.total != nil && *bucket.total < bucket.unpaired) {
			return false
		}
		if bucket.total != nil {
			remaining -= *bucket.total - bucket.unpaired
			if remaining < 0 {
				return false
			}
		}
	}
	if metrics.UnsplitWithRead < 0 || metrics.UnsplitWithRead > remaining ||
		metrics.UnsplitWithWrite < 0 || metrics.UnsplitWithWrite > remaining-metrics.UnsplitWithRead ||
		metrics.PairedRead < 0 || metrics.PairedRead > metrics.PairedInput {
		return false
	}
	if metrics.CacheRead == nil {
		return metrics.PairedInput == 0 && metrics.UnsplitWithRead == 0
	}
	measured := *metrics.CacheRead - metrics.UnpairedRead
	return metrics.PairedRead <= measured && (metrics.Partial || metrics.PairedRead == measured)
}
