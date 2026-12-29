// Run the renderer against a synthetic desktop bridge. No local model or files are used.
import { chromium, expect } from "@playwright/test";
import { build } from "esbuild";
import { existsSync } from "node:fs";

const bundle = await build({
  entryPoints: ["ui/main.tsx"],
  bundle: true,
  write: false,
  jsx: "automatic",
  outfile: "draft-folder.js",
});
const chrome = existsSync("/Applications/Google Chrome.app");
const browser = await chromium.launch({ channel: chrome ? "chrome" : undefined });

async function fixture(options = {}) {
  const page = await browser.newPage({ locale: "zh-CN", viewport: { width: 1280, height: 850 } });
  page.setDefaultTimeout(4500);
  const errors = [];
  page.on("pageerror", (error) => errors.push(error.message));
  await page.route("**/*", (route) => route.request().isNavigationRequest()
    ? route.fulfill({ contentType: "text/html", body: '<!doctype html><div id="root"></div>' })
    : route.abort());
  await page.goto("https://draft-folder.invalid/");
  await page.evaluate((options) => {
    const firstAccount = "a".repeat(32), nextAccount = "b".repeat(32), judgeAccount = "c".repeat(32);
    const first = { route: "codex", model: "", accountID: firstAccount };
    const spare = { route: "codex", model: "", accountID: nextAccount };
    const judge = { route: "antigravity", model: "", accountID: judgeAccount };
    const root = { id: "project", name: "合成项目", folder: "/fixture/root", workspaces: [
      { id: "w1", name: "W1", folder: "/fixture/w1" },
      { id: "w2", name: "W2", folder: "/fixture/w2" },
    ] };
    const connections = Object.fromEntries(
      ["codex", "antigravity", "cursor", "grok", "pi", "deepseek", "glm", "gemini"].map((key) =>
        [key, { available: ["codex", "antigravity"].includes(key) }],
      ),
    );
    const snap = {
      workspace: {
        revision: 1, activeProject: root.id, projects: [root], chats: [], cards: [],
        preferences: { discoveryDisabled: true },
        agentLinks: { codex: ["codex/" + firstAccount, "codex/" + nextAccount], antigravity: ["antigravity/" + judgeAccount] },
        default: options.combined ? { ...first, executor:"fewpeers" } : first, accounts: [
          { name: "原回答账号", target: first }, { name: "新默认账号", target: spare }, { name: "原评审账号", target: judge },
        ],
      },
      connections,
      accountStatus: Object.fromEntries([firstAccount, nextAccount, judgeAccount].map((id) => [id, { available: true }])),
    };
    if (options.continueWith) {
      snap.workspace.chats.push({
        id: "moved", title: "已移动的对话", projectID: root.id, workspaceID: "w2", updated: Date.now(),
        turns: [{ id: "previous", at: Date.now(), prompt: "上轮问题", permission: options.continueWith,
          scopeRevoked: true, replies: [{ id: "previous-answer", status: "done", text: "上轮回答",
            target: { ...first, model: "answer-old", effort: "medium" } }] }],
      });
    }
    if (options.combined) snap.workspace.agentLinks.fewpeers = ["codex/" + firstAccount, "antigravity/" + judgeAccount];
    window.calls = [];
    window.nextFolder = "";
    window.webkit = { messageHandlers: { fewpeers: { postMessage({ id, method, params }) {
      window.calls.push({ method, params });
      let result = { ok: true };
      switch (method) {
        case "snapshot":
          result = structuredClone(snap);
          break;
        case "models.list": {
          const folder = root.workspaces.find((w) => w.id === params.workspaceID)?.folder ?? root.folder;
          const changed = folder.endsWith("-new") || root.related?.includes("/fixture/root") ||
            window.refreshAnswer && params.target.route === "codex";
          const reviewing = params.target.route === "antigravity";
          const original = {
            id: reviewing ? "review-old" : "answer-old", name: reviewing ? "原评审模型" : "原回答模型",
            efforts: ["medium", "high"], default: !changed, defaultEffort: changed ? "high" : "medium",
          };
          const replacement = {
            id: reviewing ? "review-new" : "answer-new", name: reviewing ? "新评审模型" : "新回答模型",
            efforts: ["medium", "high"], default: changed, defaultEffort: "high",
          };
          result = { models: (options.retire && reviewing && changed || options.retireAnswer && !reviewing && folder.endsWith("w2")) ? [replacement] : [original, replacement] };
          if (window.holdW1 && params.workspaceID === "w1" && !reviewing) {
            window.releaseW1 = () => window.fewpeersReceive({ id, result });
            return;
          }
          break;
        }
        case "native.folder":
          result = { folder: window.nextFolder };
          break;
        case "native.folders":
          result = { folder: window.nextFolder, folders: [window.nextFolder] };
          break;
        case "native.worktrees":
        case "history.list":
          result = { items: [] };
          break;
        case "workspace.save": {
          const item = root.workspaces.find((w) => w.id === params.id);
          Object.assign(item, { name: params.name, folder: params.folder });
          snap.workspace.revision++;
          result = structuredClone(item);
          break;
        }
        case "project.save":
          Object.assign(root, { name: params.name, folder: params.folder, related: params.related });
          snap.workspace.revision++;
          if (options.rotateDefault) snap.workspace.default = spare;
          result = structuredClone(root);
          break;
        case "chat.send":
          result = { id: "submitted" };
          break;
        default:
          throw Error("Unexpected IPC " + method);
      }
      setTimeout(() => window.fewpeersReceive({ id, result }), 0);
    } } } };
  }, options);
  for (const file of bundle.outputFiles) {
    if (file.path.endsWith(".css")) await page.addStyleTag({ content: file.text });
    else await page.addScriptTag({ content: file.text });
  }
  const button = (name, scope = page) => scope.getByRole("button", { name, exact: true });
  const dialog = page.getByRole("dialog");
  async function clickRow(name) {
    await page.locator(".group-head").filter({ has: button(name) }).hover();
    await button(name).click();
  }
  const pick = button("选择模型 1");
  const input = page.getByLabel("输入问题");
  const sent = () => page.evaluate(() => window.calls.filter((c) => c.method === "chat.send").map((c) => c.params));
  const answerLookups = (workspaceID) => page.evaluate((id) => window.calls.filter((c) =>
    c.method === "models.list" && c.params.workspaceID === id && c.params.target.route === "codex",
  ).length, workspaceID);
  await expect(button("新对话")).toBeVisible();
  return {
    page, button, dialog, pick, input, sent, answerLookups,
    select: (name) => clickRow("在 合成项目 / " + name + " 新建对话"),
    async editWorkspace(name, newFolder) {
      await page.evaluate((folder) => { window.nextFolder = folder; }, newFolder);
      await clickRow("管理工作区 合成项目 / " + name);
      await button("编辑工作区").click();
      await button("选择文件夹", dialog).click();
      await button("保存更改", dialog).click();
      await expect(dialog).toHaveCount(0);
    },
    async editProject(newFolder, { keepOldRoot = false } = {}) {
      await page.evaluate((folder) => { window.nextFolder = folder; }, newFolder);
      await clickRow("管理项目 合成项目");
      await button("编辑项目").click();
      await button("选择文件夹", dialog).click();
      await button(keepOldRoot ? "设为主工作区 root-new" : "移除目录 root", dialog).click();
      await button("保存更改", dialog).click();
      await expect(dialog).toHaveCount(0);
    },
    async close() {
      await page.close();
      expect(errors).toEqual([]);
    },
  };
}

async function otherFolder(held) {
  const f = await fixture();
  try {
    if (held) await f.page.evaluate(() => { window.holdW1 = true; });
    await f.select("W1");
    await f.input.fill("W1 草稿");
    if (held) await f.page.waitForFunction(() => !!window.releaseW1);
    else await expect(f.pick).toHaveText("原回答模型");
    const lookups = await f.answerLookups("w1");
    await f.editWorkspace("W2", "/fixture/w2-new");
    if (held) await f.page.evaluate(() => { window.holdW1 = false; window.releaseW1(); });
    await expect(f.pick).toHaveText("原回答模型");
    expect(await f.answerLookups("w1")).toBe(lookups);
    await f.button("发送").click();
    await expect.poll(f.sent).toMatchObject([{ workspaceID: "w1", prompt: "W1 草稿", permission: "smart", targets: [{
      accountID: "a".repeat(32), model: "answer-old", effort: "medium",
    }] }]);
  } finally { await f.close(); }
}

async function sameFolder(retire) {
  const f = await fixture({ retire });
  try {
    await f.select("W1");
    await expect(f.pick).toHaveText("原回答模型");
    await expect(f.button("思考程度 1")).toContainText("中");
    await f.input.fill("保留既有草稿");
    await f.button("加评审").click();
    const reviewPicker = f.button("选择模型 评审1");
    await expect(reviewPicker).toHaveText("原评审模型");
    await expect(f.button("思考程度 评审1")).toContainText("中");
    await f.page.getByLabel("评审要求").fill("逐条复验");
    await f.editWorkspace("W1", "/fixture/w1-new");
    await expect(f.input).toHaveValue("保留既有草稿");
    await expect(f.pick).toHaveText("原回答模型");
    await expect(f.button("思考程度 1")).toContainText("中");
    if (retire) {
      await expect(f.page.getByText("未找到所选型号，请重新选择。", { exact: true })).toBeVisible();
      await f.button("发送").click();
      await expect(f.page.getByRole("alert")).toContainText("不可用");
      expect(await f.sent()).toHaveLength(0);
      await reviewPicker.click();
      await f.page.getByRole("option", { name: "新评审模型", exact: true }).click();
    } else {
      await expect(reviewPicker).toHaveText("原评审模型");
      await expect(f.button("思考程度 评审1")).toContainText("中");
    }
    await f.button("发送").click();
    await expect.poll(f.sent).toMatchObject([{
      workspaceID: "w1", permission: "ask", expectedLocation: { folder: "/fixture/w1-new" },
      targets: [{ accountID: "a".repeat(32), model: "answer-old", effort: "medium" }],
      review: { criteria: "逐条复验", target: {
        accountID: "c".repeat(32), model: retire ? "review-new" : "review-old", effort: retire ? "high" : "medium",
      } },
    }]);
  } finally { await f.close(); }
}

async function mainFolder() {
  const f = await fixture({ rotateDefault: true });
  try {
    await expect(f.pick).toHaveText("原回答模型");
    await expect(f.button("思考程度 1")).toContainText("中");
    await f.editProject("/fixture/root-new");
    await expect(f.pick).toHaveText("原回答模型");
    await f.input.fill("编辑前可见的接收者");
    await f.button("发送").click();
    await expect.poll(f.sent).toMatchObject([{
      workspaceID: "", permission: "ask", expectedLocation: { folder: "/fixture/root-new" },
      targets: [{ accountID: "a".repeat(32), model: "answer-old", effort: "medium" }],
    }]);
  } finally { await f.close(); }
}

async function dormantDraft() {
  const f = await fixture();
  try {
    await f.select("W1");
    await f.input.fill("后台草稿");
    await expect(f.pick).toHaveText("原回答模型");
    await f.button("加评审").click();
    await expect(f.button("选择模型 评审1")).toHaveText("原评审模型");
    await f.page.getByLabel("评审要求").fill("保留已有评审要求");
    await f.select("W2");
    await f.input.fill("当前草稿");
    await expect(f.pick).toHaveText("原回答模型");
    const oldW1Lookups = await f.answerLookups("w1");
    const oldW2Lookups = await f.answerLookups("w2");
    await f.editProject("/fixture/root-new", { keepOldRoot: true });
    await expect.poll(() => f.answerLookups("w2")).toBeGreaterThan(oldW2Lookups);
    await expect(f.input).toHaveValue("当前草稿");
    await expect(f.pick).toHaveText("原回答模型");
    await f.select("W1");
    await expect.poll(() => f.answerLookups("w1")).toBeGreaterThan(oldW1Lookups);
    await expect(f.input).toHaveValue("后台草稿");
    await expect(f.pick).toHaveText("原回答模型");
    await expect(f.button("选择模型 评审1")).toHaveText("原评审模型");
    await f.button("发送").click();
    await expect.poll(f.sent).toMatchObject([{
      workspaceID: "w1", prompt: "后台草稿", permission: "ask", expectedLocation: { folder: "/fixture/w1", related: ["/fixture/root"] },
      targets: [{ accountID: "a".repeat(32), model: "answer-old", effort: "medium" }],
      review: {
        criteria: "保留已有评审要求",
        target: { accountID: "c".repeat(32), model: "review-old", effort: "medium" },
      },
    }]);
  } finally { await f.close(); }
}

async function refreshedByAnotherPicker(retireAnswer) {
  const f = await fixture({ combined:true, retireAnswer });
  try {
    await f.select("W1");
    await expect(f.pick).toHaveText("原回答模型");
    await f.input.fill("换位置时保留我看到的型号");
    await f.button("加评审").click();
    const option = (name) => f.page.getByRole("option", {name, exact:true});
    const reviewer = f.button("选择模型 评审1");
    await f.button("选择评审平台 1").click();
    await option("FewPeers").click();
    await reviewer.click();
    await option("原评审模型").click();
    await reviewer.click();
    await expect(option("刷新列表")).toBeEnabled();
    const calls = await f.answerLookups("w1");
    await f.page.evaluate(() => { window.refreshAnswer = true; });
    await option("刷新列表").click();
    await expect.poll(() => f.answerLookups("w1")).toBeGreaterThan(calls);
    await expect(option("刷新列表")).toBeEnabled();
    await f.page.keyboard.press("Escape");
    await expect(f.pick).toHaveText("原回答模型");
    await f.button("切换工作区").click();
    await option("W2").click();
    if (retireAnswer) {
      await expect(f.page.getByText("未找到所选型号，请重新选择。", {exact:true})).toBeVisible();
      await f.button("发送").click();
      await expect(f.page.getByRole("alert")).toContainText("不可用");
      expect(await f.sent()).toHaveLength(0);
      return;
    }
    await expect(f.pick).toHaveText("原回答模型");
    await expect(f.input).toHaveValue("换位置时保留我看到的型号");
    await f.button("发送").click();
    await expect.poll(f.sent).toMatchObject([{workspaceID:"w2", permission:"ask",
      targets:[{model:"answer-old", effort:"medium", accountID:"a".repeat(32), executor:"fewpeers"}],
      review:{target:{model:"review-old", accountID:"c".repeat(32)}}}]);
  } finally { await f.close(); }
}

async function movedConversation(permission, expected) {
  const f = await fixture({ continueWith: permission });
  try {
    await f.button("对话").click();
    await f.page.locator(".open-chat", { hasText: "已移动的对话" }).click();
    await expect(f.page.locator(".answer")).toContainText("上轮回答");
    await f.input.fill("继续上次的问题");
    await f.button("发送").click();
    await expect.poll(f.sent).toMatchObject([{ chatID: "moved", workspaceID: "w2", permission: expected }]);
  } finally { await f.close(); }
}

try {
  const scenarios = {
    "moved-smart": () => movedConversation("smart", "ask"),
    "moved-readonly": () => movedConversation("readonly", "readonly"),
    refreshed: () => refreshedByAnotherPicker(false),
    "refreshed-retired": () => refreshedByAnotherPicker(true),
    other: () => otherFolder(false),
    "other-pending": () => otherFolder(true),
    current: () => sameFolder(false),
    retired: () => sameFolder(true),
    main: mainFolder,
    dormant: dormantDraft,
  };
  for (const [name, run] of Object.entries(scenarios)) {
    if (process.argv[2] && process.argv[2] !== name) continue;
    await run();
    console.log("Draft folder passed: " + name);
  }
} finally { await browser.close(); }
