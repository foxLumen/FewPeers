package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"fewpeers/internal/agent"
	"fewpeers/internal/workbench"
)

// Only compiled into the test executable. Browser tests pass through the real
// service, storage, streaming decoder, tools and pipe. Never call an installed
// agent or let a request reach the network from this process.
type simulated struct{ recorder }

func (*simulated) Available(route string) bool {
	return os.Getenv("FEWPEERS_TEST_EMPTY") == "" && (route == "codex" || route == "antigravity" || route == "grok" || route == "pi")
}
func (*simulated) Catalog(_ context.Context, t agent.Target, _ string) (agent.Catalog, error) {
	list := []agent.ModelInfo{}
	switch t.Route {
	case "codex":
		list = []agent.ModelInfo{
			{ID: "gpt-6.3-astra", Name: "GPT-6.3 Astra", Default: true, Efforts: []string{"medium", "high", "ultra"}, DefaultEffort: "medium", FastTier: "priority"},
			{ID: "gpt-6.2-sol", Name: "GPT-6.2 Sol", Efforts: []string{"low", "high"}, FastTier: "priority"},
			{ID: "gpt-6.2-astra", Name: "GPT-6.2 Astra", Efforts: []string{"high"}},
			{ID: "standard", Name: "standard"}, {ID: "test", Name: "test"},
		}
	case "antigravity":
		list = []agent.ModelInfo{{ID: "gemini-4-neon", Name: "Gemini Neon", Efforts: []string{"low", "high"}}, {ID: "gemini-4-carbon", Name: "Gemini Carbon"}, {ID: "no-echo", Name: "no-echo"}}
	case "grok":
		list = []agent.ModelInfo{{ID: "grok-build", Name: "Grok Build"}, {ID: "grok-fast", Name: "Grok Fast"}}
	case "pi":
		list = []agent.ModelInfo{{ID: "fixture/local", Name: "Local Pi"}, {ID: "fixture/preview", Name: "Preview Pi"}}
	}
	catalog := agent.Catalog{Models: list}
	if t.AccountID == "" {
		switch t.Route {
		case "codex":
			catalog.LoginID = workID
		case "antigravity":
			catalog.LoginID = homeID
		case "grok":
			catalog.LoginID = strings.Repeat("c", 32)
		}
	}
	return catalog, nil
}
func (*simulated) CheckImageInput(_ context.Context, t agent.Target, _ string) error {
	// The cached menu offers vision. Rechecking the real client at dispatch
	// tells us this particular fixture no longer has it.
	if t.Route == "grok" {
		return fmt.Errorf("Grok 不支持图片输入")
	}
	return nil
}
func (*simulated) FilterCatalog(_ context.Context, _ agent.Target, c agent.Catalog) (agent.Catalog, error) {
	return c, nil
}
func (s *simulated) List(ctx context.Context, route, folder string) ([]agent.Session, bool, error) {
	if route != "codex" {
		return nil, false, nil
	}
	items, limited, err := s.recorder.List(ctx, route, folder)
	items[0].Updated = time.Now().Add(-time.Hour).UnixMilli()
	if os.Getenv("FEWPEERS_TEST_GUIDE") == "1" {
		items[0].Title = "手作日的雨天安排"
	}
	return items, limited, err
}
func (s *simulated) Read(ctx context.Context, session agent.Session, folder string) (agent.Session, error) {
	item, err := s.recorder.Read(ctx, session, folder)
	item.Target.Model = "gpt-6.2-sol"
	if os.Getenv("FEWPEERS_TEST_GUIDE") == "1" {
		item.Messages = []agent.Message{
			{Role: "user", Content: "周六可能有雨，户外摊位怎么办？"},
			{Role: "assistant", Content: "周五下午确认天气。若预报有雨，把活动移到图书馆一层。"},
			{Role: "user", Content: "30 位居民都能坐下吗？"},
			{Role: "assistant", Content: "可分为两组，每组 15 人。先确认场地容量和门口的无障碍通道。"},
		}
		item.Details = []agent.HistoryDetail{{Index: 1, Steps: []string{"核对活动时间和场地", "查看文件 · 已完成"}}}
		item.Preview = "手作日的雨天安排"
	}
	return item, err
}
func (*simulated) Run(ctx context.Context, q agent.Request, emit func(agent.Progress)) (agent.Result, error) {
	prompt := q.Messages[len(q.Messages)-1].Content
	if strings.Contains(prompt, "原生历史") && (q.NativeID != "native-private" || q.NativeVersion != fixtureNativeVersion("codex", "latest") || q.Target.Route != "codex" || len(q.Messages) != 1) {
		return agent.Result{}, fmt.Errorf("原生上下文绑定不完整")
	}
	if strings.Contains(prompt, "审批写入") && q.Approve != nil {
		if !q.Approve(ctx, agent.Approval{Title: "允许创建文件？", Detail: "目录 1 · 日历.md"}) {
			return agent.Result{}, fmt.Errorf("未获本次操作授权，已停止")
		}
	}
	answer := fixtureText(prompt, q.Target.Route)
	if agent.HasImages(q.Files) {
		for _, f := range q.Files {
			if f.Kind == "image" {
				pic, err := agent.Picture(f.Image)
				if err != nil {
					return agent.Result{}, err
				}
				emit(agent.Progress{Document: &pic})
				answer = "测试图片已收到"
				if os.Getenv("FEWPEERS_TEST_GUIDE") == "1" {
					answer = "看板中「邀请志愿者」已经开始。建议在邀请函里写明集合地点，并附上雨天备用地址。"
				}
				break
			}
		}
	}
	if strings.Contains(prompt, "等待中断") {
		emit(agent.Progress{Delta: "等待停止"})
		<-ctx.Done()
		return agent.Result{}, ctx.Err()
	}
	if strings.Contains(prompt, "部分失败") && q.Target.Route == "antigravity" {
		return agent.Result{}, fmt.Errorf("此连接暂时不可用")
	}
	text := []rune(answer)
	emit(agent.Progress{Delta: string(text[:len(text)/2])})
	select {
	case <-ctx.Done():
		return agent.Result{}, ctx.Err()
	case <-time.After(90 * time.Millisecond):
	}
	emit(agent.Progress{Delta: string(text[len(text)/2:])})
	id := q.NativeID
	if id == "" {
		id = "private-test-" + q.Target.Route + "-" + rand.Text()
	}
	model := "preview"
	if q.Target.Route == "codex" && q.Target.Model != "" {
		model = q.Target.Model
	}
	if q.Target.Route == "antigravity" && q.Target.Model == "no-echo" {
		model = ""
	}
	return agent.Result{NativeID: id, NativeVersion: fixtureNativeVersion(q.Target.Route, "fixture-turn"), Model: model, InputTokens: 31, OutputTokens: 26, Metrics: agent.Metrics{InputKnown: true, OutputKnown: true, Requests: 1, ModelMS: 76}}, nil
}
func fixtureText(prompt, route string) string {
	switch {
	case strings.Contains(prompt, "检查内联图片"):
		return "![坏图](data:image/png;base64,iVBORw0KGgo=) ![远程示意](https://example.invalid/photo) ![图 1: A/B](data:image/gif;base64,R0lGODlhAQABAIAAAAAAAP///ywAAAAAAQABAAACAUwAOw==)"
	case strings.Contains(prompt, "你是独立评审") && strings.Contains(prompt, "核对预算") && strings.Contains(prompt, "候选 A") && strings.Contains(prompt, "候选 B"):
		return "评审已核对预算"
	case strings.Contains(prompt, "你是独立评审"):
		return "## 评审建议\n\n优先选 B 的场地，保留 A 的互动环节。预算中留出 300 元应急费用。"
	case strings.Contains(prompt, "只保留这句") && !strings.Contains(prompt, "活动提案"):
		return "交接资料正确"
	case strings.Contains(prompt, "邀请函"):
		return "来自测试助手的邀请函"
	case strings.Contains(prompt, "不可信"):
		return "![外链](https://invalid.example/leak) [恶意](javascript:alert(1)) <script>document.body.textContent = 'bad'</script>\\n\\n安全正文"
	case strings.Contains(prompt, "原生历史"):
		return "已在原会话继续"
	case route == "codex":
		return "## 周末手作集市\n\n面向附近的家庭，在社区花园开一场小而轻松的手作集市。\n\n- 场地与布置 **1,200 元**\n- 材料 800 元\n- 茶歇与引导 500 元\n\n用剩下的 500 元作为天气变化的备用金。"
	case route == "antigravity":
		return "## 共享工作坊\n\n选择可容纳 30 人的社区图书馆，分两组轮流体验。\n\n| 项目 | 金额 |\n| --- | ---: |\n| 讲师 | 1,200 元 |\n| 材料 | 900 元 |\n| 活动布置 | 600 元 |\n\n预算内剩余 **300 元**。"
	default:
		return "已完成对照，建议从小规模试办开始。"
	}
}

type testTransport struct{}

func (testTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Header.Get("Authorization") == "" {
		return nil, fmt.Errorf("missing fixture key")
	}
	if req.Method == http.MethodGet && req.URL.Path == "/user/balance" && req.URL.Host == "api.deepseek.com" {
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"is_available":true,"balance_infos":[{"currency":"CNY","total_balance":"16.70"}]}`))}, nil
	}
	if req.Method == http.MethodGet && strings.HasSuffix(req.URL.Path, "/models") {
		ids := []string{"deepseek-flash", "deepseek-v4-pro"}
		switch req.URL.Host {
		case "open.bigmodel.cn":
			ids = []string{"glm-5.4", "glm-5.2"}
		case "generativelanguage.googleapis.com":
			ids = []string{"gemini-4-neon", "gemini-4-carbon", "gemini-4-hydrogen"}
		}
		models := []data{}
		for _, id := range append(ids, "standard", "test-model", "test", "bad-model", "other", "model-a", "model-b") {
			models = append(models, data{"id": id})
		}
		raw, _ := json.Marshal(data{"data": models})
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(string(raw)))}, nil
	}
	var body struct {
		Model    string
		Messages []struct{ Content, Role string }
	}
	if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
		return nil, err
	}
	if body.Model == "bad-model" {
		return &http.Response{StatusCode: 404, Body: io.NopCloser(strings.NewReader("error"))}, nil
	}
	last := body.Messages[len(body.Messages)-1]
	delta := map[string]any{"content": fixtureText(last.Content, "api")}
	reason := "stop"
	if strings.Contains(last.Content, "工具结束信息缺失") {
		delta = map[string]any{"content": "工具调用未完成"}
		reason = "tool_calls"
	} else if strings.Contains(last.Content, "生成文档") && last.Role == "user" {
		delta = map[string]any{"tool_calls": []any{map[string]any{"index": 0, "id": "tool", "type": "function", "function": map[string]any{"name": "create_document", "arguments": `{"name":"工作清单.md","text":"# 工作清单\n\n- 核算预算\n- 确认场地"}`}}}}
		reason = "tool_calls"
	} else if last.Role == "tool" {
		delta = map[string]any{"content": "文档草稿已经准备好。"}
	}
	raw, _ := json.Marshal(map[string]any{"model": body.Model, "choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": reason}}})
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"text/event-stream"}}, Body: io.NopCloser(strings.NewReader("data: " + string(raw) + "\n\ndata: [DONE]\n\n"))}, nil
}

func TestDesktopFixture(t *testing.T) {
	dir := os.Getenv("FEWPEERS_TEST_DIR")
	if dir == "" {
		t.Skip("browser test child only")
	}
	http.DefaultTransport = testTransport{}
	open := workbench.Open
	if os.Getenv("FEWPEERS_TEST_SQLITE") == "1" {
		open = workbench.OpenDesktop
	}
	st, err := open(dir)
	if err != nil {
		t.Fatal("test store")
	}
	defer st.Close()
	b := newBridge(st, &simulated{}, os.Stdout)
	b.projectHome = dir
	defer b.close()
	b.serve(os.Stdin)
}
