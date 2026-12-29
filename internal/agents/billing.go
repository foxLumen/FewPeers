package agents

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"fewpeers/internal/agent"
)

var (
	errBillingUnknown = errors.New("无法核实订阅余量或额外用量设置，请在原应用核对后重试")
	errCursorBilling  = errors.New("Cursor 未返回可核对的订阅账号，请检查登录后重试")
	errOverage        = errors.New("原应用已开放额外付费或发生了额外用量，已暂停订阅发送。请先核对账单")
	errLimit          = errors.New("本期订阅额度已用完，请等待额度重置。未改用按量付费")
	errClientDeclined = errors.New("未确认原应用的计费设置，已停止本次订阅发送")
)

// Credited usage, a spending cap and automatic top-up are different things.
// Never infer an account's balance, extra charges or consent from a cap.
type subscriptionState struct {
	catalog agent.Catalog
	mode    string
}

func (s *subscriptionState) needsConfirmation(mode, explanation string) {
	s.mode = mode
	s.catalog.BillingNotice = explanation
	s.catalog.ConfirmBilling = true
}

// Each supported native CLI has a distinct response. The signed-in email
// in Cursor's about response must belong to the probed account, including
// when no specific named connection has been chosen.
func (m *Manager) subscription(ctx context.Context, route, folder string, login loginIdentity) (subscriptionState, error) {
	var s subscriptionState
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	args := []string{"--no-auto-update", "usage", "--json"}
	unknown := errBillingUnknown
	if route == "cursor" {
		args = []string{"about", "--format", "json"}
		unknown = errCursorBilling
	}
	var info object
	raw, err := m.commandOutput(ctx, route, folder, args...)
	if err != nil || len(raw) > 1<<20 || json.Unmarshal(raw, &info) != nil || info["partialFailure"] != nil {
		return s, unknown
	}
	plan := str(info["plan"])
	if route == "cursor" {
		plan = str(info["subscriptionTier"])
		if login.email == "" || !strings.EqualFold(str(info["userEmail"]), login.email) {
			return s, errAccount
		}
	}
	if !validID.MatchString(plan) {
		return s, unknown
	}
	s.catalog.Plan = plan
	_, hasStatus := info["status"]
	_, hasUsage := info["usedPercent"]
	_, hasOverage := info["payAsYouGo"]
	if route == "cursor" && !hasStatus && !hasUsage && !hasOverage && str(info["cliVersion"]) != "" {
		s.needsConfirmation("cursor", "Cursor 未提供订阅余量和超额开关，发送前需确认原应用计费。")
		return s, nil
	}
	if info["status"] != "ok" {
		return s, unknown
	}
	used, known := info["usedPercent"].(float64)
	if !known || used < 0 {
		return s, unknown
	}
	label := "订阅额度"
	switch str(info["period"]) {
	case "weekly":
		label = "每周额度"
	case "monthly":
		label = "每月额度"
	case "daily":
		label = "每日额度"
	}
	remaining := max(0, 100-used)
	limit := agent.Limit{Label: label, RemainingPercent: &remaining}
	if reset, err := time.Parse(time.RFC3339, str(info["resetsAt"])); err == nil {
		limit.ResetsAt = reset.UnixMilli()
	}
	s.catalog.Limits = []agent.Limit{limit}
	if used >= 100 {
		return s, errLimit
	}
	extra := obj(info["payAsYouGo"])
	s.mode = str(extra["mode"])
	for _, field := range []string{"usedCents", "limitCents"} {
		value, reported := extra[field]
		if !reported {
			continue
		}
		cents, ok := value.(float64)
		if !ok || cents < 0 || math.Trunc(cents) != cents {
			return s, unknown
		}
		if cents > 0 {
			return s, errOverage
		}
	}
	switch s.mode {
	case "disabled", "off":
		return s, nil
	case "unlimited", "limited", "noPersonalLimit":
		if _, reported := extra["usedCents"]; route != "grok" || !reported {
			return s, unknown
		}
		if _, reported := extra["limitCents"]; s.mode == "limited" && !reported {
			return s, unknown
		}
		s.needsConfirmation(s.mode, "Grok 的订阅尚有余量，预付金和自动充值状态未知。发送前需确认。")
		return s, nil
	case "enabled", "capped":
		return s, errOverage
	default:
		return s, unknown
	}
}

// A grant exists only on this call stack. Never persist it, include it in
// a cached model, or reuse it for a second reply, review, or retry.
type nativeGrant struct {
	login          loginIdentity
	plan, mode     string
	temporaryTrust bool
}

func (m *Manager) subscriptionLogin(ctx context.Context, q agent.Request, workspace *nativeWorkspace) (nativeGrant, error) {
	var grant nativeGrant
	if err := workspace.check(); err != nil {
		return grant, err
	}
	route := q.Target.Route
	login, err := m.checkLogin(ctx, route, q.Folder)
	if err != nil {
		return grant, err
	}
	if login.id == "" || q.Target.AccountID != "" && login.id != q.Target.AccountID {
		return grant, errAccount
	}
	s, err := m.subscription(ctx, route, q.Folder, login)
	if err != nil {
		return grant, err
	}
	if s.catalog.ConfirmBilling {
		if q.Approve == nil || ctx.Err() != nil {
			return grant, errClientDeclined
		}
		current, err := m.checkLogin(ctx, route, q.Folder)
		if err != nil {
			return grant, err
		}
		if current.id != login.id {
			return grant, errAccount
		}
		if err := workspace.check(); err != nil {
			return grant, err
		}
		name, model := "Grok", q.Target.Model
		if model == "" {
			model = "原会话型号"
		}
		detail := "Grok 未提供预付余额和自动充值状态。第三方模型或本次超出订阅的部分可能使用额外额度或触发扣费。"
		if route == "cursor" {
			name = "Cursor"
			detail = "Cursor 未提供剩余额度和超额开关。本次可能产生额外费用。"
			if q.NativeID == "" {
				detail += "只在本次进程中信任下方工作区，保持只读。"
			} else {
				detail += "在原账号和原目录只读续接，不新增工作区信任。"
			}
		} else if len(s.catalog.Limits) > 0 {
			detail = fmt.Sprintf("订阅剩余 %.2f%%。", *s.catalog.Limits[0].RemainingPercent) + detail
		}
		detail += fmt.Sprintf("\n\n%s · %s · %s\n%s\n\n如果只接受订阅内用量，请先在原应用确认不会额外扣费。不确定时请取消。", login.hint, s.catalog.Plan, model, q.Folder)
		if !q.Approve(ctx, agent.Approval{Title: "按 " + name + " 的计费设置发送一次？", Detail: detail, Kind: "clientBilling"}) || ctx.Err() != nil {
			return grant, errClientDeclined
		}
		if err := workspace.check(); err != nil {
			return grant, err
		}
		// A new temporary profile cannot see previously verified threads.
		// Resume only through the same profile used for list and preview.
		grant.temporaryTrust = route == "cursor" && q.NativeID == ""
	}
	grant.login, grant.plan, grant.mode = login, s.catalog.Plan, s.mode
	return grant, nil
}

// Re-read both the account and the billing facts before the prompt, even
// after a long-lived approval dialog. A different policy needs a new action.
func (m *Manager) checkGrant(ctx context.Context, route, folder string, grant nativeGrant) error {
	s, err := m.subscription(ctx, route, folder, grant.login)
	if err != nil {
		return err
	}
	if s.catalog.Plan != grant.plan || s.mode != grant.mode {
		return errBillingUnknown
	}
	return nil
}

func (m *Manager) catalogBilling(ctx context.Context, route, folder string, login loginIdentity) agent.Catalog {
	if route == "antigravity" {
		return agent.Catalog{Limits: m.agyLimits(ctx, folder)}
	}
	s, err := m.subscription(ctx, route, folder, login)
	if err != nil {
		s.catalog.BillingNotice = err.Error()
	}
	return s.catalog
}
