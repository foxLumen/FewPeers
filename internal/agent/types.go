// Package agent defines the public work passed between a workspace and its executors.
// No executor-specific credentials or private reasoning belong in this contract.
package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"regexp"
)

type Target struct {
	Route       string `json:"route"`
	Model       string `json:"model"`
	AccountID   string `json:"accountID,omitempty"`
	LoginID     string `json:"loginID,omitempty"` // Opaque identity of an unnamed local login, never a credential slot.
	Executor    string `json:"executor,omitempty"`
	Effort      string `json:"effort,omitempty"`
	ServiceTier string `json:"serviceTier,omitempty"`
}

var accountPattern = regexp.MustCompile("^[a-f0-9]{32}$")

func ValidAccountID(id string) bool { return accountPattern.MatchString(id) }

// Only an omitted field denotes a legacy connection. In particular, treating
// null as a Go zero value could charge another account after a restore.
func (t *Target) UnmarshalJSON(raw []byte) error {
	var v struct {
		Route       string          `json:"route"`
		Model       string          `json:"model"`
		AccountID   json.RawMessage `json:"accountID"`
		LoginID     json.RawMessage `json:"loginID"`
		Executor    json.RawMessage `json:"executor"`
		Effort      json.RawMessage `json:"effort"`
		ServiceTier json.RawMessage `json:"serviceTier"`
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&v); err != nil {
		return err
	}
	var id string
	if v.AccountID != nil && (json.Unmarshal(v.AccountID, &id) != nil || !ValidAccountID(id)) {
		return errors.New("账号标识无效")
	}
	next := Target{Route: v.Route, Model: v.Model, AccountID: id}
	for field, data := range map[*string]json.RawMessage{&next.LoginID: v.LoginID, &next.Executor: v.Executor, &next.Effort: v.Effort, &next.ServiceTier: v.ServiceTier} {
		if data != nil && (json.Unmarshal(data, field) != nil || *field == "") {
			return errors.New("未能识别平台或模型选项")
		}
	}
	if err := next.ValidateOptions(); err != nil {
		return err
	}
	*t = next
	return nil
}

// A missing ID addresses only the original per-provider connection. Named
// accounts never borrow it, even when the model and provider match.
func (t Target) CredentialSlot() string {
	if t.AccountID == "" {
		return t.Route
	}
	return t.Route + "/" + t.AccountID
}

// ReferenceSource is attached by the desktop host after verifying a
// workspace pick. An independent OS selection does not require this scope.
type ReferenceSource struct {
	// Only set for a new workspace pick by the host. Discarded at acceptance.
	Revision    *int   `json:"revision,omitempty"`
	ProjectID   string `json:"projectID"`
	WorkspaceID string `json:"workspaceID,omitempty"`
	Folder      string `json:"folder"`
	Root        string `json:"root"`
	Revoked     bool   `json:"revoked,omitempty"`
}

type Material struct {
	Source  *ReferenceSource `json:"source,omitempty"`
	Kind    string           `json:"kind,omitempty"`
	Stamp   string           `json:"stamp,omitempty"`
	Image   string           `json:"image,omitempty"`
	ImageID string           `json:"imageID,omitempty"`
	Path    string           `json:"path,omitempty"`
	Name    string           `json:"name"`
	Text    string           `json:"text"`
}

type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type Request struct {
	selectedFileStamp string                                          // Only set by the local read-only attachment tool.
	ExtractPDF        func(context.Context, *os.File) (string, error) `json:"-"`
	ChatID            string
	ReplyID           string
	WorkspaceID       string
	Permission        string
	Review            bool
	Parallel          bool
	Related           []string
	Extensions        []Extension
	Approve           Approver `json:"-"`
	APIKey            string   `json:"-"`
	Target            Target
	Folder            string
	NativeID          string
	NativeVersion     string
	ProjectID         string
	Messages          []Message
	Files             []Material
}

type Progress struct {
	Delta    string    `json:"delta,omitempty"`
	Action   string    `json:"action,omitempty"`
	Document *Material `json:"document,omitempty"`
}

type Result struct {
	// Some clients report fresh input plus only part of the cache split.
	// That sum cannot serve as the denominator of a cache hit rate.
	InputSubtotal bool `json:"-"`
	Metrics       Metrics
	NativeID      string
	NativeVersion string
	NativeModel   string // Client session selector, independent of the provider response.
	Model         string
	InputTokens   int
	OutputTokens  int
}

type Runner interface {
	Run(context.Context, Request, func(Progress)) (Result, error)
}

// HistoryDetail is presentation-only. Keeping it separate from Message
// prevents history steps and images from becoming prompts or quoted text.
type HistoryDetail struct {
	Index    int        `json:"index"`
	Steps    []string   `json:"steps,omitempty"`
	Pictures []Material `json:"pictures,omitempty"`
	Missing  int        `json:"missing,omitempty"`
}

const (
	MaxHistorySteps    = 256
	MaxHistoryStepText = 24000
)

const MaxHistoryTitles = 256

// Session carries only user-visible information and the native state needed for resumption.
type Session struct {
	Details   []HistoryDetail `json:"details,omitempty"`
	Messages  []Message       `json:"messages,omitempty"`
	Truncated bool            `json:"truncated,omitempty"`
	Target    Target          `json:"target"`
	NativeID  string          `json:"nativeID"`
	Version   string          `json:"version,omitempty"`
	Title     string          `json:"title"`
	Preview   string          `json:"preview,omitempty"`
	Updated   int64           `json:"updated"`
}
