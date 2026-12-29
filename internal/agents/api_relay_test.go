package agents

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"fewpeers/internal/agent"
)

type fixtureTransport func(*http.Request) (*http.Response, error)

func (f fixtureTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestExternalAPIRequiresOwnCredential(t *testing.T) {
	manager, request := fixture(t, "codex", "")
	for _, target := range []agent.Target{{Route: "deepseek", Executor: "codex", Model: "test-model"}, {Route: "glm", Executor: "codex", Model: "test-model"}, {Route: "gemini", Executor: "antigravity", Model: "test-model"}, {Route: "codex"}} {
		request.Target = target
		if target.Executor == "" {
			request.APIKey = "not-for-subscription"
		}
		if _, err := manager.Run(t.Context(), request, func(agent.Progress) {}); err == nil {
			t.Fatal("missing or misplaced key accepted")
		}
		if _, err := os.Stat(fixtureFile(request, "initialized")); !os.IsNotExist(err) {
			t.Fatal("unexpected process launch")
		}
	}
}

func TestAPIRelayLimits(t *testing.T) {
	for _, tc := range []struct {
		target              agent.Target
		local, remote, body string
	}{
		{agent.Target{Route: "deepseek", Executor: "codex", Model: "test-model"}, "/responses", "https://api.deepseek.com/responses", `{"model":"test-model","input":"question","stream":true}`},
		{agent.Target{Route: "glm", Executor: "codex", Model: "test-model"}, "/responses", "https://open.bigmodel.cn/api/v1/responses", `{"model":"test-model","input":"question","stream":true}`},
		{agent.Target{Route: "gemini", Executor: "antigravity", Model: "test-model"}, "/v1beta/models/test-model:streamGenerateContent?alt=sse", "https://generativelanguage.googleapis.com/v1beta/models/test-model:streamGenerateContent?alt=sse", `{"contents":[{"role":"user"}],"tools":[{}],"toolConfig":{}}`},
	} {
		t.Run(tc.target.Route, func(t *testing.T) {
			var calls atomic.Int32
			transport := fixtureTransport(func(req *http.Request) (*http.Response, error) {
				calls.Add(1)
				raw, err := io.ReadAll(req.Body)
				if err != nil || req.Method != "POST" || req.URL.String() != tc.remote || req.Header.Get("Cookie") != "" ||
					strings.Contains(string(raw), "toolConfig") || strings.Contains(string(raw), "\"tools\"") {
					t.Error("unexpected destination, method, headers or body")
				}
				if tc.target.Route == "gemini" {
					if req.Header.Get("x-goog-api-key") != "selected-fixture-key" || req.Header.Get("Authorization") != "" {
						t.Error("wrong Gemini credential")
					}
				} else if req.Header.Get("Authorization") != "Bearer selected-fixture-key" || req.Header.Get("x-goog-api-key") != "" {
					t.Error("wrong Responses credential")
				}
				response := httptest.NewRecorder()
				response.Header().Set("Content-Type", "text/event-stream")
				response.Header().Set("Set-Cookie", "private")
				fmt.Fprint(response, "data: success\n\n")
				return response.Result(), nil
			})
			relay, err := openRelay(t.Context(), tc.target, "selected-fixture-key", transport)
			if err != nil {
				t.Fatal(err)
			}
			defer relay.close()
			if relay.token == "" || relay.token == "selected-fixture-key" || !strings.HasPrefix(relay.base, "http://127.0.0.1:") {
				t.Fatal("non-private relay")
			}
			client := http.Client{Timeout: 3 * time.Second}
			post := func(method, path, body, key string) int {
				req, err := http.NewRequestWithContext(t.Context(), method, relay.base+path, strings.NewReader(body))
				if err != nil {
					t.Fatal(err)
				}
				req.Header.Set("Cookie", "untrusted")
				req.Header.Set("Content-Type", "application/json")
				if tc.target.Route == "gemini" {
					req.Header.Set("x-goog-api-key", key)
				} else {
					req.Header.Set("Authorization", "Bearer "+key)
				}
				resp, err := client.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				defer resp.Body.Close()
				raw, err := io.ReadAll(resp.Body)
				if err != nil || resp.Header.Get("Set-Cookie") != "" || strings.Contains(string(raw), "selected-fixture-key") {
					t.Fatal("unsafe relay response")
				}
				return resp.StatusCode
			}
			if post("POST", tc.local, tc.body, relay.token) == 200 {
				t.Error("forwarded before handshake")
			}
			relay.allow()
			for _, invalid := range []struct{ method, path, body, token string }{
				{"GET", tc.local, tc.body, relay.token}, {"POST", tc.local, tc.body, "wrong-token"}, {"POST", tc.local + "?redirect=1", tc.body, relay.token},
				{"POST", "/v1beta/models/title:streamGenerateContent?alt=sse", tc.body, relay.token},
				{"POST", tc.local, `{"model":"different","stream":true,"input":"wrong"}`, relay.token},
				{"POST", tc.local, "{}", relay.token}, {"POST", tc.local, "invalid", relay.token},
			} {
				if post(invalid.method, invalid.path, invalid.body, invalid.token) == 200 {
					t.Error("bad request passed")
				}
			}
			if calls.Load() != 0 {
				t.Fatal("sent unapproved request")
			}
			if post("POST", tc.local, tc.body, relay.token) != 200 || post("POST", tc.local, tc.body, relay.token) == 200 || calls.Load() != 1 {
				t.Fatal("lost or duplicated a request")
			}
			relay.close()
			if resp, err := client.Get(relay.base); err == nil {
				resp.Body.Close()
				t.Fatal("relay still listening")
			}
		})
	}
}

func TestAPIRelayDisallowsRedirects(t *testing.T) {
	var calls atomic.Int32
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	relay, err := openRelay(ctx, agent.Target{Route: "glm", Executor: "codex", Model: "test-model"}, "fixture", fixtureTransport(func(req *http.Request) (*http.Response, error) {
		calls.Add(1)
		response := httptest.NewRecorder()
		response.Header().Set("Location", "https://example.invalid/")
		response.WriteHeader(http.StatusTemporaryRedirect)
		return response.Result(), nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	defer relay.close()
	relay.allow()
	req, err := http.NewRequestWithContext(ctx, "POST", relay.base+"/responses", strings.NewReader(`{"model":"test-model","input":"question","stream":true}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+relay.token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if calls.Load() != 1 || resp.StatusCode == 200 || resp.Header.Get("Location") != "" {
		t.Fatal("redirect followed or forwarded")
	}
}

func TestExternalAPIRejectsUnsupportedEfforts(t *testing.T) {
	for _, effort := range []string{"none", "enabled", "ultra", "invented"} {
		target := agent.Target{Route: "deepseek", Executor: "codex", Model: "test-model", Effort: effort}
		if relay, err := openRelay(t.Context(), target, "fixture", nil); err == nil {
			relay.close()
			t.Fatalf("unsupported effort accepted: %s", effort)
		}
	}
}

func TestAPIRelayRequiresSingleBearerAndExactLevel(t *testing.T) {
	target := agent.Target{Route: "deepseek", Executor: "codex", Model: "test-model", Effort: "high"}
	relay, err := openRelay(t.Context(), target, "fixture", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer relay.close()
	for _, trial := range []struct {
		headers []string
		level   string
	}{
		{[]string{relay.token}, "high"},
		{[]string{"Bearer " + relay.token, "Bearer foreign"}, "high"},
		{[]string{"Bearer " + relay.token}, "low"},
	} {
		body := fmt.Sprintf(`{"model":"test-model","stream":true,"input":"test","reasoning":{"effort":%q}}`, trial.level)
		req := httptest.NewRequest(http.MethodPost, relay.base+relay.path, strings.NewReader(body))
		req.RequestURI = relay.path
		for _, value := range trial.headers {
			req.Header.Add("Authorization", value)
		}
		if relay.payload(req) != nil {
			t.Error("accepted ambiguous authorization or wrong requested level")
		}
	}
}
