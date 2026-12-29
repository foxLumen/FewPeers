//go:build unix

package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func respondTool(w http.ResponseWriter, name, args string) {
	w.Header().Set("Content-Type", "application/json")
	raw, _ := json.Marshal(args)
	fmt.Fprintf(w, `{"choices":[{"message":{"tool_calls":[{"id":"req1","type":"function","function":{"name":%q,"arguments":%s}}]},"finish_reason":"tool_calls"}]}`, name, raw)
}

func respondDone(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	fmt.Fprint(w, `{"choices":[{"message":{"content":"ok"},"finish_reason":"stop"}]}`)
}

func TestEngineOperatesOnAuthorizedFilesWithoutSendingPaths(t *testing.T) {
	main, second := t.TempDir(), t.TempDir()
	seedFile(t, second, "summary.txt", "budget: 123\n"+second)
	in := prompt("deepseek")
	in.Folder = main
	in.Related = []string{second}
	in.Permission = "smart"
	in.Approve = func(context.Context, Approval) bool { t.Fatal("unexpected approval"); return false }
	in.Files = []Material{{Path: filepath.Join(main, "facts.md"), Name: "facts.md", Text: "test"}}
	var hits atomic.Int32
	engine := injectServer(t, func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		body := string(raw)
		if strings.Contains(body, main) || strings.Contains(body, second) || strings.Contains(body, "test-deepseek") {
			t.Error("local data leaked")
		}
		switch hits.Add(1) {
		case 1:
			for _, name := range []string{"list_workspace", "read_workspace_file", "write_workspace_file"} {
				if !strings.Contains(body, name) {
					t.Error("missing tool", name)
				}
			}
			respondTool(w, "list_workspace", `{"root":2,"path":"."}`)
		case 2:
			if !strings.Contains(body, "summary.txt") {
				t.Error("missing directory listing")
			}
			respondTool(w, "read_workspace_file", `{"root":2,"path":"summary.txt"}`)
		case 3:
			if !strings.Contains(body, "budget: 123") {
				t.Error("missing file contents")
			}
			respondTool(w, "write_workspace_file", `{"path":"report.md","text":"final amount: 123"}`)
		case 4:
			if !strings.Contains(body, "已写入") {
				t.Error("missing receipt")
			}
			respondDone(w)
		default:
			t.Error("unnecessary call")
		}
	})
	result, err := engine.Run(t.Context(), in, nil)
	if err != nil || result.Metrics.Requests != 4 {
		t.Fatal(result, err)
	}
	raw, err := os.ReadFile(filepath.Join(main, "report.md"))
	if err != nil || string(raw) != "final amount: 123" {
		t.Fatal(err)
	}
}

func TestEngineStopsOnRefusalAndUnsafeWrite(t *testing.T) {
	for _, scenario := range []string{"readonly", "parallel", "review", "no-approval", "deny", "cancel", "escape", "missing-text", "duplicate", "premature-done"} {
		t.Run(scenario, func(t *testing.T) {
			in := prompt("glm")
			in.Folder = t.TempDir()
			original := seedFile(t, in.Folder, "notes.md", "before")
			in.Permission = "ask"
			if scenario == "readonly" {
				in.Permission = "readonly"
			}
			in.Parallel = scenario == "parallel"
			in.Review = scenario == "review"
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if scenario != "no-approval" {
				in.Approve = func(context.Context, Approval) bool {
					switch scenario {
					case "deny":
						return false
					case "cancel":
						cancel()
						return true
					default:
						t.Error("approval for invalid operation")
						return true
					}
				}
			}
			var hits atomic.Int32
			engine := injectServer(t, func(w http.ResponseWriter, r *http.Request) {
				if hits.Add(1) > 1 {
					w.WriteHeader(500)
					return
				}
				raw, _ := io.ReadAll(r.Body)
				if in.Access() == "readonly" && strings.Contains(string(raw), "write_workspace_file") {
					t.Error("write tool offered to read-only model")
				}
				args := `{"path":"notes.md","text":"forbidden"}`
				switch scenario {
				case "escape":
					args = `{"path":"../escaped.md","text":"forbidden"}`
				case "missing-text":
					args = `{"path":"notes.md"}`
				case "duplicate":
					args = `{"path":"other","path":"notes.md","text":"forbidden"}`
				case "premature-done":
					w.Header().Set("Content-Type", "text/event-stream")
					fmt.Fprintln(w, `data: {"choices":[{"delta":{"tool_calls":[{"id":"a","type":"function","function":{"name":"write_workspace_file","arguments":"{\"path\":\"notes.md\",\"text\":\"forbidden\"}"}}]}}]}`)
					fmt.Fprintln(w, "data: [DONE]")
					return
				}
				respondTool(w, "write_workspace_file", args)
			})
			_, err := engine.Run(ctx, in, nil)
			if err == nil || hits.Load() != 1 {
				t.Error("continued after refusal", err, hits.Load())
			}
			if raw, _ := os.ReadFile(original); string(raw) != "before" {
				t.Fatal("mutated original")
			}
		})
	}
}

func TestEngineLoadsOnlyEnabledScopedSkills(t *testing.T) {
	activePath := seedFile(t, t.TempDir(), "SKILL.md", "---\nname: demo\n---\nEnd with three choices.\n")
	privatePath := seedFile(t, t.TempDir(), "SKILL.md", "hidden rule")
	otherPath := seedFile(t, t.TempDir(), "SKILL.md", "Unrelated global task instructions.")
	in := prompt("gemini")
	in.ProjectID = "A"
	in.WorkspaceID = "special"
	in.Extensions = []Extension{
		{Kind: "skill", Name: "helper", Path: activePath, Enabled: true, ProjectID: "A", WorkspaceID: "special"},
		{Kind: "skill", Name: "other", Path: otherPath, Enabled: true},
		{Kind: "skill", Name: "wrong project", Path: privatePath, Enabled: true, ProjectID: "B"},
		{Kind: "skill", Name: "wrong workspace", Path: privatePath, Enabled: true, ProjectID: "A", WorkspaceID: "other"},
		{Kind: "skill", Name: "disabled", Path: privatePath},
	}
	engine := injectServer(t, func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		body := string(raw)
		if !strings.Contains(body, "End with three choices.") || !strings.Contains(body, "Unrelated global task instructions.") || strings.Contains(body, "hidden rule") || strings.Contains(body, activePath) || strings.Contains(body, privatePath) {
			t.Error("incorrect skill or path exposed")
		}
		if strings.Contains(body, "read_workspace_file") {
			t.Error("unexpected folder access")
		}
		respondDone(w)
	})
	for _, mode := range []string{"answer", "parallel", "review"} {
		in.Parallel, in.Review = mode == "parallel", mode == "review"
		if _, err := engine.Run(t.Context(), in, nil); err != nil {
			t.Fatal(mode, err)
		}
	}
}

func TestEngineRejectsInvalidSkillBeforeModel(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "SKILL.md")
	if err := os.Symlink(seedFile(t, dir, "secret.md", "hidden"), path); err != nil {
		t.Fatal(err)
	}
	in := prompt("glm")
	in.Extensions = []Extension{{Kind: "skill", Name: "skill", Path: path, Enabled: true}}
	engine := NewEngine(func(string) string { return "test-key" })
	engine.client.Transport = roundTrip(func(*http.Request) (*http.Response, error) {
		t.Fatal("issued inference before validation")
		return nil, nil
	})
	if _, err := engine.Run(t.Context(), in, nil); err == nil || strings.Contains(err.Error(), dir) {
		t.Fatal("accepted invalid skill")
	}
}

func TestEngineRejectsAmbiguousFileArguments(t *testing.T) {
	for _, args := range []string{
		`"arguments":"{\"path\":\"one.md\",\"text\":\"a\"}","arguments":"{\"path\":\"two.md\",\"text\":\"b\"}"`,
		`"arguments":"{\"path\":\"one.md\",\"text\":\"a\",\"root\":null}"`,
		`"arguments":"{\"Path\":\"one.md\",\"text\":\"a\"}"`,
	} {
		in := prompt("glm")
		in.Permission = "auto"
		in.Folder = t.TempDir()
		var hits atomic.Int32
		engine := injectServer(t, func(w http.ResponseWriter, r *http.Request) {
			if hits.Add(1) > 1 {
				w.WriteHeader(400)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"choices":[{"message":{"tool_calls":[{"id":"a","type":"function","function":{"name":"write_workspace_file",%s}}]},"finish_reason":"tool_calls"}]}`, args)
		})
		if _, err := engine.Run(t.Context(), in, nil); err == nil || hits.Load() != 1 {
			t.Error("did not stop on malformed write")
		}
		if files, err := os.ReadDir(in.Folder); err != nil || len(files) != 0 {
			t.Error("persisted ambiguous arguments")
		}
	}
}

func TestAgentDoesNotMutateAfterToolBudget(t *testing.T) {
	in := prompt("glm")
	in.Permission = "auto"
	in.Folder = t.TempDir()
	var hits atomic.Int32
	engine := injectServer(t, func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) == 6 {
			respondTool(w, "write_workspace_file", `{"path":"unexpected.md","text":"too late"}`)
			return
		}
		respondTool(w, "calculate", `{"expression":"1+2"}`)
	})
	result, err := engine.Run(t.Context(), in, nil)
	if err == nil || hits.Load() != 6 || result.Metrics.Requests != 6 {
		t.Fatal(err, result)
	}
	if _, err := os.Stat(filepath.Join(in.Folder, "unexpected.md")); !os.IsNotExist(err) {
		t.Error("file changed without a remaining model turn")
	}
}
