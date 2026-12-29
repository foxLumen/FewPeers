// Synthetic renderer and transport. No user files, credentials, or model connections.
import { chromium, expect } from "@playwright/test";
import { build } from "esbuild";
import { existsSync } from "node:fs";

const bundle = await build({
  stdin: {
    loader: "tsx",
    resolveDir: process.cwd(),
    contents: `
      import { useState } from "react";
      import { createRoot } from "react-dom/client";
      import { Conversation, HistoryMessages, TextDialog } from "./ui/chat";
      import { Dialog } from "./ui/kit";
      import { ReviewDialog, TransferDialog, ExampleDialog } from "./ui/collaboration";
      import { CardDialog } from "./ui/board";
      import { ROUTES } from "./ui/model";
      import { invalidateCatalog } from "./ui/catalog";
      import { request } from "./ui/transport";
      import { ShellContext } from "./ui/shell";
      import "./ui/theme.css";
      import "./ui/dialogs.css";
      import "./ui/conversation.css";
      import "./ui/board.css";

      const project = { id: "fair", name: "春日市集", workspaces: [{ id: "april", name: "四月" }] };
      const base = { projectID: project.id, workspaceID: "april" };
      const account = { route: "deepseek", model: "draft", accountID: "studio", executor: "codex" };
      const first = {
        id: "a", status: "done", target: account, modelUsed: "actual",
        text: "## 花园方案\\n\\n**周日**\\n\\n![远程图片](https://invalid.example/a.png) [危险](javascript:alert) <script>throw Error()</script>",
        documents: [{ name: "预算.md", text: "**材料** 300" }],
        actions: ["读取活动安排", "生成预算"], metrics: { inputKnown: true, requestsKnown: true }, outputTokens: 15,
      };
      const second = { id: "b", status: "done", text: "室内方案", target: { route: "codex", model: "draft" } };
      const reviewer = { id: "j", status: "done", text: "评审一", target: { route: "pi", model: "draft" } };
      const loginID = "a".repeat(32);
      const current = { route: "cursor", model: "draft", loginID, effort: "low" };
      const named = { route: "cursor", model: "draft", accountID: loginID, effort: "low" };
      const extra = { id: "k", status: "done", text: "评审二", target: { route: "antigravity", model: "draft" } };
      const turn = {
        id: "spring", at: Date.UTC(2026, 2, 20), prompt: "比较春日活动", context: "未选的背景",
        files: [{ name: "日程.txt", text: "仅本轮附件", path: "/fixture/日程.txt" }], replies: [first],
      };
      const chat = { ...base, id: "chat", title: "活动", turns: [turn] };
      const waiting = { ...extra, status: "running", text: "", actions: ["核对中" + "progress".repeat(76)] };
      const failed = { ...extra, status: "failed", text: "上次结果", error: "评审中断" };
      const compared = { ...turn, replies: [first, second], judge: reviewer, criteria: "上次要求" };
      const earlier = { ...compared, id: "old", prompt: "第一次", replies: [
        { ...first, id: "old-a", text: "花园草稿" }, { ...second, id: "old-b", text: "室内草稿" },
      ] };
      const later = { ...turn, id: "later", prompt: "未来要求", replies: [{ ...first, id: "later-a" }] };
      const png = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=";
      const picture = { name: "现场.png", kind: "image", text: "", image: png };
      const stored = { name: "答图.png", kind: "image", text: "", imageID: "a".repeat(64) };
      const media = {
        target: second.target, preview: "仅引用问答",
        messages: [
          { role: "user", content: "看这张图〔图片〕" },
          { role: "assistant", content: "**这是结果**" },
          { role: "user", content: "〔图片〕" },
        ],
        details: [
          { index: 0, pictures: [picture] },
          { index: 1, steps: ["正在核对", "执行命令 · 已完成"], pictures: [stored] },
          { index: 2, missing: 1, steps: ["还在准备"] },
        ],
      };
      const canvas = document.createElement("canvas");
      canvas.width = 760;
      canvas.height = 180;
      canvas.getContext("2d").fillRect(0,0,760,180);
      const previewMedia = { ...media, details: [{ index: 0, pictures: [{ ...picture, image: canvas.toDataURL() }] }] };
      const retryTurn = { ...compared, judge: {
        id: reviewer.id, status: "failed", text: "先前评审", target: { ...second.target, loginID },
      }, extraJudges: [{ ...failed, target: { ...failed.target, loginID } }] };
      const recovered = { ...second, id: "b-recovered", text: "恢复后的室内方案", target: retryTurn.judge.target,
        documents: [{ ...stored, name: "恢复后的答图.png" }] };
      const samples = {
        brokenPhoto: { ...chat, turns: [], origin: { ...media,
          details: [{ index: 0, pictures: [{...picture, image: "data:image/png;base64,AAAA"}] }],
        } },
        media: { ...chat, turns: [], origin: media },
        mediaRef: { ...chat, turns: [], reference: media },
        photos: { ...chat, turns: [{ ...turn, files: [picture], replies: [{ ...second, documents: [stored] }] }] },

        single: chat,
        subtotal: { ...chat, turns: [{ ...turn, replies: [{ ...second,
          target: { route: "grok", model: "draft" }, inputTokens: 220, outputTokens: 12,
          metrics: { requests: 3, requestsKnown: true, requestsPartial: true, partial: true },
        }] }] },
        files: { ...chat, turns: [{ ...turn, files: [
          { name: "预览.txt", text: "源代码快照", path: "/fixture/代码.ts" },
          { name: "说明", text: "无扩展名的快照", path: "/fixture/说明" },
          { name: "手册.PDF", text: "PDF 文字", path: "/fixture/手册.PDF" },
        ] }] },
        self: { ...chat, turns: [{ ...turn, replies: [second], requestedJudge: reviewer.target }] },
        missing: { ...chat, turns: [{ ...turn, replies: [{...first, target: { ...account, model: "retired" } }] }] },
        empty: { ...chat, turns: [{ ...turn, replies: [{...first, status: "failed", text: "", documents: [] }] }] },
        disconnected: { ...chat, turns: [{ ...turn, replies: [{ ...first, target: second.target }], requestedJudge: account }] },
        only: { ...chat, turns: [{ ...turn, replies: [second] }] },
        source: { ...chat, sourceID: "source" },
        wide: { ...chat, turns: [{ ...turn, replies: [
          { ...first, modelUsed: "MODEL".repeat(30), text: "ANSWER".repeat(300),
            documents: [{ name: "细节".repeat(50) + ".md", text: "明细" }] }, second,
        ] }] },
        compare: { ...chat, turns: [earlier, { ...compared, extraJudges: [extra] }, later] },
        partial: { ...chat, turns: [{ ...turn, replies: [first, { ...second, status: "failed" }],
          requestedJudge: reviewer.target, extraRequested: [{...extra.target, loginID}], criteria: "仅核对完成项" }] },
        append: { ...chat, turns: [compared] },
        cursorAppend: { ...chat, turns: [{ ...turn, judge: { ...reviewer, target: named } }] },
        cursorOptions: { ...chat, turns: [{ ...turn, requestedJudge: current,
          extraRequested: [{ ...current, effort: "high" }] }] },
        cursorAuto: { ...chat, turns: [{ ...turn,
          judge: { ...reviewer, target: { route: "cursor", model: "auto", loginID } } }] },
        cursorSelf: { ...chat, turns: [{ ...turn,
          replies: [{ ...second, target: { route: "cursor", model: "auto", loginID } }],
          requestedJudge: { route: "cursor", model: "default", accountID: loginID } }] },
        cursorSwitched: { ...chat, turns: [{ ...turn,
          replies: [{ ...second, target: { route: "cursor", model: "other", loginID: "b".repeat(32) } }],
          requestedJudge: named }] },
        cursorLegacy: { ...chat, turns: [{ ...turn, judge: { ...failed,
          target: { route: "cursor", model: "draft" } } }] },
        cursorPending: { ...chat, turns: [{ ...turn, requestedJudge: { route: "cursor", model: "draft" } }] },
        retry: { ...chat, turns: [{ ...retryTurn,
          replies: [first, { ...recovered, id: "b", status: "failed", documents: [] }],
        }] },
        retryReady: { ...chat, turns: [{ ...retryTurn, replies: [first, recovered] }] },
        replace: { ...chat, turns: [{ ...compared, judge: { ...failed, target: { ...failed.target, loginID } } }] },
        running: { ...chat, turns: [{ ...compared, extraJudges: [waiting] }] },
        unsaved: { ...chat, turns: [{ ...turn, replies: [{ ...first, status: "unsaved" }] }] },
        writable: { ...chat, turns: [{ ...turn, permission: "ask",
          replies: [{ ...first, target:{ route: "deepseek", model:"draft", accountID:"studio" }, status:"stopped" }] }] },
        stopped: { ...chat, turns: [{ ...turn, replies: [{ ...first, status: "stopped" }] }] },
        origin: { ...chat, turns: [], origin: { target: second.target, preview: "原生正文" } },
        reference: { ...chat, turns: [], reference: { title: "归档资料", target: second.target, preview: "历史摘录" } },
      };
      window.calls = [];
      function record(method, params) { window.calls.push([method, params]); }
      const connections = Object.fromEntries(ROUTES.map(route => [route,
        { available: ["codex", "antigravity", "pi"].includes(route) }]));
      window.webkit = { messageHandlers: { fewpeers: { postMessage: ({ id, method, params }) => {
        record(method, params);
        const result = method === "pictures.read" ? png : method === "models.list" && params.target.route === "cursor" ? {
          loginID: params.target.accountID ? undefined : loginID,
          models: [{ id: "draft", name: "初稿", default: true, efforts: ["low", "high"],
            defaultEffort: "low", fastTier: "fast" }, { id: "default", name: "自动" }],
        } : method === "models.list" ? {
          billingNotice: window.billingNotice,
          loginID: params.target.loginID,
          models: [{ id: "draft", name: "初稿", default: true }, { id: "check", name: "复核" }],
        } : { ok: true, saved: true };
        const fail = window.rejectNext === method;
        if (fail) window.rejectNext = "";
        const respond = () => window.fewpeersReceive({ id, result, error: fail ? "临时不可用" : undefined });
        if (method === window.hold) window.release = respond;
        else respond();
      } } } };
      function Fixture({ name, options }) {
        const [chat, setChat] = useState(samples[name]);
        window.updateChat = name => setChat(samples[name]);
        const [notice, toast] = useState("");
        const [panel, show] = useState();
        const close = () => show(undefined);
        window.example = () => show({ type: "example" });
        window.previewMedia = () => show({ type: "preview" });
        const workspace = {
          preferences: options.preferences, projects: [project],
          extensions: options.skills ? [
            {kind:"skill",name:"校对清单",enabled:true,projectID:project.id},
            {kind:"skill",name:"无关技能",enabled:true,projectID:"elsewhere"},
            {kind:"skill",name:"禁用技能",enabled:false},
            {kind:"skill",name:"别的分支",enabled:true,workspaceID:"elsewhere"},
          ] : [],
          chats: [chat, { id: "source", projectID: project.id, title: "另一工作区的旧方案", workspaceID: options.sourceWorkspace }],
          cards: options.linked ? [{ ...base, title: "跟进预算", id: "card", chatID: "chat", stage: "todo" }] : [],
          accounts: [{ name: "工作室", target: account }],
        };
        const snap = { workspace, connections, accountStatus: { studio: { available: !options.offline } } };
        if (name.startsWith("cursor")) {
          snap.connections = { ...connections, cursor: { available: true } };
          workspace.accounts.push({ name: "工作登录", target: named });
          snap.accountStatus[loginID] = { available: true };
        }
        const shell = {
          snap, project, workspaceID: base.workspaceID, chat, page: "chat", draft: { targets: [account] },
          show, toast, select: (...args) => { record("select", args); close(); },
          action: async (method, params) => {
            const result = await request(method, params);
            // Shell.action resolves on acceptance, even if the next snapshot fails.
            await shell.refresh().catch(() => toast("操作已完成，列表正在刷新，不必重复操作。"));
            return result;
          },
          refresh: async () => {
            record("refresh");
            if (options.failRefresh) throw Error("刷新失败");
            return snap;
          },
          submitQuestion: async (params) => {
            record("chat.send", params);
            if (window.hold === "chat.send") await new Promise(resolve => { window.release = resolve; });
            return options.failRefresh ? undefined : "new-chat";
          },
        };
        return <ShellContext.Provider value={shell}>
          <Conversation chat={chat}/>
          {panel?.type === "text" && <TextDialog {...panel} close={close}/>}
          {panel?.type === "preview" && <Dialog title="找对话" close={close}>
            <HistoryMessages source={previewMedia}/>
          </Dialog>}
          {panel?.type === "judge" && <ReviewDialog {...panel} close={close}/>}
          {panel?.type === "transfer" && <TransferDialog data={panel} close={close}/>}
          {panel?.type === "card" && <CardDialog data={panel} close={close}/>}
          {panel?.type === "example" && <ExampleDialog close={close}/>}
          <output>{notice}</output>
        </ShellContext.Provider>;
      }
      const root = createRoot(document.getElementById("root"));
      let next = 0;
      window.display = (name, options) => {
        window.calls = []; window.hold = window.release = undefined;
        window.billingNotice = options.billingNotice;
        invalidateCatalog();
        root.render(<Fixture name={name} key={++next} options={options}/>);
      };
    `,
  },
  // The composer owns sending and stopping; keep this test independent of its build.
  plugins: [
    {
      name: "chat-only",
      setup(build) {
        build.onResolve({ filter: /^\.\/composer$/ }, () => ({ path: "composer", namespace: "fixture" }));
        build.onLoad({ filter: /.*/, namespace: "fixture" }, () => ({
          contents: "export function Composer() { return null; }",
        }));
      },
    },
  ],
  outfile: "chat-fixture.js",
  platform: "browser",
  jsx: "automatic",
  bundle: true,
  write: false,
  define: { "process.env.NODE_ENV": '"production"' },
});

const browser = await chromium.launch({
  channel: existsSync("/Applications/Google Chrome.app") ? "chrome" : undefined,
});
try {
  const page = await browser.newPage({ viewport: { width: 960, height: 730 }, locale: "zh-CN" });
  page.setDefaultTimeout(6000);
  const errors = [];
  page.on("pageerror", (error) => errors.push(String(error)));
  await page.route("**/*", (route) => {
    errors.push("unexpected network request");
    return route.abort();
  });
  await page.setContent('<div id="root" style="display:flex;flex-direction:column"></div>');
  for (const file of bundle.outputFiles) {
    if (file.path.endsWith(".css")) await page.addStyleTag({ content: file.text });
    else await page.addScriptTag({ content: file.text });
  }
  const show = (name, options = {}) =>
    page.evaluate(
      async (args) => {
        window.display(...args);
        await new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve)));
      },
      [name, options],
    );
  const calls = (method) =>
    page.evaluate((m) => window.calls.filter(([key]) => key === m).map(([, p]) => p), method);
  const dialog = page.getByRole("dialog");
  const button = (name, parent = page) => parent.getByRole("button", { name, exact: true });
  const option = (name) => dialog.getByRole("option", { name, exact: true });
  const close = () => button("关闭", dialog).click();
  const criteria = dialog.getByLabel("评审要求");
  const preview = dialog.getByLabel("交接内容");
  const prompt = dialog.getByLabel("下一步要求");
  const judge = page.getByRole("article", { name: "评审意见" });
  const review = () => button("开始评审", dialog).click();
  const send = () => button("开始新对话", dialog).click();
  async function fit() {
    for (const node of await page.locator(".chat-scroll, .answer, .dialog-body, .dialog-foot").all()) {
      expect(await node.evaluate((el) => el.scrollWidth <= el.clientWidth + 1)).toBe(true);
    }
  }

  // Verify actual image decoding, the lazy desktop handle, and its error path.
  const decoded = async locator => {
    await locator.scrollIntoViewIfNeeded();
    await expect.poll(() => locator.evaluate(image => image.complete && image.naturalWidth > 0)).toBe(true);
  };
  await show("photos");
  await decoded(page.locator(".user-message img"));
  await decoded(page.locator(".answer img"));
  await button("查看图片 答图.png").click();
  await decoded(dialog.locator("img"));
  await close();
  await page.evaluate(() => (window.rejectNext = "pictures.read"));
  await show("media");
  const transcript = page.locator(".history-transcript");
  await expect(transcript.locator(".answer")).toHaveCount(1);
  await expect(transcript.locator(".answer .markdown strong")).toHaveText("这是结果");
  await expect(transcript.locator(".bubble")).toHaveText("看这张图");
  await expect(transcript).toContainText("原图不可用");
  await decoded(transcript.locator(".user-message img"));
  await button("重新载入图片").click();
  await decoded(transcript.locator(".answer img"));
  await expect(transcript.getByText("正在核对")).not.toBeVisible();
  await transcript.locator(".answer summary").click();
  await expect(transcript.getByText("正在核对")).toBeVisible();
  await expect(transcript.getByText("执行命令 · 已完成")).toBeVisible();
  await expect(transcript.getByText("还在准备")).not.toBeVisible();
  await expect(transcript.locator("summary")).toHaveCount(2);
  await fit();
  await button("引用到新对话").click();
  await expect(preview).toHaveValue("仅引用问答");
  await close();
  await show("mediaRef");
  await decoded(transcript.locator(".answer img"));
  await page.evaluate(() => window.previewMedia());
  const inlinePhoto = button("查看图片 现场.png", dialog);
  await decoded(inlinePhoto.locator("img"));
  const width = () => inlinePhoto.evaluate(node => node.clientWidth);
  const originalWidth = await width();
  await inlinePhoto.click();
  await expect(dialog).toHaveAccessibleName("找对话");
  await expect.poll(width).toBeGreaterThan(originalWidth);
  await fit();
  await inlinePhoto.click();
  await expect.poll(width).toBe(originalWidth);
  await close();
  await show("brokenPhoto");
  await expect(transcript.getByText("图片已损坏")).toBeVisible();
  expect(await calls("chat.send")).toHaveLength(0);
  expect(errors).toEqual([]);

  await show("subtotal");
  await page.locator(".execution summary").click();
  await expect(page.locator(".execution")).toContainText("已知模型请求 3 次");
  await show("single", { failRefresh: true });
  await expect(button("邀请评审")).toBeVisible();
  await expect(page.locator(".answer-head")).toContainText("Codex");
  await expect(page.locator(".answer-head")).toContainText("actual");
  await expect(page.locator(".answer-head")).toContainText("工作室");
  await expect(page.locator(".answer-head")).toContainText("API");
  await expect(page.locator(".markdown img, .markdown a, .markdown script")).toHaveCount(0);
  await expect(page.getByRole("heading", { name: "花园方案" })).toBeVisible();
  await page.locator(".execution summary").click();
  await expect(page.locator(".execution")).toContainText("输入 0");
  await expect(page.locator(".execution")).toContainText("输出 15");
  await expect(page.locator(".execution")).toContainText("模型请求 0 次");
  await button("复制回答").click();
  expect((await calls("native.copy"))[0].text).toContain("预算.md");
  await button("日程.txt").click();
  await expect(dialog).toContainText("仅本轮附件");
  await page.evaluate(() => (window.rejectNext = "native.open"));
  await button("打开文件").click();
  await expect(dialog.getByRole("alert")).toContainText("临时不可用");
  await button("在访达中显示").click();
  expect(await calls("native.reveal")).toEqual([{ path: "/fixture/日程.txt" }]);
  await close();
  await button("预算.md").click();
  await expect(dialog.locator(".markdown strong")).toHaveText("材料");
  await expect(button("打开文件")).toHaveCount(0);
  await button("另存文档").click();
  expect(await calls("native.save")).toEqual([{ name: "预算.md", text: "**材料** 300" }]);

  await button("邀请评审").click();
  await expect(dialog).toContainText("只读");
  await criteria.fill("核对时间");
  await button("加评审", dialog).click();
  await expect(dialog.locator('[data-member="评审"]')).toHaveCount(2);
  await expect(button("加评审", dialog)).toHaveCount(0);
  await button("选择模型 评审2").click();
  await expect(dialog).toHaveCount(1);
  await option("复核").click();
  await review();
  await expect(dialog).toHaveCount(0);
  await expect(page.locator("output")).toContainText("不必重复");
  expect(await calls("chat.review")).toEqual([
    {
      chatID: "chat",
      turnID: "spring",
      expectedReplies: ["a"],
      criteria: "核对时间",
      target: { route: "antigravity", model: "draft" },
      more: [{ route: "pi", model: "check" }],
    },
  ]);

  // Reject a candidate that resolves to the original model until explicitly confirmed.
  await show("self");
  await button("邀请评审").click();
  await button("选择评审平台 1", dialog).click();
  await option("Codex").click();
  await button("选择模型 评审1", dialog).click();
  await option("初稿").click();
  const selfReview = dialog.getByRole("checkbox", { name: /同一模型/ });
  await expect(button("开始评审", dialog)).toBeDisabled();
  await selfReview.check();
  await page.evaluate(() => (window.rejectNext = "chat.review"));
  await review();
  await expect(dialog.getByRole("alert")).toContainText("临时不可用");
  await expect(button("开始评审", dialog)).toBeEnabled();
  await review();
  expect(await calls("chat.review")).toEqual(Array(2).fill(expect.objectContaining({
    expectedReplies: ["b"], selfConfirmed: true,
  })));
  await expect(dialog).toHaveCount(0);
  await show("disconnected", { offline: true });
  await button("邀请评审").click();
  await expect(button("开始评审", dialog)).toBeDisabled();
  await expect(button("检查账号", dialog)).toBeVisible();
  expect(await calls("chat.review")).toHaveLength(0);
  await close();

  await show("only", { preferences: { reviewLimit: 3 } });
  await button("邀请评审").click();
  await button("加评审", dialog).click();
  await button("加评审", dialog).click();
  await expect(dialog.locator('[data-member="评审"]')).toHaveCount(3);
  await expect(button("加评审", dialog)).toHaveCount(0);
  await review();
  const [three] = await calls("chat.review");
  expect(three.more).toHaveLength(2);
  expect(new Set([three.target, ...three.more].map((t) => t.route + t.model)).size).toBe(3);
  await show("empty");
  await expect(button("邀请评审")).toHaveCount(0);
  await expect(button("重试")).toHaveCount(1);
  await show("partial");
  await expect(page.locator(".review-strip")).toContainText("尚未评审");
  await button("邀请评审").click();
  await expect(criteria).toHaveValue("仅核对完成项");
  await expect(dialog.locator(".summary-box summary")).toHaveCount(1);
  await button("查看原问题和资料", dialog).click();
  await expect(dialog).toContainText("未选的背景");
  await expect(dialog).toContainText("仅本轮附件");
  await expect(dialog).not.toContainText("室内方案");
  await expect(dialog).not.toContainText("/fixture/");
  await expect(dialog.locator('[data-member="评审"]')).toHaveCount(2);
  await button("移除评审者 2").click();
  await review();
  expect(await calls("chat.review")).toEqual([
    expect.objectContaining({ target: { route: "pi", model: "draft" } }),
  ]);
  await show("append");
  await button("追加评审").click();
  await expect(criteria).toHaveValue("上次要求");
  await expect(criteria).not.toBeEditable();
  await expect(button("加评审", dialog)).toHaveCount(0);
  await review();
  expect(await calls("chat.review")).toEqual([expect.objectContaining({ criteria: "上次要求" })]);
  await show("append");
  await button("追加评审").click();
  await button("选择评审平台 1", dialog).click();
  await option("Codex").click();
  await button("选择模型 评审1", dialog).click();
  await option("初稿").click();
  await expect(button("开始评审", dialog)).toBeDisabled();
  expect(await calls("chat.review")).toHaveLength(0);
  await selfReview.check();
  await review();
  expect(await calls("chat.review")).toEqual([expect.objectContaining({
    expectedReplies: ["a", "b"], selfConfirmed: true,
  })]);
  await show("append", { preferences: { reviewLimit: 1 } });
  await expect(button("追加评审")).toHaveCount(0);

  // A saved login and the same current login have one vote per combination.
  await show("cursorAppend");
  await button("追加评审").click();
  await button("选择评审平台 1", dialog).click();
  await option("Cursor").click();
  await button("选择模型 评审1", dialog).click();
  await option("初稿").click();
  await expect(dialog.getByRole("alert")).toContainText("已参加本轮评审");
  await expect(button("开始评审", dialog)).toBeDisabled();
  expect(await calls("chat.review")).toHaveLength(0);
  await button("思考程度 评审1").click();
  await option("高").click();
  await review();
  expect((await calls("chat.review"))[0].target).toEqual({
    route: "cursor", model: "draft", loginID: "a".repeat(32), effort: "high",
  });

  await show("cursorOptions");
  await button("邀请评审").click();
  await expect(button("思考程度 评审2", dialog)).toContainText("高");
  await expect(button("开始评审", dialog)).toBeEnabled();
  await button("思考程度 评审2").click();
  await option("低").click();
  await expect(button("开始评审", dialog)).toBeDisabled();
  await button("快速模式 评审2").click();
  await review();
  const [pair] = await calls("chat.review");
  expect(pair.target.effort).toBe("low");
  expect(pair.more).toEqual([{ ...pair.target, serviceTier: "fast" }]);

  await show("cursorAuto");
  await button("追加评审").click();
  await button("选择评审平台 1", dialog).click();
  await option("Cursor").click();
  await button("选择模型 评审1", dialog).click();
  await option("自动").click();
  await expect(dialog.getByRole("alert")).toContainText("已参加本轮评审");
  await expect(button("开始评审", dialog)).toBeDisabled();
  expect(await calls("chat.review")).toHaveLength(0);
  await close();

  await show("cursorSelf");
  await button("邀请评审").click();
  await expect(button("开始评审", dialog)).toBeDisabled();
  await selfReview.check();
  await review();
  expect((await calls("chat.review"))[0].target).toEqual({
    route: "cursor", model: "default", accountID: "a".repeat(32),
  });
  await show("cursorSwitched");
  await button("邀请评审").click();
  await expect(dialog.getByRole("alert")).toContainText("一致的本机登录");
  await expect(button("开始评审", dialog)).toBeDisabled();
  expect(await calls("chat.review")).toHaveLength(0);
  await close();

  for (const [sample, action, source] of [["cursorLegacy", "重新评审", "k"], ["cursorPending", "邀请评审", "spring"]]) {
    await show(sample);
    await button(action).click();
    await expect(button("选择模型 评审1", dialog)).toContainText("初稿");
    await expect(button("开始评审", dialog)).toBeDisabled({ timeout: 1100 });
    const agree = dialog.getByRole("checkbox", { name: /工作登录/ });
    await agree.check();
    await expect(button("开始评审", dialog)).toBeEnabled();
    await button("思考程度 评审1").click();
    await option("高").click();
    await expect(agree).not.toBeChecked();
    await expect(button("开始评审", dialog)).toBeDisabled();
    expect(await calls("chat.review")).toHaveLength(0);
    await agree.check();
    await review();
    expect(await calls("chat.review")).toEqual([expect.objectContaining({
      reassignFrom: source, expectedReplies: ["a"],
      target: expect.objectContaining({route:"cursor", loginID:"a".repeat(32), effort:"high"}),
    })]);
  }
  await show("retry");
  await expect(judge).toHaveCount(2);
  await expect(judge.last()).toContainText("上次结果");
  await expect(button("追加评审")).toHaveCount(0);
  await button("重试").click();
  expect(await calls("chat.retry")).toEqual([{ chatID: "chat", replyID: "b" }]);
  await page.evaluate(() => window.updateChat("retryReady"));
  await button("重新评审", judge.first()).click();
  await expect(dialog).toContainText("2 份完整回答");
  await dialog.locator("summary").filter({ hasText: /^B/ }).click();
  await expect(dialog).toContainText("恢复后的室内方案");
  await expect(dialog).toContainText("恢复后的答图.png");
  await decoded(dialog.getByRole("img", { name: "恢复后的答图.png" }));
  const retryPicture = button("查看图片 恢复后的答图.png", dialog);
  await retryPicture.click();
  await expect(retryPicture).toHaveAttribute("title", "缩小图片");
  await expect(button("加评审", dialog)).toHaveCount(0);
  await expect(criteria).toHaveAttribute("readonly", "");
  await expect(selfReview).not.toBeChecked();
  await expect(button("开始评审", dialog)).toBeDisabled();
  expect(await calls("chat.review")).toHaveLength(0);
  await selfReview.check();
  await review();
  expect(await calls("chat.review")).toEqual([expect.objectContaining({
    retryReplyID: "j", expectedReplies: ["a", "b-recovered"], selfConfirmed: true,
    target: { route: "codex", model: "draft", loginID: "a".repeat(32) },
  })]);
  expect((await calls("chat.review"))[0].more).toBeUndefined();
  expect(await calls("chat.retry")).toEqual([{ chatID: "chat", replyID: "b" }]);

  await button("重新评审", judge.last()).click();
  await expect(dialog).toContainText("2 份完整回答");
  await expect(selfReview).toHaveCount(0);
  await button("选择评审平台 1", dialog).click();
  await option("Pi").click();
  await expect(button("选择模型 评审1", dialog)).toContainText("初稿");
  await review();
  expect(await calls("chat.review")).toHaveLength(2);
  expect((await calls("chat.review"))[1]).toEqual(expect.objectContaining({
    retryReplyID: "k", expectedReplies: ["a", "b-recovered"],
    target: { route: "pi", model: "draft" },
  }));
  expect((await calls("chat.review"))[1].more).toBeUndefined();
  expect(await calls("chat.retry")).toHaveLength(1);
  await show("replace");
  await button("重新评审", judge).click();
  await criteria.fill("单独改要求");
  await button("选择模型 评审1").click();
  await option("复核").click();
  await review();
  expect(await calls("chat.review")).toEqual([
    expect.objectContaining({
      target: { route: "antigravity", model: "check", loginID: "a".repeat(32) },
      criteria: "单独改要求",
    }),
  ]);
  await show("running");
  await expect(judge.last()).toContainText("核对中");
  expect(await judge.last().locator(".execution summary").evaluate(node => node.clientHeight)).toBeLessThan(45);
  await fit();
  await expect(button("邀请评审")).toHaveCount(0);
  await expect(button("重新评审")).toHaveCount(0);
  await show("unsaved");
  await expect(button("邀请评审")).toHaveCount(0);
  await button("重新保存").click();
  expect(await calls("chat.savePending")).toEqual([{ chatID: "chat", replyID: "a" }]);
  expect(await calls("chat.retry")).toHaveLength(0);
  // A successful save can turn the same reply into a stopped response.
  await page.evaluate(() => window.updateChat("stopped"));
  await expect(button("重试")).toBeEnabled();
  await show("writable", { skills: true });
  await expect(page.locator(".reply-error")).toContainText("已生效的改动不会自动撤销");
  const skills = page.locator(".skill-notice");
  await expect(skills).toContainText("1 项技能");
  await skills.locator("summary").click();
  await expect(skills).toContainText("校对清单");
  await expect(skills).toContainText("DeepSeek");
  await expect(skills).not.toContainText(/无关技能|禁用技能|别的分支/);
  await show("stopped", { failRefresh: true });
  await expect(page.locator(".skill-notice")).toHaveCount(0);
  await button("重试").click();
  await expect(button("重试")).toBeDisabled();
  expect(await calls("chat.retry")).toEqual([{ chatID: "chat", replyID: "a" }]);
  await show("stopped", { offline: true });
  await expect(button("重试")).toHaveCount(0);
  await expect(button("检查连接")).toBeVisible();

  await page.setViewportSize({ width: 620, height: 550 });
  await show("wide");
  await fit();
  await show("compare");
  await fit();
  const middle = page.locator(".round").nth(1);
  const a = middle.locator(".answer").first();
  await expect(middle.locator("article.judge .markdown")).toHaveCount(2);
  await expect(middle.locator(".answer-head .model-meta").nth(1)).toContainText("所选型号");
  await button("接着做", a).click();
  await expect(preview).toHaveValue(/预算.md/);
  await expect(preview).not.toHaveValue(/室内|未选|仅本轮|评审|未来|花园草稿/);
  await fit();
  await button("选择接手平台 1").click();
  await option("Codex").click();
  await expect(button("对话权限")).toContainText("只读");
  await button("对话权限").click();
  await option("完全访问").click();
  await button("添加接手者").click();
  await expect(dialog.locator(".permission-pick")).toContainText("只读");
  await button("移除接手者 2").click();
  await expect(button("对话权限")).toContainText("只读");
  await button("添加接手者").click();
  await preview.fill("只带这份摘要");
  await prompt.fill("起草邀请函");
  await send();
  await expect(dialog).toHaveCount(0);
  const [question] = await calls("chat.send");
  expect(question).toEqual({
    projectID: "fair",
    workspaceID: "april",
    sourceID: "chat",
    context: "只带这份摘要",
    prompt: "起草邀请函",
    permission: "readonly",
    targets: [
      { route: "codex", model: "draft" },
      { route: "antigravity", model: "draft" },
    ],
  });
  await show("compare", { failRefresh: true });
  await button("从这里分叉", a).click();
  await expect(preview).toHaveValue(/花园草稿/);
  await expect(preview).not.toHaveValue(/室内|评审一|未来/);
  await preview.fill("已编辑");
  await button("只用所选问答").click();
  await expect(preview).toHaveValue("已编辑");
  await button("确认替换已编辑的内容").click();
  await expect(preview).not.toHaveValue(/花园草稿|室内|未选|仅本轮|评审|未来/);
  await prompt.fill("只读下一步");
  await send();
  await expect(dialog).toHaveCount(0);
  expect(await calls("chat.send")).toHaveLength(1);
  expect(await calls("select")).toHaveLength(0);

  await show("compare");
  await button("接着做", middle.locator(".judge").last()).click();
  await expect(preview).toHaveValue(/评审二/);
  await expect(preview).not.toHaveValue(/评审一|花园|室内|未选|未来/);
  await prompt.fill("继续");
  await page.evaluate(() => (window.hold = "chat.send"));
  await send();
  await page.waitForFunction(() => window.release !== undefined);
  await close();
  await button("邀请评审", page.locator(".round").last()).click();
  await page.evaluate(() => window.release());
  await expect(criteria).toBeVisible();
  expect(await calls("select")).toHaveLength(0);
  await close();

  // No retargeting if a saved model has been removed from this account's catalog.
  await show("missing");
  await button("从这里分叉").click();
  await prompt.fill("继续");
  await send();
  await expect(dialog.getByRole("alert")).toContainText("所选型号当前不可用");
  expect(await calls("chat.send")).toHaveLength(0);
  await close();
  await show("only", { billingNotice: "无法确认计费路径" });
  await button("从这里分叉").click();
  await prompt.fill("只用原订阅");
  await send();
  await expect(dialog.getByRole("alert")).toContainText("无法确认计费路径");
  expect(await calls("chat.send")).toHaveLength(0);
  await close();
  await show("only", { preferences: { answerLimit: 1 } });
  await button("从这里分叉").click();
  await expect(button("添加接手者")).toHaveCount(0);
  await button("对话权限").click();
  await expect(dialog.getByRole("option")).toHaveCount(5);
  await option("完全访问").click();
  await prompt.fill("检查工作区");
  await send();
  expect((await calls("chat.send"))[0].permission).toBe("full");
  expect((await calls("chat.send"))[0]).not.toHaveProperty("fullConfirmed");
  await expect(dialog).toHaveCount(0);

  // No request after closing during catalog resolution. A dismissed review cannot
  // close a newer dialog when the bridge eventually acknowledges it.
  await show("only");
  await page.evaluate(() => (window.hold = "models.list"));
  await button("邀请评审").click();
  await page.waitForFunction(() => window.release !== undefined);
  await review();
  await expect(button("开始评审", dialog)).toBeDisabled();
  await close();
  await page.evaluate(() => window.release());
  expect(await calls("chat.review")).toHaveLength(0);
  await show("only");
  await button("邀请评审").click();
  await page.evaluate(() => (window.hold = "chat.review"));
  await review();
  await page.waitForFunction(() => window.release !== undefined);
  await expect(button("正在提交…", dialog)).toBeDisabled();
  await expect(button("取消", dialog)).toHaveCount(0);
  await expect(button("关闭窗口", dialog)).toBeEnabled();
  await close();
  await button("接着做").click();
  await page.evaluate(() => window.release());
  await expect(preview).toBeVisible();
  expect(await calls("chat.review")).toHaveLength(1);
  await close();
  await show("stopped");
  await button("接着做").click();
  await button("带上此前完整对话").click();
  await expect(preview).toHaveValue(/花园方案/);
  await preview.fill("文".repeat(80001));
  await prompt.fill("整理");
  await expect(button("开始新对话", dialog)).toBeDisabled();
  await close();
  await show("files");
  for (const [name, path] of [
    ["预览.txt", "/fixture/代码.ts"],
    ["说明", "/fixture/说明"],
  ]) {
    await button(name).click();
    await expect(dialog).toContainText("快照");
    await expect(button("打开文件", dialog)).toHaveCount(0);
    await button("在访达中显示").click();
    expect((await calls("native.reveal")).at(-1)).toEqual({ path });
    await close();
  }
  await button("手册.PDF").click();
  await button("打开文件").click();
  expect(await calls("native.open")).toEqual([{ path: "/fixture/手册.PDF" }]);
  await close();
  await show("source");
  await button("查看来源对话").click();
  expect(await calls("select")).toEqual([["fair", "source"]]);
  await show("source", { sourceWorkspace: "archived" });
  await expect(button("查看来源对话")).toBeDisabled();
  await show("origin");
  await expect(page.locator(".origin")).toContainText("Codex 原会话");
  await show("reference");
  await expect(page.locator(".origin")).toContainText("历史摘录");
  await expect(page.locator(".origin")).not.toContainText("在这里发送会继续原会话");
  await button("引用到新对话").click();
  await expect(preview).toHaveValue("历史摘录");
  await prompt.fill("重新起草");
  await send();
  const [reference] = await calls("chat.send");
  expect(reference).toMatchObject({ context: "历史摘录", sourceID: "chat", permission: "readonly" });
  expect(reference).not.toHaveProperty("chatID");
  await show("single");
  await button("加入看板").click();
  await expect(dialog.getByLabel("关联对话")).toHaveValue("chat");
  await close();
  await show("single", { linked: true });
  await button("查看关联任务").click();
  await button("解除关联").click();
  await button("保存更改").click();
  expect(await calls("card.save")).toEqual([
    expect.objectContaining({ id: "card", chatID: "", workspaceID: "april" }),
  ]);
  await page.evaluate(() => window.example());
  await expect(dialog).toContainText("离线示例");
  await button("查看评审").click();
  await button("准备交接").click();
  await close();
  expect(await calls("chat.send")).toHaveLength(0);
  expect(await calls("chat.review")).toHaveLength(0);
  expect(errors).toEqual([]);
  console.log("Chat view passed");
} finally {
  await browser.close();
}
