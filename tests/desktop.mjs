import { test, expect } from "@playwright/test";
import { readFile } from "node:fs/promises";
import { join } from "node:path";
import { workbench, ask, chooseParallel } from "./support.mjs";

const button = (page, name) => page.getByRole("button", { name, exact: true });
const option = (page, name) => page.getByRole("option", { name, exact: true });
const stateOf = async (app) => JSON.parse(await readFile(join(app.dir, "workspace.json"), "utf8"));

async function choose(page, selector, name) {
  await button(page, selector).click();
  await option(page, name).click();
}
async function close(page) {
  await button(page.getByRole("dialog"), "关闭").click();
}
async function accounts(page) {
  await button(page, "设置").click();
  await button(page, "账号").click();
}
async function backToChat(page) {
  await expect(button(page, "设置")).toHaveAttribute("aria-pressed", "true");
  await button(page, "设置").click();
  await expect(page.getByLabel("输入问题")).toBeVisible();
}
async function beginAccount(page, route, name) {
  await button(page, "添加账号").click();
  await button(page.getByRole("dialog"), route).click();
  await page.getByLabel("账号名称").fill(name);
}
async function saveAccount(page, name) {
  await button(page, "保存账号").click();
  await expect(button(page, "管理 " + name)).toBeVisible();
}
async function addAPI(page, name, key, remember = false) {
  await beginAccount(page, "DeepSeek", name);
  await page.getByLabel("API 密钥", { exact: true }).fill(key);
  if (remember) await page.getByLabel("保存在这台 Mac 的钥匙串").check();
  await saveAccount(page, name);
}
async function setDefault(page, name, model) {
  await button(page, "查看 " + name + " 的模型").click();
  await expect(page.getByLabel("账号", { exact: true }).locator("option:checked")).toContainText(name);
  if (model) await button(page, "设 " + model + " 为默认").click();
  await page.getByLabel("设为新对话的默认连接").check();
  await button(page, "保存设置").click();
}
async function apiSetup(page) {
  await accounts(page);
  await addAPI(page, "演练", "only-a-test-fixture");
  await setDefault(page, "演练");
  await expect(page.getByText("新对话默认使用这个平台和账号。")).toBeVisible();
  await backToChat(page);
}

test("named API accounts keep distinct credentials, recipients and draft ownership", async ({ page }, info) => {
  await page.setViewportSize({ width: 1000, height: 730 });
  const app = await workbench(page, info);
  await page.getByLabel("输入问题").fill("保留原有草稿");
  await accounts(page);
  await addAPI(page, "工作", "test-only-work");
  await setDefault(page, "工作");
  await expect(page.getByText("新对话默认使用这个平台和账号。")).toBeVisible();
  await button(page, "账号").click();
  await addAPI(page, "个人项目", "test-only-personal");
  const label = page.locator(".fp-account-row").filter({ has: button(page, "管理 工作") }).locator(".account-status");
  await expect(label).toContainText("临时密钥");
  expect(await label.evaluate((el) => el.clientWidth >= el.scrollWidth)).toBe(true);
  await page.screenshot({ path: info.outputPath("api-accounts.png"), animations: "disabled" });
  await backToChat(page);
  await expect(button(page, "选择回答平台 1")).toHaveText("Codex");
  await expect(page.getByLabel("输入问题")).toHaveValue("保留原有草稿");
  await page.getByLabel("输入问题").fill("");
  await button(page, "新对话").click();
  await expect(button(page, "选择账号 1")).toHaveText("DeepSeek · 工作 · API");
  await chooseParallel(page);
  await choose(page, "选择回答平台 2", "FewPeers");
  await button(page, "选择账号 2").click();
  await expect(option(page, "DeepSeek · 个人项目 · API")).toBeEnabled();
  await option(page, "DeepSeek · 个人项目 · API").click();
  await expect(button(page, "选择账号 2")).toHaveText("DeepSeek · 个人项目 · API");
  await expect(button(page, "选择账号 1")).toHaveText("DeepSeek · 工作 · API");
  await button(page, "移除回答者 2").click();
  await choose(page, "选择账号 1", "DeepSeek · 个人项目 · API");
  await expect(button(page, "选择账号 1")).toHaveText("DeepSeek · 个人项目 · API");
  await ask(page, "写一封邀请函");
  await expect(page.getByText("来自测试助手的邀请函")).toBeVisible();
  await expect(button(page, "邀请评审")).toBeVisible();
  const raw = await readFile(join(app.dir, "workspace.json"), "utf8");
  const state = JSON.parse(raw);
  expect(raw).not.toContain("test-only-");
  const work = state.accounts.find((a) => a.name === "工作").target;
  const personal = state.accounts.find((a) => a.name === "个人项目").target;
  expect(work.accountID).toMatch(/^[a-f0-9]{32}$/);
  expect(personal.accountID).toMatch(/^[a-f0-9]{32}$/);
  expect(work.accountID).not.toEqual(personal.accountID);
  expect(state.default).toEqual(work);
  expect(state.chats[0].turns[0].replies[0].target).toEqual({ ...personal, effort: "high" });
  await accounts(page);
  await button(page, "管理 个人项目").click();
  await button(page, "移除账号").click();
  await page.evaluate(() => {
    const host = window.webkit.messageHandlers.fewpeers;
    const post = host.postMessage;
    host.postMessage = (message) => {
      if (message.method !== "account.remove") return post(message);
      window.finishRemoval = () => {
        host.postMessage = post;
        post(message);
      };
    };
  });
  await button(page, "确认移除").click();
  await page.waitForFunction(() => !!window.finishRemoval);
  // Removal is now modal. Neither Escape nor Cancel may open a second editor
  // while the first account's removal is still outstanding.
  await expect(button(page, "取消")).toBeDisabled();
  await page.keyboard.press("Escape");
  await expect(page.getByRole("dialog", { name: "管理账号" })).toBeVisible();
  await expect(page.getByLabel("账号名称")).toHaveValue("个人项目");
  expect(await stateOf(app)).toEqual(state);
  await page.evaluate(() => window.finishRemoval());
  await expect(page.getByRole("dialog")).toHaveCount(0);
  await expect(button(page, "管理 个人项目")).toHaveCount(0);
  await expect(button(page, "管理 工作")).toBeVisible();
  expect((await stateOf(app)).accounts.map((a) => a.target)).toEqual([work]);
  await beginAccount(page, "DeepSeek", "正在填写的另一个账号");
  await expect(page.getByLabel("账号名称")).toHaveValue("正在填写的另一个账号");
  await close(page);
  await backToChat(page);
  await expect(button(page, "选择账号 1")).toContainText("已移除");
  await app.restart();
  await expect(button(page, "选择账号 1")).toContainText("工作");
  await expect(page.locator(".member-alert")).toContainText("请先连接账号");
  expect(app.calls.filter((c) => c.method === "account.validate")).toHaveLength(2);
  expect(app.requests).toEqual([]);
  expect(app.errors).toEqual([]);
});

test("failed Keychain promotion leaves a managed session key; missing credentials block retry", async ({ page }, info) => {
  const app = await workbench(page, info);
  await page.evaluate(() => {
    const host = window.webkit.messageHandlers.fewpeers, post = host.postMessage;
    window.accountSteps = [];
    host.postMessage = (message) => {
      if (message.method === "account.validate") window.accountSteps.push("validate");
      if (message.method === "target.save") window.accountSteps.push("save");
      if (message.method === "key.set") {
        window.accountSteps.push(message.params.remembered ? "remember" : "temporary");
        if (message.params.remembered) {
          window.fewpeersReceive({ id: message.id, error: "模拟钥匙串不可用" });
          return;
        }
      }
      return post(message);
    };
  });
  await accounts(page);
  await addAPI(page, "临时", "only-a-test-fixture", true);
  await expect(page.getByText(/账号已添加.*钥匙串/)).toBeVisible();
  await expect(page.locator(".fp-account-row", { has: button(page, "管理 临时") })).toContainText("临时密钥");
  expect(await page.evaluate(() => window.accountSteps)).toEqual(["validate", "temporary", "save", "remember"]);
  await setDefault(page, "临时", "bad-model");
  await expect(page.getByText("新对话默认使用这个平台和账号。")).toBeVisible();
  await backToChat(page);
  await expect(button(page, "选择模型 1")).toHaveText("bad-model");
  await ask(page, "测试失败后重试");
  await expect(button(page, "重试")).toBeVisible();
  await app.restart();
  await button(page, "测试失败后重试").click();
  await expect(button(page, "检查连接")).toBeVisible();
  await expect(button(page, "重试")).toHaveCount(0);
  await button(page, "检查连接").click();
  await expect(page.getByLabel("账号名称")).toHaveValue("临时");
  await button(page, "移除账号").click();
  await button(page, "确认移除").click();
  await expect(page.getByRole("dialog")).toHaveCount(0);
  await expect(button(page, "管理 临时")).toHaveCount(0);
  await backToChat(page);
  await expect(button(page, "重试")).toHaveCount(0);
  await expect(page.locator(".answer")).toContainText("已移除");
  expect(app.calls.filter((c) => c.method === "chat.retry")).toHaveLength(0);
  expect(app.errors).toEqual([]);
  expect(app.requests).toEqual([]);
});

test("an installed executable without a verified login cannot register a named account", async ({ page }, info) => {
  const app = await workbench(page, info);
  await accounts(page);
  await beginAccount(page, "Antigravity", "待验证");
  await expect(button(page, "保存账号")).toBeDisabled();
  await button(page, "检查本机登录").click();
  await expect(page.getByText(/无法确认登录身份/)).toBeVisible();
  await expect(button(page, "保存账号")).toBeDisabled();
  expect(app.calls.filter((c) => c.method === "target.save" || c.method === "key.set")).toHaveLength(0);
  expect(app.requests).toEqual([]);
});

test("a named subscription is verified before binding and never sets an API key", async ({ page }, info) => {
  const app = await workbench(page, info);
  await accounts(page);
  await beginAccount(page, "Codex", "工作订阅");
  await expect(button(page, "保存账号")).toBeDisabled();
  await button(page, "检查本机登录").click();
  await expect(page.getByText(/c\*+@example.invalid/)).toBeVisible();
  await page.screenshot({ path: info.outputPath("local-login.png"), animations: "disabled" });
  await saveAccount(page, "工作订阅");
  await setDefault(page, "工作订阅");
  await expect(page.getByText("新对话默认使用这个平台和账号。")).toBeVisible();
  await backToChat(page);
  await expect(button(page, "选择账号 1")).toHaveText("工作订阅 · 订阅");
  // Account and model can be changed independently. A duplicate of this
  // login/model must be rejected before dispatch for both roles.
  for (const [add, kind, slot, number] of [
    ["加一位", "回答", "2", 2],
    ["加评审", "评审", "评审1", 1],
  ]) {
    await button(page, add).click();
    await choose(page, "选择" + kind + "平台 " + number, "Codex");
    await expect(button(page, "选择模型 " + slot)).toHaveText("GPT-6.3 Astra");
    for (const login of ["ChatGPT 订阅", "工作订阅 · 订阅"]) {
      await choose(page, "选择账号 " + slot, login);
      await ask(page, "不能重复分配同一订阅");
      await expect(page.getByRole("alert")).toContainText("相同的模型组合或冲突的登录");
      expect(app.calls.filter((c) => c.method === "chat.send")).toHaveLength(0);
    }
    await button(page, "移除" + kind + "者 " + number).click();
  }
  await ask(page, "发一份邀请函");
  await expect(page.getByText("来自测试助手的邀请函")).toBeVisible();
  await expect(button(page, "邀请评审")).toBeVisible();
  const raw = await readFile(join(app.dir, "workspace.json"), "utf8");
  const state = JSON.parse(raw);
  expect(app.calls.filter((c) => c.method === "chat.send")).toHaveLength(1);
  expect(state.default.accountID).toMatch(/^[a-f0-9]{32}$/);
  expect(state.chats[0].turns[0].replies[0].target).toEqual(state.default);
  expect(raw).not.toContain("example.invalid");
  expect(app.calls.some((c) => c.method === "key.set")).toBe(false);
  expect(app.requests).toEqual([]);
});

test("a reloaded view never reuses an outstanding request identifier", async ({ page }, info) => {
  const app = await workbench(page, info, { empty: true });
  const first = app.calls.find((call) => call.method === "snapshot").id;
  const next = app.calls.length;
  await page.reload();
  await expect(button(page, "切换项目")).toBeVisible();
  const reloaded = app.calls.slice(next).find((call) => call.method === "snapshot").id;
  expect(reloaded).not.toBe(first);
  expect(app.errors).toEqual([]);
});

test("works offline with no accounts, moves a card, links the board and edits a task", async ({
  page,
}, info) => {
  await page.setViewportSize({ width: 960, height: 680 });
  const app = await workbench(page, info, { empty: true });
  await button(page, "体验协作示例").click();
  await button(page, "查看评审").click();
  await button(page, "准备交接").click();
  await page.getByLabel("准备交接的内容").fill("下一步确认场地");
  await button(page, "加入看板").click();
  await button(page, "创建任务").click();
  await expect(page.locator(".todo .task")).toContainText("下一步确认场地");
  await page.locator(".todo .task").dragTo(page.locator(".column.doing"));
  await expect(page.locator(".doing .task")).toBeVisible();
  await page.locator(".doing .open-task").click();
  await page.getByLabel("任务标题").fill("等待确认场地");
  await page.getByRole("combobox", { name: "进度", exact: true }).selectOption("review");
  await button(page, "保存更改").click();
  await expect(page.locator(".review .task")).toContainText("等待确认场地");
  await app.restart();
  await button(page, "看板").click();
  await expect(page.locator(".review .task")).toContainText("等待确认场地");
  await page.locator(".review .open-task").click();
  await button(page, "删除任务").click();
  await button(page, "确认删除").click();
  await expect(page.locator(".task")).toHaveCount(0);
  expect(app.requests).toEqual([]);
  expect(app.errors).toEqual([]);
});

test("API setup, attachment, independent document export and no key on disk", async ({ page }, info) => {
  await page.setViewportSize({ width: 960, height: 680 });
  const app = await workbench(page, info);
  await apiSetup(page);
  await expect(button(page, "选择回答平台 1")).toHaveText("FewPeers");
  await expect(button(page, "选择账号 1")).toHaveText("DeepSeek · 演练 · API");
  await button(page, "添加资料").click();
  await expect(page.getByText("安排.txt")).toBeVisible();
  await ask(page, "整理安排并生成文档");
  await button(page, "工作清单.md").click();
  await expect(page.getByText("确认场地")).toBeVisible();
  await button(page, "另存文档").click();
  await expect.poll(() => app.exports.length).toBe(1);
  expect(app.exports[0].name).toBe("工作清单.md");
  expect(app.exports[0].text).toContain("核算预算");
  const saved = await readFile(join(app.dir, "workspace.json"), "utf8");
  expect(saved).not.toContain("only-a-test-fixture");
  expect(saved).toContain("安排.txt");
  await app.restart();
  await expect(button(page, "选择账号 1")).toHaveText("DeepSeek · 演练 · API");
  await expect(page.locator(".member-alert")).toContainText("请先连接账号");
  expect(app.requests).toEqual([]);
  expect(app.errors).toEqual([]);
});

test("native preview and explicit resumption", async ({ page }, info) => {
  const app = await workbench(page, info);
  await button(page, "找对话").click();
  await page
    .getByRole("dialog")
    .getByRole("button", { name: /本机历史/ })
    .click();
  await expect(page.getByText("预览内容")).toBeVisible();
  expect(app.calls.filter((c) => c.method === "history.open" || c.method === "chat.send")).toHaveLength(0);
  await button(page, "继续原会话").click();
  await expect(page.getByText("Codex 原会话")).toBeVisible();
  await ask(page, "继续原生历史");
  await expect(page.getByText("已在原会话继续")).toBeVisible();
  const { chats } = await stateOf(app);
  expect(chats).toHaveLength(1);
  expect(chats[0].origin.target.route).toBe("codex");
  expect(chats[0].turns[0].permission).toBe("readonly");
  expect(app.errors).toEqual([]);
});

test("partial failure requires an explicit review of completed answers, stop and retry preserve conversation", async ({ page }, info) => {
  const app = await workbench(page, info);
  await chooseParallel(page);
  await button(page, "加评审").click();
  await page.getByLabel("评审要求").fill("只评完整的方案");
  await ask(page, "某位回答者部分失败");
  await expect(page.getByText("1 / 2 份回答已完成")).toBeVisible();
  await expect(page.getByText("尚未评审")).toBeVisible();
  await expect(page.getByRole("article", { name: "评审意见" })).toHaveCount(0);
  await expect(page.getByText("周末手作集市")).toBeVisible();
  const before = (await stateOf(app)).chats[0].turns[0];
  expect(before.requestedJudge).toBeTruthy();
  expect(before.judge).toBeUndefined();
  await button(page, "重试").click();
  await expect
    .poll(async () => (await stateOf(app)).chats[0].turns[0].replies[1].id)
    .not.toBe(before.replies[1].id);
  await expect(page.getByText("此连接暂时不可用")).toBeVisible();
  await expect(page.getByText("1 / 2 份回答已完成")).toBeVisible();
  await expect(page.getByText("尚未评审")).toBeVisible();
  await button(page, "邀请评审").click();
  await expect(page.locator(".summary-box summary")).toHaveCount(1);
  await expect(page.locator(".summary-box summary")).toContainText("Codex");
  await expect(page.locator(".summary-box")).toContainText("未完成的回答会跳过");
  await expect(page.getByLabel("评审要求")).toHaveValue("只评完整的方案");
  expect(app.calls.filter((c) => c.method === "chat.review")).toHaveLength(0);
  await button(page, "开始评审").click();
  await expect(button(page, "追加评审")).toBeVisible();
  await expect(page.locator("article.judge .markdown")).toHaveCount(1);
  await expect(button(page, "重试")).toHaveCount(0);
  expect(app.calls.filter((c) => c.method === "chat.review")).toHaveLength(1);
  const after = (await stateOf(app)).chats[0].turns[0];
  expect(app.calls.filter((c) => c.method === "chat.retry")).toHaveLength(1);
  expect(after.replies[0]).toEqual(before.replies[0]);
  expect(after.replies[1].status).toBe("failed");
  expect(after.requestedJudge).toBeUndefined();
  expect(after.judge).toMatchObject({ status: "done", target: before.requestedJudge });
  await button(page, "新对话").click();
  await ask(page, "等待中断");
  await expect(page.getByText("等待停止")).toBeVisible();
  await button(page, "停止生成").click();
  await expect(page.locator(".reply-error")).toContainText("已停止");
  await expect(button(page, "重试")).toBeVisible();
  await ask(page, "不可信内容测试");
  await expect(page.getByText(/安全正文/)).toBeVisible();
  expect(await page.locator(".markdown img, .markdown script, .markdown a").count()).toBe(0);
  expect(app.requests).toEqual([]);
  expect(app.errors).toEqual([]);
});

async function newProject(page, name) {
  await button(page, "更多新建选项").click();
  await button(page, "新建项目").click();
  await page.getByLabel("项目名称").fill(name);
  await button(page, "创建项目").click();
  await expect(button(page, "切换项目")).toHaveText(name);
}

test("drafts stay within a project and names and pinned history can be edited", async ({ page }, info) => {
  const app = await workbench(page, info);
  await page.getByLabel("输入问题").fill("项目一的草稿");
  await newProject(page, "第二个项目");
  await expect(page.getByLabel("输入问题")).toHaveValue("");
  await ask(page, "写一份邀请函");
  await expect(page.getByText("来自测试助手的邀请函")).toBeVisible();
  await button(page, "写一份邀请函").hover();
  await button(page, "管理 写一份邀请函").click();
  await button(page, "置顶").click();
  await expect.poll(async () => (await stateOf(app)).chats[0].pinned).toBe(true);
  await button(page, "写一份邀请函").hover();
  await button(page, "管理 写一份邀请函").click();
  await button(page, "重命名").click();
  await page.getByRole("textbox", { name: "对话名称" }).fill("客户邀请");
  await button(page, "保存更改").click();
  await expect(button(page, "修改对话名称")).toHaveText("客户邀请");
  await button(page, "新对话").click();
  await choose(page, "切换项目", "我的空间");
  await expect(page.getByLabel("输入问题")).toHaveValue("项目一的草稿");
  // Both projects remain visible. The renamed chat belongs only to its original group.
  await button(page, "项目").click();
  const mySpace = page.locator(".nav-group").filter({ has: button(page, "我的空间") });
  const second = page.locator(".nav-group").filter({ has: button(page, "第二个项目") });
  await expect(mySpace).toHaveCount(1);
  await expect(mySpace.getByText("客户邀请")).toHaveCount(0);
  await expect(button(second, "客户邀请")).toBeVisible();
  const { projects, chats } = await stateOf(app);
  expect(chats).toHaveLength(1);
  expect(chats[0]).toMatchObject({
    title: "客户邀请",
    pinned: true,
    projectID: projects.find((p) => p.name === "第二个项目").id,
  });
});

test("a terminal save failure retains a copy without treating it as successful", async ({ page }, info) => {
  const { rename } = await import("node:fs/promises");
  const app = await workbench(page, info);
  await ask(page, "等待中断");
  await expect(page.getByText("等待停止")).toBeVisible();
  await rename(app.dir, app.dir + "-offline");
  try {
    await button(page, "停止生成").click();
    await expect(button(page, "重新保存")).toBeVisible();
    await expect(button(page, "复制回答")).toBeVisible();
    await page.getByLabel("输入问题").fill("不能在未保存时发出");
    await expect(button(page, "发送")).toBeDisabled();
    await expect(button(page, "重试")).toHaveCount(0);
  } finally {
    await rename(app.dir + "-offline", app.dir);
  }
  await button(page, "重新保存").click();
  await expect(button(page, "重试")).toBeVisible();
  await expect(button(page, "发送")).toBeEnabled();
  const saved = await stateOf(app);
  expect(app.calls.filter((c) => c.method === "chat.send")).toHaveLength(1);
  expect(app.calls.filter((c) => c.method === "chat.savePending")).toHaveLength(1);
  expect(saved.chats[0].turns).toHaveLength(1);
  expect(saved.chats[0].turns[0].replies[0]).toMatchObject({ status: "stopped", text: "等待停止" });
});

test("the last task of a long column can be opened at a compact size", async ({ page }, info) => {
  await page.setViewportSize({ width: 960, height: 680 });
  await workbench(page, info);
  await button(page, "看板").click();
  for (let i = 0; i < 12; i++) {
    await button(page, "新建任务").click();
    await page.getByLabel("任务标题").fill("计划 " + i);
    await button(page, "创建任务").click();
    await expect(page.locator(".todo .task")).toHaveCount(i + 1);
  }
  const last = page.locator(".todo .open-task").last();
  await last.scrollIntoViewIfNeeded();
  await expect(last).toBeInViewport({ ratio: 0.9 });
  await last.click();
  await expect(page.getByLabel("任务标题")).toHaveValue("计划 0");
  await page.getByLabel("任务标题").fill("最后一项已更新");
  await button(page, "保存更改").click();
  await expect(page.getByText("最后一项已更新")).toBeVisible();
});

test("a three way answer keeps the Pi billing source visible", async ({ page }, info) => {
  await page.setViewportSize({ width: 960, height: 680 });
  await workbench(page, info);
  await chooseParallel(page);
  await chooseParallel(page);
  await choose(page, "选择回答平台 3", "Pi");
  await expect(page.locator(".participant .billing-pick")).toHaveCount(3);
  await expect(button(page, "选择账号 3")).toHaveText("按 Pi 设置");
  await expect(button(page, "选择账号 3")).toBeInViewport();
  await expect(page.locator(".under-composer")).toContainText("Pi 可能产生 API 费用");
});

test("the FewPeers filter and model choices support two versions of one API", async ({ page }, info) => {
  await page.setViewportSize({ width: 960, height: 680 });
  const app = await workbench(page, info);
  await ask(page, "写一份邀请函");
  await expect(page.getByText("来自测试助手的邀请函")).toBeVisible();
  await button(page, "新对话").click();
  await apiSetup(page);
  await chooseParallel(page);
  await choose(page, "选择回答平台 2", "FewPeers");
  await choose(page, "选择模型 2", "deepseek-v4-pro");
  await expect(button(page, "选择模型 1")).toHaveText("deepseek-flash");
  await expect(button(page, "选择模型 2")).toHaveText("deepseek-v4-pro");
  const models = page.locator(".participant .model-pick .ellipsis");
  await expect(models).toHaveCount(2);
  for (const entry of await models.all()) {
    expect(await entry.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBeTruthy();
  }
  await ask(page, "比较两版提案");
  await button(page, "邀请评审").click();
  await expect(page.locator(".summary-box summary").first()).toContainText("deepseek-flash");
  await expect(page.locator(".summary-box summary").last()).toContainText("deepseek-v4-pro");
  await button(page, "取消").click();
  const comparison = (await stateOf(app)).chats.find((c) => c.title === "比较两版提案");
  const targets = comparison.turns[0].replies.map((r) => r.target);
  expect(targets.map((t) => t.model)).toEqual(["deepseek-flash", "deepseek-v4-pro"]);
  expect(targets[0].accountID).toMatch(/^[a-f0-9]{32}$/);
  expect(targets[1].accountID).toBe(targets[0].accountID);
  await button(page, "找对话").click();
  const hits = page.getByRole("dialog").locator(".list-entry");
  await page.getByLabel("筛选平台").selectOption({ label: "FewPeers" });
  await expect(hits).toHaveCount(1);
  await expect(hits).toContainText("比较两版提案");
  await page.getByLabel("筛选平台").selectOption({ label: "全部平台" });
  await expect(hits.filter({ hasNotText: "本机历史" })).toHaveCount(2);
  expect(app.errors).toEqual([]);
  expect(app.requests).toEqual([]);
});

test("incomplete tool response preserves partial content and prevents automatic review", async ({
  page,
}, info) => {
  const app = await workbench(page, info);
  await apiSetup(page);
  await chooseParallel(page);
  await button(page, "加评审").click();
  await ask(page, "工具结束信息缺失");
  await expect(page.getByText("工具调用未完成")).toBeVisible();
  await expect(page.getByText("1 / 2 份回答已完成")).toBeVisible();
  await expect(page.locator(".reply-error")).toContainText("没有完整结束");
  await expect(page.getByRole("article", { name: "评审意见" })).toHaveCount(0);
  const { chats } = await stateOf(app);
  const first = chats[0].turns[0];
  expect(first.requestedJudge).toBeTruthy();
  expect(first.judge).toBeUndefined();
  expect(first.replies.map((reply) => reply.status)).toEqual(["failed", "done"]);
  expect(first.replies[0].text).toBe("工具调用未完成");
  expect(app.calls.filter((c) => c.method === "chat.review")).toHaveLength(0);
  expect(app.requests).toEqual([]);
  expect(app.errors).toEqual([]);
});

test("comparison starter keeps the chosen subscription and attachment but clears a stale invitation", async ({ page }, info) => {
  const app = await workbench(page, info);
  await apiSetup(page);
  await button(page, "加评审").click();
  await page.getByLabel("评审要求").fill("只对应原问题的要求");
  await choose(page, "选择回答平台 1", "Codex");
  await expect(page.locator(".toast")).toContainText("重新邀请评审");
  await expect(page.getByLabel("评审要求")).toHaveCount(0);
  await button(page, "关闭提示").click();
  await button(page, "添加资料").click();
  await expect(page.getByText("安排.txt")).toBeVisible();
  // The starter adds a second recipient, just like clicking “加一位”.
  // A reviewer invited for a single answer must not silently review this group.
  await button(page, "加评审").click();
  await page.getByLabel("评审要求").fill("仅针对单人回答");
  await button(page, "比较方案").click();
  await expect(page.locator(".composer-members .participant")).toHaveCount(2);
  await expect(page.getByLabel("评审要求")).toHaveCount(0);
  await expect(page.locator(".toast")).toContainText("重新邀请评审");
  await expect(button(page, "选择回答平台 1")).toHaveText("Codex");
  await expect(button(page, "选择回答平台 2")).toHaveText("Antigravity");
  await expect(page.locator(".composer-members")).not.toContainText("API");
  await expect(page.locator(".participant .billing-pick")).toHaveText(["订阅", "订阅"]);
  await button(page, "发送").click();
  await expect(button(page, "邀请评审")).toBeVisible();
  const { chats } = await stateOf(app);
  const first = chats[0].turns[0];
  expect(first.replies.map((reply) => reply.target.route)).toEqual(["codex", "antigravity"]);
  expect(first.replies.map((reply) => reply.target.loginID)).toEqual([
    "00112233445566778899aabbccddeeff", "ffeeddccbbaa99887766554433221100",
  ]);
  expect(first.files.map((file) => file.name)).toEqual(["安排.txt"]);
  expect(first.prompt).toContain("比较");
  expect(first.requestedJudge).toBeUndefined();
  expect(first.judge).toBeUndefined();
  expect(first.criteria ?? "").toBe("");
  expect(app.errors).toEqual([]);
});

test("comparison starter retains an existing group and explicit invitation", async ({ page }, info) => {
  const app = await workbench(page, info);
  await chooseParallel(page);
  await chooseParallel(page);
  await choose(page, "选择回答平台 3", "Pi");
  await button(page, "加评审").click();
  await choose(page, "选择评审平台 1", "Grok Build");
  await page.getByLabel("评审要求").fill("检查备用方案");
  await button(page, "比较方案").click();
  await expect(button(page, "选择回答平台 3").getByText("Pi", { exact: true })).toBeVisible();
  await expect(button(page, "选择评审平台 1").getByText("Grok Build", { exact: true })).toBeVisible();
  await expect(button(page, "移除评审者 1")).toBeVisible();
  await expect(page.getByLabel("评审要求")).toHaveValue("检查备用方案");
  await button(page, "发送").click();
  await expect(button(page, "追加评审")).toBeVisible();
  const first = (await stateOf(app)).chats[0].turns[0];
  expect(first.replies.map((r) => r.target.route)).toEqual(["codex", "antigravity", "pi"]);
  expect(first.judge).toMatchObject({ status: "done", target: { route: "grok" } });
  expect(first.criteria).toBe("检查备用方案");
});

test("a new API default cannot redirect materials already in a draft", async ({ page }, info) => {
  const app = await workbench(page, info);
  await expect(button(page, "选择回答平台 1")).toHaveText("Codex");
  await button(page, "添加资料").click();
  await expect(page.getByText("安排.txt")).toBeVisible();
  await apiSetup(page);
  await expect(button(page, "选择回答平台 1")).toHaveText("Codex");
  await expect(page.getByText("安排.txt")).toBeVisible();
  await ask(page, "整理这份安排");
  await expect(button(page, "邀请评审")).toBeVisible();
  const state = await stateOf(app);
  expect(state.default.route).toBe("deepseek");
  const first = state.chats[0].turns[0];
  expect(first.replies.map((r) => r.target.route)).toEqual(["codex"]);
  expect(first.files.map((f) => f.name)).toEqual(["安排.txt"]);
});

test("unknown actual model is distinguished from selected model", async ({ page }, info) => {
  const app = await workbench(page, info);
  await choose(page, "选择回答平台 1", "Antigravity");
  await choose(page, "选择模型 1", "no-echo");
  await ask(page, "请介绍本周的活动");
  await expect(page.getByText("共享工作坊")).toBeVisible();
  await expect(page.locator(".answer-head .model-meta")).toContainText("所选型号");
  await expect(page.locator(".answer-head .model-meta")).toContainText("no-echo");
  await expect(page.locator(".answer-head .model-meta")).toHaveAttribute("title", /未返回实际型号/);
  expect(app.errors).toEqual([]);
});

test("an unedited task draft keeps its recipient when the default changes", async ({ page }, info) => {
  const app = await workbench(page, info);
  await button(page, "看板").click();
  await button(page, "新建任务").click();
  await page.getByLabel("任务标题").fill("写一份邀请函");
  await page.getByLabel("任务说明").fill("仅给已选择的助手");
  await button(page, "创建任务").click();
  await button(page, "开始对话").click();
  await expect(page.getByLabel("输入问题")).toHaveValue("写一份邀请函\n\n仅给已选择的助手");
  await expect(button(page, "选择回答平台 1")).toHaveText("Codex");
  await apiSetup(page);
  await expect(button(page, "选择回答平台 1")).toHaveText("Codex");
  await button(page, "新对话").click();
  await expect(button(page, "选择回答平台 1")).toHaveText("FewPeers");
  await expect(button(page, "选择账号 1")).toHaveText("DeepSeek · 演练 · API");
  await button(page, "看板").click();
  await button(page, "开始对话").click();
  await expect(button(page, "选择回答平台 1")).toHaveText("Codex");
  await button(page, "发送").click();
  await expect(page.getByText("来自测试助手的邀请函")).toBeVisible();
  const { chats, cards } = await stateOf(app);
  expect(chats[0].turns[0].replies[0].target.route).toBe("codex");
  expect(cards[0].chatID).toBe(chats[0].id);
});

async function pendingFile(page, name) {
  // Hold the native file response until after another user interaction.
  await page.evaluate((name) => {
    const host = window.webkit.messageHandlers.fewpeers;
    const original = host.postMessage;
    host.postMessage = (message) => {
      if (message.method !== "native.files") return original(message);
      host.postMessage = original;
      window.finishAttachment = () => {
        window.fewpeersReceive({ id: message.id, result: [{ name, text: "后到的资料" }] });
        delete window.finishAttachment;
      };
    };
  }, name);
  await button(page, "添加资料").click();
  await page.waitForFunction(() => typeof window.finishAttachment === "function");
}

test("late file extraction cannot restore a removed attachment", async ({ page }, info) => {
  const app = await workbench(page, info);
  await button(page, "添加资料").click();
  await expect(page.getByText("安排.txt")).toBeVisible();
  await pendingFile(page, "计划.txt");
  await button(page, "移除 安排.txt").click();
  await expect(page.getByText("安排.txt")).toHaveCount(0);
  await page.evaluate(() => window.finishAttachment());
  await expect(page.getByText("计划.txt")).toBeVisible();
  await expect(page.getByText("安排.txt")).toHaveCount(0);
  await ask(page, "只查看计划");
  await expect(page.getByText("周末手作集市")).toBeVisible();
  const { chats } = await stateOf(app);
  expect(chats[0].turns[0].files.map((file) => file.name)).toEqual(["计划.txt"]);
});

test("late file extraction is discarded after leaving its editor", async ({ page }, info) => {
  const app = await workbench(page, info);
  await page.getByLabel("输入问题").fill("保留此处文字");
  await pendingFile(page, "过期.txt");
  await button(page, "看板").click();
  await expect(button(page, "新建任务")).toBeVisible();
  await page.evaluate(() => window.finishAttachment());
  await button(page, "新对话").click();
  await expect(page.getByLabel("输入问题")).toHaveValue("保留此处文字");
  await expect(page.getByText("过期.txt")).toHaveCount(0);
  expect(app.errors).toEqual([]);
});

test("a late file cannot attach to a fresh blank conversation", async ({ page }, info) => {
  const app = await workbench(page, info);
  await pendingFile(page, "不应出现.txt");
  await button(page, "新对话").click();
  await page.evaluate(() => window.finishAttachment());
  await expect(page.getByText("不应出现.txt")).toHaveCount(0);
  await ask(page, "这次不带附件");
  await expect(page.getByText("周末手作集市")).toBeVisible();
  const { chats } = await stateOf(app);
  expect(chats[0].turns[0].files ?? []).toEqual([]);
});

test("a deliberately emptied task draft does not restore the original private details", async ({
  page,
}, info) => {
  await workbench(page, info);
  await button(page, "看板").click();
  await button(page, "新建任务").click();
  await page.getByLabel("任务标题").fill("仅供内部讨论");
  await button(page, "创建任务").click();
  await button(page, "开始对话").click();
  await expect(page.getByLabel("输入问题")).toHaveValue("仅供内部讨论");
  await page.getByLabel("输入问题").fill("");
  await button(page, "新对话").click();
  await button(page, "看板").click();
  await button(page, "开始对话").click();
  await expect(page.getByLabel("输入问题")).toHaveValue("");
});

test("a returned attachment cannot silently follow a changed recipient", async ({ page }, info) => {
  await workbench(page, info);
  await pendingFile(page, "旧选项.txt");
  await choose(page, "选择回答平台 1", "Antigravity");
  await page.evaluate(() => window.finishAttachment());
  await expect(button(page, "添加资料")).toBeEnabled();
  await expect(page.getByText("旧选项.txt")).toHaveCount(0);
  await expect(page.locator(".toast")).toContainText("未添加");
});

test("stop reaches a running group while the next attachment is still parsing", async ({ page }, info) => {
  const app = await workbench(page, info);
  await chooseParallel(page);
  await button(page, "加评审").click();
  await ask(page, "等待中断");
  await expect(page.getByText("等待停止")).toHaveCount(2);
  await pendingFile(page, "下一轮.md");
  await button(page, "停止生成").click();
  await expect.poll(() => app.calls.filter((c) => c.method === "chat.stop").length).toBe(1);
  await expect(page.locator(".reply-error.stopped")).toHaveCount(2);
  await expect(button(page, "邀请评审")).toHaveCount(0);
  await expect(page.getByRole("article", { name: "评审意见" })).toHaveCount(0);
  await page.evaluate(() => window.finishAttachment());
  await expect(page.getByText("下一轮.md")).toBeVisible();
  const { chats } = await stateOf(app);
  const turn = chats[0].turns[0];
  expect(turn.replies.map((r) => r.status)).toEqual(["stopped", "stopped"]);
  expect(turn.requestedJudge).toBeTruthy();
  expect(turn.judge).toBeUndefined();
  expect(app.calls.filter((c) => c.method === "chat.review")).toHaveLength(0);
  expect(turn.files ?? []).toEqual([]);
  expect(app.calls.filter((c) => c.method === "chat.send")).toHaveLength(1);
  expect(app.errors).toEqual([]);
});

// Delay only the acknowledgement. The original operation still reaches Go.
// Await the matching follow-up snapshot, not an unrelated streaming update.
async function holdReceipt(page, method = "chat.send") {
  await page.evaluate((method) => {
    const host = window.webkit.messageHandlers.fewpeers;
    const post = host.postMessage;
    const receive = window.fewpeersReceive;
    let pendingID;
    host.postMessage = (packet) => {
      if ([method].flat().includes(packet.method) && !pendingID) pendingID = packet.id;
      return post(packet);
    };
    window.fewpeersReceive = (packet) => {
      if (!pendingID || packet.id !== pendingID) return receive(packet);
      window.releaseReceipt = () => new Promise((resolve) => {
        let snapshotID;
        host.postMessage = (message) => {
          if (message.method === "snapshot" && !snapshotID) snapshotID = message.id;
          return post(message);
        };
        window.fewpeersReceive = (response) => {
          receive(response);
          if (snapshotID && response.id === snapshotID) {
            host.postMessage = post;
            window.fewpeersReceive = receive;
            delete window.releaseReceipt;
            resolve();
          }
        };
        receive(packet);
      });
    };
  }, method);
}

async function releaseReceipt(page, app) {
  const count = () => app.calls.filter((c) => c.method === "snapshot").length;
  const before = count();
  await page.evaluate(() => window.releaseReceipt());
  expect(count()).toBeGreaterThan(before);
}

test("a late settings response cannot replace a recipient selected after saving", async ({ page }, info) => {
  const app = await workbench(page, info);
  await holdReceipt(page, "models.save");
  await accounts(page);
  await addAPI(page, "演练", "only-a-test-fixture");
  await setDefault(page, "演练");
  await page.waitForFunction(() => !!window.releaseReceipt);
  await backToChat(page);
  await expect(button(page, "选择回答平台 1")).toHaveText("Codex");
  await choose(page, "选择回答平台 1", "Antigravity");
  await page.getByLabel("输入问题").fill("请给我一份社区活动方案");
  await button(page, "添加资料").click();
  await expect(page.getByText("安排.txt")).toBeVisible();
  await releaseReceipt(page, app);
  // Model settings report success only after the refreshed snapshot arrives.
  await expect(page.locator(".toast")).toContainText("模型设置已保存");
  await expect(button(page, "选择回答平台 1")).toHaveText("Antigravity");
  await button(page, "发送").click();
  await expect(page.getByText("共享工作坊")).toBeVisible();
  await button(page, "新对话").click();
  await expect(button(page, "选择回答平台 1")).toHaveText("FewPeers");
  await expect(button(page, "选择账号 1")).toHaveText("DeepSeek · 演练 · API");
  const { chats } = await stateOf(app);
  expect(chats[0].turns[0].replies[0].target.route).toBe("antigravity");
  expect(chats[0].turns[0].files[0].name).toBe("安排.txt");
  expect(app.errors).toEqual([]);
});

test("a sending draft cannot be resubmitted or take focus back across navigation", async ({ page }, info) => {
  const app = await workbench(page, info);
  await holdReceipt(page);
  await ask(page, "第一份活动计划");
  await page.waitForFunction(() => !!window.releaseReceipt);
  await button(page, "看板").click();
  await expect(button(page, "新建任务")).toBeVisible();
  await button(page, "新对话").click();
  // Inert descendants are deliberately hidden from accessibility queries.
  await expect(page.locator(".composer")).toHaveAttribute("inert", "");
  await expect(page.locator('button[aria-label="发送"]')).toBeDisabled();
  await expect(page.getByLabel("输入问题")).not.toBeEditable();
  await expect(page.getByLabel("输入问题")).toHaveValue("第一份活动计划");
  await newProject(page, "另一个工作区");
  const input = page.getByLabel("输入问题");
  await input.fill("保留我在这里的新输入");
  await releaseReceipt(page, app);
  await expect(button(page, "切换项目")).toHaveText("另一个工作区");
  await expect(input).toHaveValue("保留我在这里的新输入");
  await choose(page, "切换项目", "我的空间");
  await expect(button(page, "切换项目")).toHaveText("我的空间");
  await expect(input).toHaveValue("保留我在这里的新输入");
  await expect(input).toBeEditable();
  await expect(page.locator(".open-chat")).toHaveCount(1);
  const { chats, projects } = await stateOf(app);
  expect(chats).toHaveLength(1);
  expect(chats[0].projectID).toBe(projects.find((p) => p.name === "我的空间").id);
  expect(chats[0].turns).toHaveLength(1);
  expect(chats[0].turns[0].prompt).toBe("第一份活动计划");
  expect(app.calls.filter((c) => c.method === "chat.send")).toHaveLength(1);
});

test("rejected submissions unlock the same draft without losing its contents", async ({ page }, info) => {
  const app = await workbench(page, info);
  await page.evaluate(() => {
    const host = window.webkit.messageHandlers.fewpeers;
    const post = host.postMessage;
    host.postMessage = (packet) => {
      if (packet.method !== "chat.send") return post(packet);
      host.postMessage = post;
      window.fewpeersReceive({ id: packet.id, error: "提交前无法保存" });
    };
  });
  await button(page, "添加资料").click();
  await expect(page.getByText("安排.txt")).toBeVisible();
  await ask(page, "原来的问题");
  await expect(page.getByRole("alert")).toContainText("提交前无法保存");
  await expect(page.getByLabel("输入问题")).toBeEditable();
  await expect(page.getByLabel("输入问题")).toHaveValue("原来的问题");
  await expect(page.getByText("安排.txt")).toBeVisible();
  await button(page, "发送").click();
  await expect(page.getByText("周末手作集市")).toBeVisible();
  expect(app.calls.filter((c) => c.method === "chat.send")).toHaveLength(1);
});

async function failListRefresh(page) {
  await page.evaluate(() => {
    const host = window.webkit.messageHandlers.fewpeers;
    const post = host.postMessage;
    let submitted = false;
    host.postMessage = (packet) => {
      if (packet.method === "chat.send") submitted = true;
      if (!submitted || packet.method !== "snapshot") return post(packet);
      host.postMessage = post;
      window.fewpeersReceive({ id: packet.id, error: "列表不可用" });
    };
  });
}

test("an accepted send is not offered twice when refreshing the list fails", async ({ page }, info) => {
  const app = await workbench(page, info);
  await failListRefresh(page);
  await ask(page, "已经接受的请求");
  await expect(page.locator(".toast")).toContainText("不必重复发送");
  await expect(page.getByLabel("输入问题")).toHaveValue("");
  await expect(button(page, "发送")).toBeDisabled();
  await expect(page.locator(".open-chat")).toHaveCount(1);
  await page.locator(".open-chat").click();
  await expect(page.getByText("周末手作集市")).toBeVisible();
  expect(app.calls.filter((c) => c.method === "chat.send")).toHaveLength(1);
});

test("accepted handoff with failed refresh closes without inviting a duplicate", async ({ page }, info) => {
  const app = await workbench(page, info);
  await ask(page, "第一份活动计划");
  await button(page, "接着做").click();
  await page.getByLabel("下一步要求").fill("起草邀请函");
  await failListRefresh(page);
  await button(page, "开始新对话").click();
  await expect(page.getByRole("dialog")).toHaveCount(0, { timeout: 2500 });
  await expect(page.locator(".toast")).toContainText("不必重复发送");
  await expect(page.locator(".open-chat")).toHaveCount(2);
  const { chats } = await stateOf(app);
  expect(chats).toHaveLength(2);
  const original = chats.find((c) => c.title === "第一份活动计划");
  const handoff = chats.find((c) => c.sourceID === original.id);
  expect(handoff.turns).toHaveLength(1);
  expect(handoff.turns[0].prompt).toBe("起草邀请函");
  expect(app.calls.filter((c) => c.method === "chat.send")).toHaveLength(2);
  expect(app.errors).toEqual([]);
});

test("a late fork receipt cannot switch back to a project after dismissal", async ({ page }, info) => {
  const app = await workbench(page, info);
  await ask(page, "第一份活动计划");
  await button(page, "接着做").waitFor();
  await button(page, "从这里分叉").click();
  await page.getByLabel("下一步要求").fill("尝试更小的预算");
  await holdReceipt(page);
  await button(page, "开始新对话").click();
  await page.waitForFunction(() => !!window.releaseReceipt);
  await close(page);
  await newProject(page, "新空间");
  const input = page.getByLabel("输入问题");
  await input.fill("下个活动");
  await releaseReceipt(page, app);
  await accounts(page);
  await expect(button(page, "添加账号")).toBeVisible();
  await backToChat(page);
  await expect(button(page, "切换项目")).toHaveText("新空间", { timeout: 1800 });
  await expect(input).toHaveValue("下个活动");
  const { chats, projects } = await stateOf(app);
  expect(chats).toHaveLength(2);
  const original = chats.find((c) => c.title === "第一份活动计划");
  const fork = chats.find((c) => c.sourceID === original.id);
  expect(fork.projectID).toBe(original.projectID);
  expect(fork.projectID).not.toBe(projects.find((p) => p.name === "新空间").id);
  expect(fork.turns[0].prompt).toBe("尝试更小的预算");
  expect(app.calls.filter((c) => c.method === "chat.send")).toHaveLength(2);
  expect(app.errors).toEqual([]);
});

test("a pending save on the board cannot dismiss another editor or accept a second submission", async ({
  page,
}, info) => {
  const app = await workbench(page, info);
  await button(page, "看板").click();
  await button(page, "新建任务").click();
  await page.getByLabel("任务标题").fill("待保存的任务");
  await holdReceipt(page, "card.save");
  await button(page, "创建任务").click();
  await page.waitForFunction(() => !!window.releaseReceipt);
  await expect(page.getByLabel("任务标题")).toBeDisabled({ timeout: 1100 });
  await button(page, "取消").click();
  await page.keyboard.press("Escape");
  await button(page, "关闭").click();
  await expect(page.getByLabel("任务标题")).toHaveValue("待保存的任务");
  await releaseReceipt(page, app);
  await expect(page.getByRole("dialog")).toHaveCount(0);
  await expect(page.locator(".task")).toHaveCount(1);
  expect(app.calls.filter((c) => c.method === "card.save")).toHaveLength(1);
  expect(app.errors).toEqual([]);
});

for (const field of ["permission", "discovery"]) {
  test("a delayed " + field + " save survives switching settings tabs", async ({ page }, info) => {
    const app = await workbench(page, info);
    await button(page, "设置").click();
    const permission = page.getByRole("combobox", { name: "默认权限" });
    const history = page.getByRole("switch", { name: "显示其他应用的对话" });
    const limit = page.getByRole("combobox", { name: "回答人数上限" });
    await permission.selectOption("auto");
    await expect(permission).toHaveValue("auto");
    await holdReceipt(page, "preferences.save");
    if (field === "permission") await permission.selectOption("readonly");
    else await history.click();
    await page.waitForFunction(() => !!window.releaseReceipt);
    await button(page, "账号").click();
    await button(page, "常用").click();
    await limit.selectOption("2");
    await expect(limit).toHaveValue("2");
    await releaseReceipt(page, app);
    if (field === "permission") await expect(permission).toHaveValue("readonly", { timeout: 1200 });
    else await expect(history).toHaveAttribute("aria-checked", "false", { timeout: 1200 });
    expect((await stateOf(app)).preferences).toMatchObject(
      field === "permission"
        ? { permission: "readonly", answerLimit: 2 }
        : { permission: "auto", discoveryDisabled: true, answerLimit: 2 },
    );
    expect(app.errors).toEqual([]);
  });
}

async function createBoardTask(page, title) {
  await button(page, "看板").click();
  await button(page, "新建任务").click();
  await page.getByLabel("任务标题").fill(title);
  await button(page, "创建任务").click();
  await expect(page.locator(".task")).toHaveCount(1);
}

test("editing a title with a pending card move keeps the latest progress", async ({ page }, info) => {
  const app = await workbench(page, info);
  await createBoardTask(page, "设计海报");
  await holdReceipt(page, ["card.save", "card.move"]);
  await page.locator(".task").dragTo(page.locator(".column.done"));
  await page.waitForFunction(() => !!window.releaseReceipt);
  await button(page, "编辑任务 设计海报").click();
  await page.getByLabel("任务标题").fill("校对海报");
  await releaseReceipt(page, app);
  await button(page, "保存更改").click();
  await expect(page.getByRole("dialog")).toHaveCount(0);
  expect((await stateOf(app)).cards[0]).toMatchObject({ title: "校对海报", stage: "done" });
  await expect(page.locator(".column.done .task")).toHaveCount(1);
  expect(app.errors).toEqual([]);
});

test("moving a task while a new chat is being linked never discards that link", async ({ page }, info) => {
  const app = await workbench(page, info);
  await createBoardTask(page, "等待中断");
  await button(page, "开始对话").click();
  await expect(button(page, "选择模型 1")).toHaveText("GPT-6.3 Astra");
  await holdReceipt(page);
  await button(page, "发送").click();
  await page.waitForFunction(() => !!window.releaseReceipt);
  const before = await stateOf(app);
  expect(before.cards[0].chatID).toBe(before.chats[0].id);
  await button(page, "看板").click();
  await expect(button(page, "开始对话")).toBeVisible();
  await page.locator(".task").dragTo(page.locator(".column.doing"));
  await expect(page.locator(".column.doing .task")).toHaveCount(1);
  await releaseReceipt(page, app);
  const after = await stateOf(app);
  expect(after.cards[0]).toMatchObject({ stage: "doing", chatID: before.chats[0].id });
  expect(app.errors).toEqual([]);
});
