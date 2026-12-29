package workbench

import (
	"bytes"
	"fewpeers/internal/agent"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSettingsByAccountAndScope(t *testing.T) {
	dir := t.TempDir()
	s := mustOpen(t, dir)
	p := s.State().Projects[0]
	w, err := s.SaveWorkspace(p.ID, Workspace{Folder: actualDir(t), Name: "另一稿"})
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range []Preferences{{Permission: "full"}, {HistoryDays: 2}, {AnswerLimit: 5}, {ReviewLimit: -2}} {
		if s.SavePreferences(v) == nil {
			t.Fatal("unsafe preference", v)
		}
	}
	if err = s.SavePreferences(Preferences{AnswerLimit: 4, ReviewLimit: 3, HistoryDays: 1, Permission: "ask"}); err != nil {
		t.Fatal(err)
	}
	acct := ds
	acct.AccountID = strings.Repeat("1", 32)
	if err = s.SaveAccount(acct, "我的账号", false); err != nil {
		t.Fatal(err)
	}
	base := ModelRule{Target: acct, Visible: []string{acct.Model, "x"}}
	if err = s.SaveModelRule(base, true); err != nil {
		t.Fatal(err)
	}
	second := base
	second.WorkspaceID = w.ID
	if s.SaveModelRule(second, false) == nil {
		t.Fatal("no project")
	}
	second.ProjectID = p.ID
	second.Target.Executor = "codex"
	second.Target.Model = "x"
	if err = s.SaveModelRule(second, false); err != nil {
		t.Fatal(err)
	}
	second.Visible = []string{"x", "x"}
	if s.SaveModelRule(second, false) == nil {
		t.Fatal("duplicate visible model")
	}
	second.Visible = []string{"other"}
	if s.SaveModelRule(second, false) == nil {
		t.Fatal("excluded default")
	}
	second.Visible = []string{"x", "--exec"}
	if s.SaveModelRule(second, false) == nil {
		t.Fatal("bad argument")
	}
	s.Close()
	s = mustOpen(t, dir)
	st := s.State()
	if st.Preferences.HistoryDays != 1 || len(st.ModelRules) != 2 || st.Default == nil || *st.Default != acct {
		t.Fatal("scope override changed global default")
	}
	if err = s.EditWorkspace(p.ID, w.ID, "delete"); err != nil || len(s.State().ModelRules) != 1 {
		t.Fatal(err)
	}
	if err = s.RemoveAccount(acct); err != nil || len(s.State().ModelRules) != 0 || s.State().Default != nil {
		t.Fatal("orphaned account", err)
	}
}
func TestScopeBindsToolsAndProtectsTokens(t *testing.T) {
	dir := t.TempDir()
	s := mustOpen(t, dir)
	p := s.State().Projects[0]
	w, _ := s.SaveWorkspace(p.ID, Workspace{Folder: actualDir(t), Name: "单独范围"})
	ext := agent.Extension{Name: "日历", Kind: "http", URL: "https://example.test/mcp", ProjectID: p.ID, WorkspaceID: w.ID, Token: "sensitive"}
	if _, err := s.SaveExtension(ext); err == nil {
		t.Fatal("token field accepted")
	}
	ext.Token = ""
	saved, err := s.SaveExtension(ext)
	if err != nil {
		t.Fatal(err)
	}
	if saved.ID == "" || saved.Enabled {
		t.Fatal("unsafe default")
	}
	saved.Enabled = true
	if _, err = s.SaveExtension(saved); err != nil {
		t.Fatal(err)
	}
	again := saved
	again.URL = "https://different.test"
	if _, err = s.SaveExtension(again); err == nil {
		t.Fatal("changed credential destination")
	}
	again = saved
	again.WorkspaceID = "unknown"
	if _, err = s.SaveExtension(again); err == nil {
		t.Fatal("unknown scope")
	}
	bad := agent.Extension{Kind: "stdio", Name: "坏配置", Path: filepath.Join(dir, "test"), Args: []string{"--token", "sensitive"}}
	if _, err = s.SaveExtension(bad); err == nil {
		t.Fatal("secret flag")
	}
	if err = s.EditWorkspace(p.ID, w.ID, "delete"); err != nil || len(s.State().Extensions) > 0 {
		t.Fatal("tool survived scope", err)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, "workspace.json"))
	if bytes.Contains(raw, []byte("sensitive")) {
		t.Fatal("credential persisted")
	}
}
