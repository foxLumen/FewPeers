// Isolated settings test. Everything below the renderer bridge is synthetic.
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
      import "./ui/styles.css";
      import { AccountSettings, ModelSettings } from "./ui/account-settings";
      import { AgentSettings } from "./ui/agent-settings";
      import { ShellContext } from "./ui/shell";
      import { ROUTES, newDraft, sources } from "./ui/model";
      import { request } from "./ui/transport";

      const project = { id: "fair", name: "春日市集", workspaces: [{ id: "design", name: "宣传物料" }] };
      const workspace = { projects: [project], accounts: [], modelRules: [], chats: [] };
      const connections = Object.fromEntries(ROUTES.map(route => [route, {
        available: ["codex", "antigravity", "grok", "pi"].includes(route), remembered: false
      }]));
      const snap = window.fixture = { workspace, connections, accountStatus: {} };
      const models = [
        { id: "example-quick", name: "轻快" }, { id: "example-pro", name: "专业", default: true },
        { id: "example-new", name: "新型号" }
      ];
      window.calls = [];
      window.fewpeers = { postMessage({id, method, params}) {
        const { route, accountID, remembered, target, name, key, ...rest } = params;
        if (method === "account.details") {
          window.fewpeersReceive({ id, result: {email: target.route + "@example.invalid", plan:"Pro"} });
          return;
        }
        window.calls.push([method, {
          ...rest, route, accountID, remembered, target, name, ...(key === undefined ? {} : { cleared: !key })
        }]);
        const reply = (result = { ok: true }, error) => window.fewpeersReceive({id, result, error});
        if (window.pause === method) {
          window.pause = undefined;
          window.release = reply;
          return;
        }
        if (window.fail === method) {
          window.fail = undefined;
          return reply(null, "模拟失败");
        }
        switch (method) {
          case "agents.save":
            if (rest.reset) delete workspace.agentLinks[rest.platform];
            else workspace.agentLinks[rest.platform] = rest.accounts;
            return reply();
          case "connection.probe": return reply(window.probe);
          case "native.login": case "native.cancelLogin": return reply();
          case "account.validate": return reply({ models });
          case "key.set":
            if (remembered && window.locked) return reply(null, "钥匙串不可用");
            if (accountID) snap.accountStatus[accountID] = { available: !!key, remembered };
            else connections[route] = { available: !!key, remembered };
            return reply();
          case "target.save":
          case "account.remove":
            workspace.accounts = workspace.accounts.filter(a => a.target.accountID !== target.accountID);
            if (method === "target.save" && target.accountID) {
              workspace.accounts.push({ name, target });
              if (!sources[target.route].api) snap.accountStatus[target.accountID] = connections[target.route];
            }
            return reply();
          case "models.list":
            return reply(window.catalog ?? { models, billingNotice: target.route === "grok" ? "无法确认订阅计费" : "" });
          case "models.save":
            workspace.modelRules = workspace.modelRules.filter(r =>
              r.target.accountID !== target.accountID || r.target.executor !== target.executor ||
              r.target.route !== target.route || r.projectID !== rest.projectID || r.workspaceID !== rest.workspaceID
            );
            if (rest.action !== "reset") workspace.modelRules.push(params);
            if (rest.makeDefault) workspace.default = target;
            return reply();
          default: throw Error("Unexpected " + method);
        }
      } };
      function Fixture() {
        const [current, setCurrent] = useState(structuredClone(snap));
        const [page, navigate] = useState({});
        const [notice, toast] = useState("");
        const refresh = window.refresh = async () => { setCurrent(structuredClone(snap)); return snap };
        const action = async (method, params) => { await request(method, params); await refresh() };
        const onModels = window.models = target => navigate({ target });
        const onAccounts = () => navigate({});
        window.accounts = (initial, accountID) => navigate({ initial, accountID });
        window.agents = () => navigate({ agents: true });
        window.newRecipient = () => newDraft(snap).targets[0];
        return <ShellContext.Provider value={{ project, workspaceID: "design", snap: current, refresh, toast, action }}>
          {page.agents ? <AgentSettings onAccounts={onAccounts} onModels={onModels} /> : page.target
            ? <ModelSettings initial={page.target} onAccounts={onAccounts} />
            : <AccountSettings initial={page.initial} accountID={page.accountID} onModels={onModels} />}
          <output>{notice}</output>
        </ShellContext.Provider>;
      }
      createRoot(document.getElementById("root")).render(<Fixture />);
    `,
  },
  outfile: "settings-fixture.js",
  jsx: "automatic",
  bundle: true,
  write: false,
  define: { "process.env.NODE_ENV": '"production"' },
});

const browser = await chromium.launch({
  channel: existsSync("/Applications/Google Chrome.app") ? "chrome" : undefined,
});
try {
  const page = await browser.newPage({ viewport: { width: 1000, height: 730 }, locale: "zh-CN" });
  const errors = [];
  page.on("pageerror", (error) => errors.push(String(error)));
  await page.route("**/*", (route) => route.abort());
  await page.setContent('<div id="root" style="width:550px;overflow:auto"></div>');
  for (const file of bundle.outputFiles) {
    if (file.path.endsWith(".css")) await page.addStyleTag({ content: file.text });
    else await page.addScriptTag({ content: file.text });
  }
  const button = (name, parent = page) => parent.getByRole("button", { name, exact: true });
  const field = (name) => page.getByLabel(name, { exact: true });
  const dialog = page.getByRole("dialog");
  const calls = () => page.evaluate(() => window.calls);
  const methods = async () => (await calls()).map(([method]) => method);
  const last = async (method) => (await calls()).findLast(([name]) => name === method)?.[1];
  const add = async (route, name) => {
    await button("添加账号").click();
    await button(route, dialog).click();
    await field("账号名称").fill(name);
  };
  const fits = async () => {
    expect(await page.locator("#root").evaluate(el => el.scrollWidth <= el.clientWidth)).toBe(true);
  };
  page.setDefaultTimeout(4000);
  await expect(button("添加账号")).toBeVisible();
  await expect(page.getByText(/codex@example.invalid/).first()).toBeVisible();
  await fits();
  expect(await calls()).toEqual([]);

  // A program on disk isn't a verified subscription. A cancelled login must not probe or save.
  await add("Codex", "个人");
  await expect(button("Pi", dialog)).toHaveCount(0);
  await button("检查本机登录").click();
  await expect(dialog).toContainText("无法确认登录身份");
  await expect(button("保存账号")).toBeDisabled();
  await page.evaluate(() => { window.pause = "native.login" });
  await button("浏览器登录").click();
  await expect(dialog).toContainText("本机登录");
  expect(await methods()).toEqual(["connection.probe"]);
  await button("继续登录").click();
  await button("取消登录").click();
  await page.evaluate(() => window.release());
  await expect(button("检查本机登录")).toBeEnabled();
  expect(await methods()).toEqual(["connection.probe", "native.login", "native.cancelLogin"]);
  await page.evaluate(() => { window.probe = { accountID: "a".repeat(32), identity: "a***@example.invalid", probeID: "fixture-probe" } });
  await button("浏览器登录").click();
  await button("继续登录").click();
  await expect(dialog).toContainText("a***@example.invalid");
  await button("保存账号").click();
  await expect(button("管理 个人")).toBeVisible();
  expect((await methods()).slice(-3)).toEqual(["native.login", "connection.probe", "target.save"]);
  expect(await last("target.save")).toMatchObject({
    projectID: "fair", workspaceID: "design", probeID: "fixture-probe",
    target: { accountID: "a".repeat(32) },
  });
  expect(JSON.stringify(await calls())).not.toContain("example.invalid");
  await add("Codex", "同一账号");
  await button("检查本机登录").click();
  await expect(dialog).toContainText("已添加");
  await expect(button("保存账号")).toBeDisabled();
  await button("取消", dialog).click();
  await button("管理 个人").click();
  await page.evaluate(() => { window.probe.accountID = "b".repeat(32) });
  await button("检查本机登录").click();
  await expect(dialog).toContainText("不一致");
  await field("账号名称").fill("个人订阅");
  await button("保存更改").click();
  await expect(button("管理 个人订阅")).toBeVisible();
  expect((await last("target.save")).target.accountID).toEqual("a".repeat(32));
  expect(await methods()).not.toContain("key.set");

  // Closing a request for validation drops the response, never saving the key.
  await page.evaluate(() => { window.calls = []; window.pause = "account.validate" });
  await add("Gemini", "临时");
  await field("API 密钥").fill("synthetic-only");
  await button("保存账号").click();
  await page.waitForFunction(() => !window.pause);
  await button("取消", dialog).click();
  await expect(dialog).toHaveCount(0);
  await page.evaluate(() => window.release({ models: [{ id: "cancelled" }] }));
  expect(await methods()).toEqual(["account.validate"]);

  // The full catalog, including the provider's default, comes from the supplied credential.
  await page.evaluate(() => { window.calls = []; window.locked = true });
  await add("DeepSeek", "工作");
  await field("API 密钥").fill("synthetic-only");
  await field("保存在这台 Mac 的钥匙串").check();
  await button("保存账号").click();
  await expect(button("管理 工作")).toBeVisible();
  await expect(page.locator("#root")).toContainText(/账号已添加.*钥匙串/);
  expect(await methods()).toEqual(["account.validate", "key.set", "target.save", "key.set"]);
  const saved = await last("target.save");
  expect(saved.target.model).toBe("example-pro");
  expect(saved.target.accountID).toMatch(/^[a-f0-9]{32}$/);
  expect(saved.makeDefault).toBeFalsy();
  expect((await calls()).filter(([m]) => m === "key.set").map(([, p]) => p.remembered)).toEqual([false, true]);
  await button("管理 工作").click();
  await expect(field("API 密钥")).toHaveValue("");
  await button("取消", dialog).click();
  await add("DeepSeek", "工作");
  await field("API 密钥").fill("synthetic-only");
  await button("保存账号").click();
  await expect(dialog.getByRole("alert")).toContainText("名称已在使用");
  expect(await methods()).toHaveLength(4);
  await field("账号名称").fill("备用");
  await page.evaluate(() => { window.fail = "target.save" });
  await button("保存账号").click();
  await expect(dialog).toContainText("模拟失败");
  const cleanup = await last("key.set");
  expect(cleanup.cleared).toBe(true);
  expect(cleanup.accountID).toBe((await last("target.save")).target.accountID);
  expect(cleanup.accountID).not.toBe(saved.target.accountID);
  await page.evaluate(() => { window.fail = "account.validate" });
  await field("API 密钥").fill("synthetic-only");
  await button("保存账号").click();
  await expect(button("仅保存，稍后检查")).toBeVisible();
  expect((await methods()).at(-1)).toBe("account.validate");
  await field("API 密钥").fill("replacement");
  await expect(button("仅保存，稍后检查")).toHaveCount(0);
  await page.evaluate(() => { window.fail = "account.validate" });
  await button("保存账号").click();
  await button("仅保存，稍后检查").click();
  await expect(button("管理 备用")).toBeVisible();
  await expect(page.locator("#root")).toContainText("待检查");
  await button("管理 备用").click();
  await button("移除账号").click();
  await button("确认移除").click();
  await expect(button("管理 备用")).toHaveCount(0);
  expect((await methods()).slice(-2)).toEqual(["key.set", "account.remove"]);
  expect((await last("key.set")).cleared).toBe(true);
  expect(await methods()).not.toContain("models.list");
  await fits();

  // Saving a display rule never elects a new global connection implicitly.
  await button("查看 工作 的模型").click();
  await expect(field("平台")).toHaveValue("fewpeers");
  await expect(field("显示 专业")).toBeChecked();
  await expect(field("显示 专业")).toBeDisabled();
  expect((await methods()).filter(m => m === "models.list")).toHaveLength(1);
  expect(await last("models.list")).toMatchObject({ projectID: "fair", workspaceID: "design",
    target: { route: "deepseek", accountID: saved.target.accountID } });
  await field("搜索模型").fill("EXAMPLE-NEW");
  await expect(field("显示 轻快")).toHaveCount(0);
  await field("显示 新型号").uncheck();
  await field("搜索模型").clear();
  await button("设 轻快 为默认").click();
  await button("保存设置").click();
  await expect.poll(async () => (await last("models.save"))?.target.model).toBe("example-quick");
  const rule = await last("models.save");
  expect(rule.makeDefault).toBeFalsy();
  expect(rule.projectID).toBeFalsy();
  expect(rule.visible).toEqual(["example-quick", "example-pro"]);
  await field("作用范围").selectOption("workspace");
  await expect(field("显示 新型号")).not.toBeChecked();
  await expect(field("设为新对话的默认连接")).toHaveCount(0);
  await button("设 新型号 为默认").click();
  await expect(field("显示 新型号")).toBeChecked();
  await button("保存设置").click();
  await expect.poll(async () => (await last("models.save"))?.workspaceID).toBe("design");
  expect(await last("models.save")).toMatchObject({
    projectID: "fair", workspaceID: "design", target: { model: "example-new" }, visible: [],
  });
  await button("恢复全局设置").click();
  await expect(field("显示 新型号")).not.toBeChecked();
  await field("作用范围").selectOption("global");
  // Choosing an already visible default must not unhide future models when the catalog shrinks.
  await page.evaluate(() => { window.catalog = { models: [
    { id: "example-quick", name: "轻快" }, { id: "example-pro", name: "专业" },
  ] } });
  await button("刷新模型").click();
  await expect(field("显示 新型号")).toHaveCount(0);
  await button("设 专业 为默认").click();
  await expect(page.getByText(/新增型号默认隐藏/)).toBeVisible();
  await page.evaluate(() => { window.catalog = undefined });
  await field("设为新对话的默认连接").check();
  await button("保存设置").click();
  await expect.poll(async () => (await last("models.save"))?.makeDefault).toBe(true);
  await fits();

  // A stale catalog must never overwrite another account. A billing warning blocks activation.
  await page.evaluate(() => { window.pause = "models.list" });
  await field("平台").selectOption("antigravity");
  await page.waitForFunction(() => !window.pause);
  await field("平台").selectOption("grok");
  await expect(page.getByRole("alert")).toContainText("无法确认订阅计费");
  await page.evaluate(() => window.release({ models: [{ id: "late", name: "其他账号的型号" }] }));
  await expect(page.locator("#root")).not.toContainText("其他账号的型号");
  await expect(button("保存设置")).toBeDisabled();
  await field("平台").selectOption("codex");
  await field("账号").selectOption({ index: await field("账号").locator("option").count() - 1 });
  await expect.poll(async () => (await last("models.list")).target.executor).toBe("codex");
  expect((await last("models.list")).target.accountID).toBe(saved.target.accountID);
  await page.evaluate(() => { window.catalog = { models: [{ id: "new", name: "新".repeat(250) }] } });
  await button("刷新模型").click();
  await expect(page.locator("#root")).toContainText("不可用");
  await expect(button("保存设置")).toBeDisabled();
  await fits();
  await page.setViewportSize({ width: 1280, height: 820 });
  await page.locator("#root").evaluate(el => { el.style.width = "830px" });
  await fits();
  // Missing keys cannot borrow a legacy credential. Managing the original slot never edits a named one.
  await page.evaluate(async id => {
    window.calls = [];
    delete window.fixture.accountStatus[id];
    window.fixture.connections.deepseek = { available: true, remembered: true };
    await window.refresh();
    window.accounts("deepseek", id);
  }, saved.target.accountID);
  await expect(field("账号名称")).toHaveValue("工作");
  await expect(field("API 密钥")).toHaveValue("");
  await field("账号名称").fill("工作账号");
  await button("保存更改").click();
  await expect(button("管理 工作账号")).toBeVisible();
  expect(await methods()).toEqual(["target.save"]);
  await page.evaluate(target => window.models(target), saved.target);
  await expect(page.getByText(/这个账号缺少密钥/)).toBeVisible();
  expect(await methods()).toEqual(["target.save"]);
  await button("管理账号").click();
  await button("管理 DeepSeek 原有密钥").click();
  await expect(field("API 密钥")).toHaveValue("");
  await button("移除密钥").click();
  await button("确认移除").click();
  await expect(button("管理 DeepSeek 原有密钥")).toHaveCount(0);
  expect(await methods()).toEqual(["target.save", "key.set"]);
  expect((await last("key.set")).accountID).toBeUndefined();
  expect((await last("key.set")).cleared).toBe(true);
  await button("管理 个人订阅").click();
  await button("移除账号").click();
  await button("确认移除").click();
  await expect(button("管理 个人订阅")).toHaveCount(0);
  expect(await methods()).toEqual(["target.save", "key.set", "account.remove"]);

  // FewPeers runs through the installed subscription even if standalone Codex is off.
  await page.evaluate(async accountID => {
    const { workspace, connections, accountStatus } = window.fixture;
    workspace.agentLinks = { codex: [] };
    delete workspace.default;
    for (const route in connections) connections[route].available = route === "codex";
    accountStatus[accountID] = { available: true };
    await window.refresh();
    window.agents();
  }, saved.target.accountID);
  const recipient = () => page.evaluate(() => window.newRecipient());
  const subscription = { route: "codex", executor: "fewpeers", model: "" };
  const first = page.locator(".agent-option").filter({ has: page.locator(".agent-first") });
  const priority = page.getByText(/新对话优先使用「模型」中设置的默认连接/);
  await expect(first).toContainText("ChatGPT 订阅");
  await expect(priority).toHaveCount(0);
  expect(await recipient()).toEqual(subscription);
  await button("优先使用 DeepSeek API · 工作账号").click();
  await button("保存连接").click();
  await expect(first).toContainText("DeepSeek API");
  await expect.poll(recipient).toEqual(saved.target);
  await page.evaluate(async target => {
    window.fixture.workspace.default = target;
    await window.refresh();
  }, { ...subscription, model: "saved" });
  await expect(priority).toContainText("ChatGPT 订阅");
  expect(await recipient()).toEqual({ ...subscription, model: "saved" });
  await button("自动使用兼容账号").click();
  await expect(first).toContainText("ChatGPT 订阅");
  await expect(priority).toHaveCount(0);
  await page.evaluate(() => { delete window.fixture.workspace.default });
  expect(await recipient()).toEqual(subscription);
  // A missing saved subscription never borrows the still-available API.
  const missing = { ...subscription, accountID: "c".repeat(32) };
  await page.evaluate(async target => {
    const { workspace, connections } = window.fixture;
    workspace.accounts.push({ name: "未安装", target: { route: target.route, accountID: target.accountID, model: "" } });
    workspace.default = target;
    connections.codex.available = false;
    await window.refresh();
  }, missing);
  expect(await recipient()).toEqual(missing);
  await expect(first).toContainText("DeepSeek API");
  await page.evaluate(async () => {
    const { workspace, accountStatus } = window.fixture;
    delete workspace.default;
    for (const id in accountStatus) accountStatus[id].available = false;
    await window.refresh();
  });
  await expect(page.locator(".agent-first")).toHaveCount(0);
  await expect(button("配置 FewPeers")).toContainText("未连接");
  await expect(button("管理账号")).toBeEnabled();
  expect(await recipient()).toEqual({ route: "codex", model: "" });

  expect(errors).toEqual([]);
  console.log("Settings passed: named accounts, sign-in, key storage, scoped model rules and stale responses.");
} finally {
  await browser.close();
}
