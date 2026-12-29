package agents

import (
	"context"
	"regexp"
	"strings"
	"time"

	"fewpeers/internal/agent"
)

// AccountDetails never lists models, starts a thread or changes billing.
// Always recheck the live login after querying its quota. A different
// profile must not populate a saved account, even on a partial result.
func (m *Manager) AccountDetails(ctx context.Context, target agent.Target, folder string) (agent.AccountDetails, error) {
	var empty agent.AccountDetails
	if target.Executor != "" || target.ValidateOptions() != nil || agent.IsAPI(target.Route) {
		return empty, errProvider
	}
	target = target.NativeLogin()
	if !m.Available(target.Route) {
		return empty, errMissing
	}
	if target.Route == "pi" {
		return agent.AccountDetails{Notice: "账号和余额由 Pi 的模型提供商管理。"}, nil
	}
	if _, err := m.Folder("", folder); err != nil {
		return empty, err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var credits *agent.CreditBalance
	var identity loginIdentity
	var billing agent.Catalog
	if target.Route == "codex" {
		peer, err := m.connect(ctx, target, folder, "")
		if err != nil {
			return empty, err
		}
		defer peer.close()
		identity = peer.login
		if identity.id == "" {
			return empty, errAccount
		}
		if reply, err := peer.call("account/rateLimits/read", object{}, nil); err == nil {
			billing.Plan, billing.Limits = codexLimits(reply)
			credits = codexCredits(reply)
		}
		if err := peer.confirmIdentity(identity.id); err != nil {
			return empty, err
		}
	} else {
		login, err := m.checkLogin(ctx, target.Route, folder)
		if err != nil {
			return empty, err
		}
		if login.id == "" || target.AccountID != "" && target.AccountID != login.id {
			return empty, errAccount
		}
		billing = m.catalogBilling(ctx, target.Route, folder, login)
		identity, err = m.checkLogin(ctx, target.Route, folder)
		if err != nil || identity.id != login.id {
			return empty, errAccount
		}
	}
	if ctx.Err() != nil {
		return empty, ctx.Err()
	}
	return agent.AccountDetails{
		LoginID: identity.id, Email: identity.email, Plan: billing.Plan, Limits: billing.Limits,
		Credits: credits, BillingNotice: billing.BillingNotice,
	}, nil
}

var creditAmount = regexp.MustCompile(`^[0-9]{1,18}(\.[0-9]{1,18})?$`)

func codexCredits(reply object) *agent.CreditBalance {
	credit := obj(obj(reply["rateLimits"])["credits"])
	has, known := credit["hasCredits"].(bool)
	unlimited, ok := credit["unlimited"].(bool)
	if !known || !ok {
		return nil
	}
	if has && unlimited {
		return &agent.CreditBalance{Unlimited: true}
	}
	amount := str(credit["balance"])
	if unlimited || !creditAmount.MatchString(amount) || !has && strings.Trim(amount, "0.") != "" {
		return nil
	}
	return &agent.CreditBalance{Amount: amount}
}
