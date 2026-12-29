package agent

import (
	"context"
	"errors"
	"regexp"
)

// Route names a credential source. The native API harness and optional
// external execution with that same key are independent of the login route.
func (t Target) Platform() string {
	if t.Executor != "" {
		return t.Executor
	}
	if IsAPI(t.Route) {
		return "fewpeers"
	}
	return t.Route
}

var optionCode = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,47}$`)

// NativeLogin turns a verified, unnamed selection into a client-side
// identity check. Persist and account for the original slot, not this copy.
func (t Target) NativeLogin() Target {
	if t.LoginID != "" && t.AccountID == "" {
		t.AccountID, t.LoginID = t.LoginID, ""
	}
	return t
}

// Cursor represents the speed control as a suffix rather than a separate
// transport option. An old literal "-fast" can name the same request.
func (t Target) WireChoice() Target {
	if t.Route == "cursor" && t.ServiceTier == "fast" {
		t.Model += "-fast"
		t.ServiceTier = ""
	}
	return t
}

// Selection compares requests only. Authorization, history and dispatch
// still use the original credential slot and client-specific model ID.
func (t Target) Selection() Target {
	// A subscription reaches the same installed client under either UI.
	if t.Executor == "fewpeers" {
		t.Executor = ""
	}
	if t.Route == "cursor" && t.Model == "auto" {
		t.Model = "default"
	}
	return t.NativeLogin().WireChoice()
}

func (t Target) ValidateOptions() error {
	if t.LoginID != "" && (t.AccountID != "" || !ValidAccountID(t.LoginID) || (t.Route != "codex" && t.Route != "antigravity" && t.Route != "grok" && t.Route != "cursor")) {
		return errors.New("本机身份已变化，请重新选择连接")
	}
	if t.Executor != "" && !((t.Executor == "fewpeers" && (t.Route == "codex" || t.Route == "antigravity")) ||
		(t.Executor == "codex" && (t.Route == "deepseek" || t.Route == "glm")) ||
		(t.Executor == "antigravity" && t.Route == "gemini")) {
		return errors.New("所选平台不支持这个账号来源")
	}
	if (t.Effort != "" && !optionCode.MatchString(t.Effort)) ||
		(t.ServiceTier != "" && (!optionCode.MatchString(t.ServiceTier) || (t.Route != "codex" && t.Route != "cursor"))) {
		return errors.New("无效的推理或速度选项")
	}
	return nil
}

type ModelInfo struct {
	ImageOutput   bool     `json:"imageOutput,omitempty"`
	ImageInput    *bool    `json:"imageInput,omitempty"`
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Default       bool     `json:"default,omitempty"`
	Efforts       []string `json:"efforts,omitempty"`
	DefaultEffort string   `json:"defaultEffort,omitempty"`
	FastTier      string   `json:"fastTier,omitempty"`
}

type Limit struct {
	Label            string   `json:"label"`
	RemainingPercent *float64 `json:"remainingPercent,omitempty"`
	ResetsAt         int64    `json:"resetsAt,omitempty"` // Unix milliseconds
}

type Catalog struct {
	ConfirmBilling bool        `json:"confirmBilling,omitempty"`
	LoginID        string      `json:"loginID,omitempty"`
	BillingNotice  string      `json:"billingNotice,omitempty"`
	Models         []ModelInfo `json:"models"`
	Limits         []Limit     `json:"limits,omitempty"`
	Plan           string      `json:"plan,omitempty"`
}

// ErrAuthorizationChanged distinguishes revocation from an ordinary stop.
// Revoked remote credentials must not be used even for cleanup notifications.
var ErrAuthorizationChanged = errors.New("账号或扩展的授权已变更，已停止本次操作。请检查设置后重试。")

type cleanupContextKey struct{}

// WithRevocableAccess allows a short MCP notification after an ordinary
// stop. Revocation cancels both the operation and any pending cleanup.
func WithRevocableAccess(parent context.Context) (context.Context, context.CancelCauseFunc) {
	cleanup, stopCleanup := context.WithCancel(context.WithoutCancel(parent))
	work, stop := context.WithCancelCause(context.WithValue(parent, cleanupContextKey{}, cleanup))
	return work, func(cause error) {
		stopCleanup()
		stop(cause)
	}
}

type Approval struct {
	Kind   string `json:"kind,omitempty"`
	Title  string `json:"title"`
	Detail string `json:"detail"`
}
type Approver func(context.Context, Approval) bool

// Extensions describe trusted user choices. Credentials are attached in memory
// only for the selected tool invocation and never serialized into the workspace.
type Extension struct {
	ID          string   `json:"id"`
	Kind        string   `json:"kind"` // skill, stdio, http
	Name        string   `json:"name"`
	Enabled     bool     `json:"enabled"`
	ProjectID   string   `json:"projectID,omitempty"`
	WorkspaceID string   `json:"workspaceID,omitempty"`
	Path        string   `json:"path,omitempty"` // SKILL.md or executable path
	Args        []string `json:"args,omitempty"`
	URL         string   `json:"url,omitempty"`
	Token       string   `json:"-"`
}

// Distinguish unknown counts from a provider's explicit zero. InputTokens
// includes cache reads. Use optional breakdowns only when the service reports them.
type Metrics struct {
	RequestsKnown bool `json:"requestsKnown,omitempty"`
	ModelMSKnown  bool `json:"modelMSKnown,omitempty"`
	Partial       bool `json:"partial,omitempty"`
	MixedModel    bool `json:"mixedModel,omitempty"`
	Requests      int  `json:"requests,omitempty"`
	CacheRead     *int `json:"cacheRead,omitempty"`
	CacheWrite    *int `json:"cacheWrite,omitempty"`
	Uncached      *int `json:"uncached,omitempty"`
	// Some clients emit zero for absent upstream cache data. Retain the
	// numeric report without using the ambiguous zero as a measurement.
	CacheReadUnverified  bool `json:"cacheReadUnverified,omitempty"`
	CacheWriteUnverified bool `json:"cacheWriteUnverified,omitempty"`
	// A partial receipt may still report the exact number of model calls.
	RequestsPartial bool `json:"requestsPartial,omitempty"`
	// PairedInput counts only requests that reported both input and cache
	// reads. The unpaired subtotals are already in the corresponding buckets
	// above, but came from requests with no reported input.
	PairedInput int `json:"pairedInput,omitempty"`
	PairedRead  int `json:"pairedRead,omitempty"`
	// The residual of a request with one measured cache category can
	// only be priced if the other category and fresh input cost the same.
	UnsplitWithRead  int      `json:"unsplitWithRead,omitempty"`
	UnsplitWithWrite int      `json:"unsplitWithWrite,omitempty"`
	UnpairedRead     int      `json:"unpairedRead,omitempty"`
	UnpairedWrite    int      `json:"unpairedWrite,omitempty"`
	UnpairedUncached int      `json:"unpairedUncached,omitempty"`
	InputKnown       bool     `json:"inputKnown,omitempty"`
	OutputKnown      bool     `json:"outputKnown,omitempty"`
	ModelMS          int64    `json:"modelMS,omitempty"`
	FirstTokenMS     int64    `json:"firstTokenMS,omitempty"`
	DurationMS       int64    `json:"durationMS,omitempty"`
	CostUSD          *float64 `json:"costUSD,omitempty"`
	CostPartial      bool     `json:"costPartial,omitempty"`
}

func (r Request) Access() string {
	if r.Review || r.Parallel {
		return "readonly"
	}
	switch r.Permission {
	case "ask", "smart", "auto", "full":
		return r.Permission
	default:
		return "readonly"
	}
}
