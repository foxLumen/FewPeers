package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

func TestNativeCatalogOnlyListsRealTextModels(t *testing.T) {
	for _, tc := range []struct {
		route, endpoint, payload, model, name, defaultEffort string
		efforts                                              []string
	}{
		{"deepseek", "https://api.deepseek.com/models",
			`{"data":[{"id":"deepseek-test","name":"Live","effort":{"supported_levels":["high","max"],"default_level":"high"}},{"id":"not-chat","output_modalities":["image"]},{"id":"deepseek-test"}]}`,
			"deepseek-test", "Live", "high", []string{"none", "high", "max"}},
		{"glm", "https://open.bigmodel.cn/api/paas/v4/models",
			`{"data":[{"id":"glm-5.4"},{"id":"embedding-3"}]}`,
			"glm-5.4", "glm-5.4", "max", []string{"low", "high", "max"}},
		{"gemini", "https://generativelanguage.googleapis.com/v1beta/openai/models",
			`{"data":[{"id":"models/gemini-4-neon"},{"id":"gemini-3.1-flash-lite-image"},{"id":"gemini-embedding-001"}]}`,
			"gemini-4-neon", "gemini-4-neon", "high", []string{"low", "medium", "high", "xhigh"}},
	} {
		t.Run(tc.route, func(t *testing.T) {
			target := Target{Route: tc.route, AccountID: strings.Repeat("a", 32)}
			engine := NewEngine(func(slot string) string {
				if slot != target.CredentialSlot() {
					t.Fatalf("wrong slot %s", slot)
				}
				return "catalog-key"
			})
			engine.client.Transport = roundTrip(func(req *http.Request) (*http.Response, error) {
				if req.Method != "GET" || req.URL.String() != tc.endpoint || req.Header.Get("Authorization") != "Bearer catalog-key" || req.Body != nil {
					t.Fatal("unsafe catalog request")
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(tc.payload))}, nil
			})
			catalog, err := engine.Catalog(t.Context(), target)
			expected := 1
			if tc.route == "gemini" {
				expected = 2
			}
			if err != nil || len(catalog.Models) != expected {
				t.Fatal(err, catalog)
			}
			if tc.route == "gemini" && (catalog.Models[1].ID != "gemini-3.1-flash-lite-image" || !catalog.Models[1].ImageOutput) {
				t.Fatal("image models must remain distinct from chat defaults")
			}
			info := catalog.Models[0]
			if info.ID != tc.model || info.Name != tc.name || info.DefaultEffort != tc.defaultEffort || !slices.Equal(info.Efforts, tc.efforts) || info.FastTier != "" {
				t.Error(info)
			}
		})
	}
}

func TestNativeCatalogFailsClosed(t *testing.T) {
	var hits atomic.Int32
	engine := injectServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch hits.Add(1) {
		case 1:
			w.Header().Set("Location", "/other")
			w.WriteHeader(302)
		case 2:
			w.WriteHeader(401)
			fmt.Fprint(w, "test-glm")
		case 3:
			fmt.Fprint(w, `{"data":[]}`)
		case 4:
			fmt.Fprint(w, `{"data":[{"id":"valid"}],"error":{"message":"test-glm"}}`)
		case 5:
			fmt.Fprint(w, `{"data":[{"id":"valid"}]}`+strings.Repeat(" ", 3<<20))
		default:
			t.Error("unexpected catalog fallback")
		}
	})
	target := Target{Route: "glm"}
	for i := 1; i <= 5; i++ {
		if catalog, err := engine.Catalog(t.Context(), target); err == nil || strings.Contains(err.Error(), "test-glm") || len(catalog.Models) != 0 || hits.Load() != int32(i) {
			t.Fatalf("case %d catalog=%v err=%v", i, catalog, err)
		}
	}
	for _, target := range []Target{{Route: "codex"}, {Route: "glm", Executor: "codex"}, {Route: "glm", AccountID: "invalid"}} {
		if _, err := engine.Catalog(t.Context(), target); err == nil {
			t.Fatal("accepted invalid route")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := engine.Catalog(ctx, target); err != context.Canceled {
		t.Fatal(err)
	}
	engine.getKey = func(string) string { return "" }
	if _, err := engine.Catalog(t.Context(), target); err == nil {
		t.Fatal("used missing credentials")
	}
	if hits.Load() != 5 {
		t.Fatal("sent unexpected request")
	}
}

func TestNativeEffortRouting(t *testing.T) {
	for _, tc := range []struct{ route, model, effort, thinking, effortWire string }{
		{"deepseek", "deepseek-flash", "max", "enabled", "max"},
		{"deepseek", "deepseek-v4-pro", "none", "disabled", ""},
		{"glm", "glm-5.3", "low", "enabled", "low"},
		{"glm", "glm-5.4", "", "", ""},
		{"glm", "glm-5.2", "none", "disabled", ""},
		{"glm", "glm-4.7", "enabled", "enabled", ""},
		{"gemini", "gemini-3-flash-preview", "minimal", "", "minimal"},
		{"gemini", "gemini-4-neon", "xhigh", "", "xhigh"},
	} {
		t.Run(tc.model+"/"+tc.effort, func(t *testing.T) {
			engine := injectServer(t, func(w http.ResponseWriter, r *http.Request) {
				var body struct {
					Model    string
					Thinking struct{ Type string }
					Effort   string `json:"reasoning_effort"`
				}
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Model != tc.model || body.Thinking.Type != tc.thinking || body.Effort != tc.effortWire {
					t.Error(err, body)
				}
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, `{"choices":[{"message":{"content":"ok"},"finish_reason":"stop"}]}`)
			})
			in := prompt(tc.route)
			in.Target.Model, in.Target.Effort = tc.model, tc.effort
			if _, err := engine.Run(t.Context(), in, func(Progress) {}); err != nil {
				t.Error(err)
			}
		})
	}
}

func TestNativeDoesNotDropUnsupportedOptions(t *testing.T) {
	engine := NewEngine(func(string) string { return "test-only" })
	engine.client.Transport = roundTrip(func(req *http.Request) (*http.Response, error) {
		t.Fatal("sent unsupported options to a model")
		return nil, nil
	})
	for _, target := range []Target{
		{Route: "deepseek", Model: "deepseek-v4-pro", Effort: "invalid"},
		{Route: "glm", Model: "glm-5.4", Effort: "none"},
		{Route: "glm", Model: "glm-5.4", Executor: "codex"},
		{Route: "gemini", Model: "gemini-4-neon", Effort: "minimal"},
		{Route: "gemini", Model: "model-A", ServiceTier: "priority"},
		{Route: "gemini", Model: "model-A", AccountID: "malformed"},
	} {
		in := prompt(target.Route)
		in.Target = target
		if _, err := engine.Run(t.Context(), in, func(Progress) {}); err == nil {
			t.Error("accepted", target)
		}
	}
}

func TestNativeHonorsAdvertisedEffortRestriction(t *testing.T) {
	var requests atomic.Int32
	engine := injectServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			fmt.Fprint(w, `{"data":[{"id":"deepseek-v4-pro","effort":{"supported_levels":["high","max"],"default_level":"high"}}]}`)
			return
		}
		requests.Add(1)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"choices":[{"message":{"content":"ok"},"finish_reason":"stop"}]}`)
	})
	in := prompt("deepseek")
	in.Target.Model = "deepseek-v4-pro"
	in.Target.Effort = "low"
	catalog, err := engine.Catalog(t.Context(), in.Target)
	if err != nil || len(catalog.Models) != 1 || slices.Contains(catalog.Models[0].Efforts, "low") {
		t.Fatal(catalog, err)
	}
	if _, err := engine.Run(t.Context(), in, nil); err == nil || requests.Load() != 0 {
		t.Fatal("offered effort never announced for this account")
	}
	in.Target.AccountID = strings.Repeat("b", 32)
	if _, err := engine.Run(t.Context(), in, nil); err != nil || requests.Load() != 1 {
		t.Error("account capabilities crossed credential slots", err)
	}
}
