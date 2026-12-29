package agent

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestAPIAccountDetails(t *testing.T) {
	const body = `{"is_available":false,"balance_infos":[{"currency":"CNY","total_balance":"0.00"},{"currency":"USD","total_balance":"1.23456789"}]}`
	key := "fixture-secret"
	e := NewEngine(func(slot string) string {
		if slot == "deepseek" {
			return key
		}
		return ""
	})
	calls := 0
	e.client.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Method != "GET" || r.URL.String() != "https://api.deepseek.com/user/balance" || r.Header.Get("Authorization") != "Bearer fixture-secret" {
			t.Fatal("wrong user or endpoint")
		}
		if calls == 2 {
			key = "changed"
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	got, err := e.AccountDetails(t.Context(), Target{Route: "deepseek"})
	if err != nil || len(got.Balances) != 2 || got.Balances[0].Amount != "0.00" || got.Balances[0].Currency != "CNY" || got.Balances[1].Amount != "1.23456789" || got.Balances[1].Currency != "USD" {
		t.Fatal("incorrect balance", err)
	}
	got, err = e.AccountDetails(t.Context(), Target{Route: "deepseek"})
	if !errors.Is(err, ErrAuthorizationChanged) || got.Balances != nil {
		t.Fatalf("stale balance after credential change: %v", err)
	}
	if _, err = e.AccountDetails(t.Context(), Target{Route: "deepseek", AccountID: "0123456789abcdef0123456789abcdef"}); err == nil || calls != 2 {
		t.Fatal("fallback after key removal")
	}
}

func TestAPIAccountDetailsRejectUnknownOrRedirectedBilling(t *testing.T) {
	const key = "private-fixture"
	e := NewEngine(func(slot string) string { return key })
	calls := 0
	status, body := http.StatusOK, ""
	e.client.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Host != "api.deepseek.com" || r.URL.Path != "/user/balance" {
			t.Fatal("redirected credential")
		}
		return &http.Response{
			StatusCode: status, Header: http.Header{"Location": []string{"https://elsewhere.invalid/user/balance"}},
			Body: io.NopCloser(strings.NewReader(body)),
		}, nil
	})
	for _, route := range []string{"glm", "gemini"} {
		info, err := e.AccountDetails(t.Context(), Target{Route: route})
		if err != nil || info.Notice == "" || info.Balances != nil || calls != 0 {
			t.Fatal("unverified balance or network request")
		}
	}
	for _, test := range []struct {
		status int
		body   string
	}{
		{302, key}, {401, key}, {200, key},
		{200, `{"is_available":true,"balance_infos":[]}`},
		{200, `{"is_available":true,"balance_infos":[{"currency":"CN","total_balance":"0.00"}]}`},
		{200, `{"is_available":true,"balance_infos":[{"currency":"CNY","total_balance":"1.0e6"}]}`},
		{200, `{"is_available":true,"balance_infos":[{"currency":"CNY","total_balance":"3"},{"currency":"CNY","total_balance":"5"}]}`},
		{200, `{"is_available":true,"balance_infos":[{"currency":"CNY","total_balance":"0"}]}` + strings.Repeat(" ", 64<<10)},
	} {
		status, body = test.status, test.body
		previous := calls
		info, err := e.AccountDetails(t.Context(), Target{Route: "deepseek"})
		if err == nil || strings.Contains(err.Error(), key) || info.Balances != nil || calls != previous+1 {
			t.Fatal("exposed malformed billing data or followed redirect")
		}
	}
}
