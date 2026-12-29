package agent

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

const imageCatalogFixture = `{"data":[{"id":"models/gemini-nano-banana-3"},{"id":"gemini-4-neon","input_modalities":["text"]},{"id":"imagen-future"},{"id":"gemini-unknown-image"}]}`

func imageResponse(body string) *http.Response {
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}
}

func TestGeminiImageExplicitSelection(t *testing.T) {
	photo, err := Picture(photoForTest(t))
	if err != nil {
		t.Fatal(err)
	}
	_, data := photo.ImageData()
	in := prompt("gemini")
	in.Target.Model = "gemini-nano-banana-3"
	in.Target.AccountID = strings.Repeat("f", 32)
	in.Folder = "/private/unused-fixture"
	in.Messages = []Message{{Role: "user", Content: "previous"}, {Role: "assistant", Content: "answer"}, {Role: "user", Content: "edit gemini-secret"}}
	in.Files = []Material{photo, {Name: "引用", Text: "selected words"}}
	calls := 0
	e := NewEngine(func(slot string) string {
		if slot != in.Target.CredentialSlot() {
			t.Fatal("credential slot changed")
		}
		return "gemini-secret"
	})
	e.client.Transport = roundTrip(func(req *http.Request) (*http.Response, error) {
		if req.Method == "GET" {
			return imageResponse(imageCatalogFixture), nil
		}
		calls++
		if req.URL.String() != "https://generativelanguage.googleapis.com/v1beta/interactions" || req.Header.Get("X-Goog-Api-Key") != "gemini-secret" || req.Header.Get("Api-Revision") != "2026-05-20" || req.Header.Get("Authorization") != "" {
			t.Fatal("wrong image channel")
		}
		raw, err := io.ReadAll(req.Body)
		var body struct {
			Model string
			Store *bool
			Input []struct {
				Type    string
				Content []struct {
					Type string
					Text string
					Data string
					Mime string `json:"mime_type"`
				}
			}
		}
		if err != nil || json.Unmarshal(raw, &body) != nil || body.Store == nil || *body.Store || body.Model != in.Target.Model || len(body.Input) != 3 || body.Input[1].Type != "model_output" || body.Input[2].Type != "user_input" {
			t.Fatal("state or role drift")
		}
		parts := body.Input[2].Content
		if len(parts) < 2 || parts[len(parts)-1].Data != data || parts[len(parts)-1].Mime != "image/png" || !strings.Contains(string(raw), "selected words") {
			t.Fatal("missing selected content")
		}
		for _, bad := range []string{"gemini-secret", in.Folder, "previous_interaction_id", "tools"} {
			if strings.Contains(string(raw), bad) {
				t.Fatalf("unexpected %q", bad)
			}
		}
		return imageResponse(`{"model":"gemini-nano-banana-3","status":"completed","steps":[{"type":"thought","content":[{"type":"text","text":"never publish"}]},{"type":"model_output","content":[{"type":"text","text":"ready"},{"type":"image","mime_type":"image/png","data":"` + data + `"}]}],"usage":{"total_input_tokens":17,"total_cached_tokens":3,"total_output_tokens":9}}`), nil
	})
	cat, err := e.Catalog(t.Context(), in.Target)
	if err != nil || len(cat.Models) != 2 || cat.Models[0].ID != "gemini-4-neon" || !cat.Models[1].ImageOutput || cat.Models[0].ImageInput == nil || *cat.Models[0].ImageInput {
		t.Fatal("bad model choices", cat, err)
	}
	var got []Progress
	r, err := e.Run(t.Context(), in, func(p Progress) { got = append(got, p) })
	if err != nil || len(got) != 2 || got[0].Delta != "ready" || got[1].Document == nil || got[1].Document.Image != photo.Image || calls != 1 {
		t.Fatalf("visible data lost: %v (%d outputs)", err, len(got))
	}
	if r.InputTokens != 17 || r.OutputTokens != 9 || r.Metrics.Requests != 1 || r.Metrics.PairedInput != 17 || r.Metrics.CacheRead == nil || *r.Metrics.CacheRead != 3 {
		t.Fatal("usage", r)
	}
	in.Target.Model = "gemini-4-neon"
	if _, err = e.Run(t.Context(), in, nil); err == nil || calls != 1 {
		t.Fatal("ignored explicit text-only metadata")
	}
	in.Target.Model = "gemini-nano-banana-3"
	in.Files = append(in.Files, Material{Kind: "folder", Name: "private", Path: "/private", Stamp: "tag"})
	if _, err = e.Run(t.Context(), in, nil); err == nil || calls != 1 {
		t.Fatal("folder forwarded to tool-free image model")
	}
}

func TestGeminiImageRejectsUntrustedOrBrokenResults(t *testing.T) {
	in := prompt("gemini")
	in.Target.Model = "gemini-nano-banana-3"
	for _, bad := range []string{
		`{"status":"completed","steps":[{"type":"model_output","content":[{"type":"image","uri":"https://invalid.test"}]}]}`,
		`{"status":"completed","steps":[{"type":"model_output","content":[{"type":"text","text":"not complete"},{"type":"image","mime_type":"image/png","data":"abcd"}]}]}`,
		`{"status":"failed","error":{"message":"do not show private response"}}`,
		`{"status":"completed","model":"other","steps":[{"type":"model_output","content":[{"type":"text","text":"drift"}]}]}`,
		`{"status":"completed","steps":[{"type":"thought","content":[{"type":"text","text":"hidden"}]}]}`,
	} {
		calls := 0
		e := NewEngine(func(string) string { return "secret" })
		e.client.Transport = roundTrip(func(req *http.Request) (*http.Response, error) {
			if req.Method == "GET" {
				return imageResponse(imageCatalogFixture), nil
			}
			calls++
			return imageResponse(bad), nil
		})
		result, err := e.Run(t.Context(), in, func(Progress) { t.Error("partial or private data escaped") })
		if err == nil || strings.Contains(err.Error(), "private response") || result.Metrics.Requests != 1 || calls != 1 {
			t.Fatalf("response ambiguity %v calls=%d", err, calls)
		}
	}
}

func TestImageInputCapabilities(t *testing.T) {
	for _, row := range []struct {
		model string
		ok    bool
	}{{"glm-5.1", false}, {"glm-5.2", false}, {"glm-5.3", false}, {"glm-5.3-flash", true}, {"glm-5.4", true}, {"glm-4.6v", true}, {"glm-5v-turbo", true}} {
		if got := CheckMedia(Target{Route: "glm", Model: row.model}, []Material{{Kind: "image"}}); (got == nil) != row.ok {
			t.Errorf("wrong image capability %s", row.model)
		}
	}
}

func TestGeminiImageRejectedResultKeepsReportedModel(t *testing.T) {
	in := prompt("gemini")
	in.Target.Model = "gemini-nano-banana-3"
	for _, tc := range []struct{ status, model, want string }{
		{"completed", "models/other", "other"},
		{"failed", "other", "other"},
		{"failed", "models/gemini-nano-banana-3", in.Target.Model},
		{"completed", "bad model", ""},
		{"failed", "secret", ""},
		{"failed", "", ""},
	} {
		t.Run(tc.status+"-"+tc.model, func(t *testing.T) {
			e := NewEngine(func(string) string { return "secret" })
			calls := 0
			e.client.Transport = roundTrip(func(req *http.Request) (*http.Response, error) {
				if req.Method == "GET" {
					return imageResponse(imageCatalogFixture), nil
				}
				calls++
				body, _ := json.Marshal(map[string]any{"status": tc.status, "model": tc.model, "usage": map[string]int{"total_input_tokens": 93, "total_output_tokens": 12}})
				return imageResponse(string(body)), nil
			})
			got, err := e.Run(t.Context(), in, func(Progress) { t.Error("rejected content escaped") })
			if err == nil || calls != 1 || got.Model != tc.want || got.InputTokens != 93 || got.OutputTokens != 12 || got.Metrics.Requests != 1 {
				t.Fatalf("unexpected rejected usage: model=%q tokens=%d/%d calls=%d error=%v", got.Model, got.InputTokens, got.OutputTokens, calls, err)
			}
		})
	}
}
