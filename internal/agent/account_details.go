package agent

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

// AccountDetails is a read-only view. Never persist the live login or its
// balances in a workspace snapshot, a model catalog, or a conversation.
type AccountDetails struct {
	LoginID       string         `json:"loginID,omitempty"`
	Email         string         `json:"email,omitempty"`
	Plan          string         `json:"plan,omitempty"`
	Limits        []Limit        `json:"limits,omitempty"`
	Credits       *CreditBalance `json:"credits,omitempty"`
	Balances      []Balance      `json:"balances,omitempty"`
	BillingNotice string         `json:"billingNotice,omitempty"`
	Notice        string         `json:"notice,omitempty"`
}

// Subscription credits do not have a currency and cannot be aggregated with cash.
type CreditBalance struct {
	Amount    string `json:"amount,omitempty"`
	Unlimited bool   `json:"unlimited,omitempty"`
}

type Balance struct {
	Currency string `json:"currency"`
	Amount   string `json:"amount"`
}

var decimalBalance = regexp.MustCompile(`^-?[0-9]{1,18}(\.[0-9]{1,18})?$`)

// https://api-docs.deepseek.com/api/get-user-balance/
// Only query a documented balance endpoint on the exact credential origin.
// Keep provider decimal strings intact and never add different currencies.
func (e *Engine) AccountDetails(ctx context.Context, t Target) (AccountDetails, error) {
	key, err := e.apiCredential(t)
	if err != nil {
		return AccountDetails{}, err
	}
	switch t.Route {
	case "glm":
		return AccountDetails{Notice: "请在智谱开放平台查看账户余额。"}, nil
	case "gemini":
		return AccountDetails{Notice: "请在 Google AI Studio 的结算页查看余额。"}, nil
	case "deepseek":
	default:
		return AccountDetails{}, errMalformed
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.deepseek.com/user/balance", nil)
	if err != nil {
		return AccountDetails{}, errMalformed
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Accept", "application/json")
	res, err := e.client.Do(req)
	if err != nil {
		return AccountDetails{}, errors.New("无法读取 API 余额，请稍后再试")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return AccountDetails{}, errors.New("无法获取余额，请核对密钥与访问权限")
	}
	const maxBytes = 64 << 10
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxBytes+1))
	if err := e.checkAccess(ctx, t, key); err != nil {
		return AccountDetails{}, err
	}
	var reply struct {
		Available *bool `json:"is_available"`
		Balances  []struct {
			Currency string `json:"currency"`
			Total    string `json:"total_balance"`
		} `json:"balance_infos"`
	}
	if err != nil || len(raw) > maxBytes || json.Unmarshal(raw, &reply) != nil || reply.Available == nil || len(reply.Balances) == 0 {
		return AccountDetails{}, errMalformed
	}
	var info AccountDetails
	seen := map[string]bool{}
	for _, amount := range reply.Balances {
		if (amount.Currency != "USD" && amount.Currency != "CNY") || seen[amount.Currency] || !decimalBalance.MatchString(amount.Total) || strings.Contains(amount.Total, key) {
			return AccountDetails{}, errMalformed
		}
		seen[amount.Currency] = true
		info.Balances = append(info.Balances, Balance{Currency: amount.Currency, Amount: amount.Total})
	}
	if !*reply.Available {
		info.Notice = "当前余额不足以调用 API。"
	}
	return info, nil
}
