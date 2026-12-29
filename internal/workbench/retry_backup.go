package workbench

import (
	"strings"
	"unicode/utf8"

	"fewpeers/internal/agent"
)

// A handshake can fail asynchronously even after local account preflight.
// Persist just the visible previous work while waiting for replacement content.
// A fixed, non-recursive record also keeps repeated retries bounded.
type retryBackup struct {
	Target    agent.Target     `json:"target"`
	Criteria  string           `json:"criteria,omitempty"`
	Text      string           `json:"text"`
	Documents []agent.Material `json:"documents,omitempty"`
	ModelUsed string           `json:"modelUsed,omitempty"`
}

func backupOf(r *Reply, criteria string) *retryBackup {
	if r == nil || (strings.TrimSpace(r.Text) == "" && len(r.Documents) == 0) {
		return nil
	}
	return &retryBackup{Target: r.Target, Criteria: criteria, Text: r.Text, Documents: r.Documents, ModelUsed: r.ModelUsed}
}

func (r *Reply) validBackup(judge bool) bool {
	old := r.Backup
	return old == nil || (r.Status == "running" && checkTarget(old.Target) == nil &&
		(judge || (old.Target == r.Target && old.Criteria == "")) && utf8.RuneCountInString(old.Criteria) <= 3000 &&
		len(old.Text) <= 480000 && len(old.Documents) <= 4 && agent.CheckStoredFiles(old.Documents) == nil)
}

// A failed replacement can use another account or actual model. Restore the
// original author, and tell the caller to retain the new usage separately.
func (r *Reply) settleBackup(criteria *string) (separateUsage bool) {
	old := r.Backup
	if old == nil {
		return false
	}
	if strings.TrimSpace(r.Text) != "" || len(r.Documents) > 0 {
		r.Backup = nil
		return false
	}
	if r.Status == "running" {
		return false
	}
	if criteria != nil {
		*criteria = old.Criteria
	}
	r.Backup = nil
	separateUsage = old.Target != r.Target || old.ModelUsed != r.ModelUsed
	if separateUsage {
		r.DisplayOnly = true
		r.InputTokens, r.OutputTokens, r.Metrics = 0, 0, agent.Metrics{}
	}
	r.Target, r.Text, r.Documents = old.Target, old.Text, old.Documents
	r.ModelUsed = old.ModelUsed
	r.Actions = nil
	r.Error += "。未收到新内容，已保留上次结果。"
	return separateUsage
}

// Restoring old text must never move a later attempt to the original
// author. Normal completion and recovery use the same transaction.
func (turn *Turn) settleReply(reply *Reply, review bool) {
	if reply.Backup == nil {
		return
	}
	attempt := *reply
	var criteria *string
	if review {
		criteria = &turn.Criteria
	}
	if !reply.settleBackup(criteria) {
		return
	}
	turn.rememberUsage(&attempt, review)
}

func (turn *Turn) rememberUsage(reply *Reply, review bool) {
	// A display copy has its own attempts on the turn. A real execution with
	// unknown metrics is still an execution, though it proves no request count.
	if reply.DisplayOnly {
		return
	}
	status := ""
	if reply.Status == "failed" || reply.Status == "stopped" {
		status = reply.Status
	}
	at := reply.At
	if at == 0 {
		at = turn.At
	}
	turn.PriorUsage = append(turn.PriorUsage, Attempt{
		At: at, Review: review, Status: status, Target: reply.Target, ModelUsed: reply.ModelUsed,
		InputTokens: reply.InputTokens, OutputTokens: reply.OutputTokens, Metrics: reply.Metrics,
	})
}

func (turn *Turn) beforeRetry(reply *Reply, review bool) *retryBackup {
	turn.rememberUsage(reply, review)
	criteria := ""
	if review {
		criteria = turn.Criteria
	}
	return backupOf(reply, criteria)
}
