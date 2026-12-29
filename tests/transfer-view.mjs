import { after, test } from "node:test";
import { existsSync } from "node:fs";
import { chromium, expect } from "@playwright/test";
import { build } from "esbuild";

const { outputFiles } = await build({
  entryPoints: ["ui/main.tsx"],
  bundle: true,
  write: false,
  outfile: "transfer-fixture.js",
  platform: "browser",
  jsx: "automatic",
  define: { "process.env.NODE_ENV": '"production"' },
});
const browser = await chromium.launch({
  channel: existsSync("/Applications/Google Chrome.app") ? "chrome" : undefined,
});
after(() => browser.close());

async function fixture(t, deferModelCheck = false, withLogin = false, origin = false) {
  const page = await browser.newPage({ viewport: { width: 1100, height: 760 }, locale: "zh-CN" });
  t.after(() => page.close());
  page.setDefaultTimeout(3000);
  await page.route("**/*", (route) => route.abort());
  const fixtureURL = "https://fewpeers.test/";
  await page.route(fixtureURL, (route) =>
    route.fulfill({ contentType: "text/html", body: '<div id="root"></div>' }),
  );
  await page.goto(fixtureURL);
  await page.evaluate(([deferred, login, origin]) => {
    const target = { route: "codex", model: "fixture-model" };
    const source = {
      title: "原应用示例",
      target,
      preview: "原问题\n\n要引用的选段及未引用部分",
      messages: [
        { role: "user", content: "原问题" },
        { role: "assistant", content: "**要引用的选段**及未引用部分" },
      ],
    };
    const project = { id: "source", name: "来源项目", folder: "/fixture/source" };
    const fallback = { id: "other", name: "其他项目", folder: "/fixture/other" };
    const workspace = {
      revision: 1,
      activeProject: project.id,
      projects: [project, fallback],
      chats: [{
        id: "local",
        projectID: project.id,
        title: "本地原对话",
        updated: 1,
        turns: [{
          id: "local-turn",
          at: 1,
          prompt: "原问题",
          replies: [{ id: "local-reply", target, status: "done", text: "本地回答" }],
        }],
      }],
      cards: [],
      models: { codex: target.model },
      default: target,
      preferences: { discoveryDisabled: true },
    };
    if (origin) {
      workspace.chats[0].origin = {...source, target: {...target, loginID:"a".repeat(32)}};
      workspace.chats[0].turns = [];
    }
    const connections = Object.fromEntries(
      ["codex", "antigravity", "cursor", "grok", "pi", "deepseek", "glm", "gemini"]
        .map((route) => [route, { available: route === "codex" || (login && route === "antigravity") }]),
    );
    const models = { models: [{ id: target.model, name: "合成模型", default: true }] };
    let receive;
    window.sent = [];
    window.login = login ? "a".repeat(32) : undefined;
    window.catalogRequests = [];
    if (deferred) {
      localStorage.setItem("fewpeers.models.v1:source||codex|codex|", JSON.stringify(models));
    }
    window.fewpeers = {
      receive: (fn) => { receive = fn; },
      postMessage({ id, method, params }) {
        const result = (value) => receive({ id, result: structuredClone(value) });
        if (method === "snapshot") result({ workspace, connections });
        else if (method === "connection.probe") result({accountID:window.login, probeID:"test-binding", identity:"本机新登录"});
        else if (method === "account.details") result({email:"fixture@example.invalid", loginID:window.login});
        else if (method === "native.files") result([{name:"合同.txt", text:"只给原定账号的草稿"}]);
        else if (method === "history.list") {
          result({ items: params.projectID === "source" && params.route === "codex" ? [{ title: source.title, key: "history-choice", updated: 1, route: "codex" }] : [] });
        } else if (method === "history.preview") result(source);
        else if (method === "models.list") {
          window.catalogRequests.push(params.target);
          const catalog = {...models, loginID:params.target.route === "antigravity" ? "c".repeat(32) : window.login};
          if (params.target.loginID && params.target.loginID !== catalog.loginID) {
            receive({id, error:"本机登录与所选账号不一致"});
          } else if (deferred && params.projectID === "source") window.finishModelCheck = () => result(catalog);
          else result(catalog);
        } else if (method === "chat.review") {
          window.sent.push(JSON.parse(JSON.stringify(params)));
          window.rejectReview = () => receive({ id, error: "评审检查未通过" });
        } else if (method === "chat.send") {
          window.sent.push(JSON.parse(JSON.stringify(params)));
          window.rejectSend = () => receive({ id, error: "发送检查未通过" });
          window.acceptSend = () => {
            workspace.chats.push({
              id: "accepted",
              projectID: params.projectID,
              workspaceID: params.workspaceID,
              title: "新的交接对话",
              updated: 2,
              turns: [{
                id: "accepted-turn",
                at: 2,
                prompt: params.prompt,
                context: params.context,
                replies: [],
              }],
            });
            workspace.revision++;
            result({ id: "accepted" });
          };
        } else result({ ok: true });
      },
    };
    window.changeLocation = (kind) => {
      if (kind === "archive") project.archived = true;
      else project.folder = "/fixture/moved";
      workspace.revision++;
      receive({ event: { kind: "changed" } });
    };
  }, [deferModelCheck, withLogin, origin]);
  for (const file of outputFiles) {
    if (file.path.endsWith(".css")) await page.addStyleTag({ content: file.text });
    else await page.addScriptTag({ content: file.text });
  }
  await expect(page.getByLabel("输入问题")).toBeVisible();
  return page;
}
const button = (page, name) => page.getByRole("button", { name, exact: true });
const requests = (page) => page.evaluate(() => window.sent);

async function preview(page) {
  await button(page, "找对话").click();
  await page.getByText("原应用示例", { exact: true }).click();
  const answer = page.getByRole("dialog").locator(".markdown strong");
  await expect(answer).toHaveText("要引用的选段");
  return answer;
}

async function transferSelection(page) {
  const answer = await preview(page);
  await answer.evaluate((el) => {
    const range = document.createRange();
    range.selectNodeContents(el);
    const selection = window.getSelection();
    selection.removeAllRanges();
    selection.addRange(range);
  });
  await button(page, "引用选段到新对话").click();
  await expect(page.getByLabel("交接内容")).toHaveValue("要引用的选段");
  await page.getByLabel("下一步要求").fill("交接后的要求");
}

test("a pending transfer explains closing and recovers from rejection", async (t) => {
  const page = await fixture(t);
  await transferSelection(page);
  const dialog = page.getByRole("dialog");
  expect(await requests(page)).toHaveLength(0);
  await button(dialog, "开始新对话").click();
  await page.waitForFunction(() => window.sent.length === 1);
  expect((await requests(page))[0]).toMatchObject({
    projectID: "source", context: "要引用的选段", prompt: "交接后的要求",
  });
  await expect(button(dialog, "取消")).toHaveCount(0, { timeout: 1000 });
  await expect(button(dialog, "关闭窗口")).toBeEnabled();
  await expect(dialog.getByRole("status")).toHaveText("请求已发出，关闭窗口后仍会处理。");
  await page.evaluate(() => window.rejectSend());
  await expect(dialog.getByRole("alert")).toHaveText("发送检查未通过");
  await expect(page.getByLabel("交接内容")).toHaveValue("要引用的选段");
  await expect(page.getByLabel("下一步要求")).toHaveValue("交接后的要求");
  await expect(button(dialog, "取消")).toBeEnabled();
  await expect(button(dialog, "关闭")).toBeEnabled();
  await button(dialog, "开始新对话").click();
  await page.waitForFunction(() => window.sent.length === 2);
  await page.evaluate(() => window.acceptSend());
  await expect(dialog).toHaveCount(0);
  await expect(page.locator(".bubble")).toHaveText("交接后的要求");
});

const closeActions = {
  footer: (page, dialog) => button(dialog, "关闭窗口").click(),
  Escape: (page) => page.keyboard.press("Escape"),
  backdrop: (page, dialog) => dialog.dispatchEvent("mousedown"),
};
for (const [name, close] of Object.entries(closeActions)) {
  test("closing a pending transfer via " + name + " preserves a late error notice", async (t) => {
    const page = await fixture(t);
    await transferSelection(page);
    const dialog = page.getByRole("dialog");
    await button(dialog, "开始新对话").click();
    await expect(dialog.getByRole("status")).toContainText("请求已发出");
    await close(page, dialog);
    await expect(dialog).toHaveCount(0);
    await page.evaluate(() => window.rejectSend());
    await expect(page.getByRole("status")).toContainText("发送检查未通过");
    expect(await requests(page)).toHaveLength(1);
  });
}

test("an open transfer cannot send selected text to the fallback project", async (t) => {
  const page = await fixture(t);
  await transferSelection(page);
  await page.evaluate(() => window.changeLocation("archive"));
  await expect(page.locator(".sidebar").getByText("来源项目", { exact: true })).toHaveCount(0);
  await expect(page.getByLabel("交接内容")).toHaveValue("要引用的选段");
  await expect(button(page, "开始新对话")).toBeDisabled({ timeout: 1000 });
  await expect(page.getByRole("dialog").getByRole("alert")).toContainText("工作区已变更");
  await expect(button(page, "取消")).toBeEnabled();
  expect(await requests(page)).toHaveLength(0);
});

test("a late acceptance cannot take the user back to the original project", async (t) => {
  const page = await fixture(t);
  await transferSelection(page);
  await button(page, "开始新对话").click();
  await page.waitForFunction(() => window.sent.length === 1);
  await page.evaluate(() => window.changeLocation("archive"));
  await expect(page.locator(".sidebar").getByText("来源项目", { exact: true })).toHaveCount(0);
  await page.evaluate(() => window.acceptSend());
  await expect(page.getByRole("dialog")).toHaveCount(0);
  await expect(page.getByRole("status")).toContainText("发起交接时的工作区");
  await expect(page.getByLabel("输入问题")).toHaveValue("");
  expect(await requests(page)).toHaveLength(1);
  expect((await requests(page))[0].projectID).toBe("source");
});

test("the directory of a selected local handoff is rechecked after model confirmation", async (t) => {
  const page = await fixture(t, true);
  await button(page, "找对话").click();
  await page.getByRole("dialog").getByText("本地原对话", { exact: true }).click();
  await button(page, "接着做").click();
  await expect(page.getByLabel("交接内容")).toHaveValue(/本地回答/);
  await page.getByLabel("下一步要求").fill("待核对的交接");
  await button(page, "开始新对话").click();
  await page.waitForFunction(() => window.finishModelCheck);
  await page.evaluate(() => window.changeLocation("move"));
  await expect(page.locator('main button[title="在访达中打开 /fixture/moved"]')).toHaveCount(1);
  await page.evaluate(() => window.finishModelCheck());
  await expect(page.getByRole("dialog").getByRole("alert")).toContainText("工作区已变更", { timeout: 1000 });
  await expect(button(page, "开始新对话")).toBeDisabled();
  await expect(button(page, "取消")).toBeEnabled();
  expect(await requests(page)).toHaveLength(0);
});

test("a transfer can be dismissed before the request reaches the host", async (t) => {
  const page = await fixture(t, true);
  await transferSelection(page);
  await button(page, "开始新对话").click();
  await page.waitForFunction(() => window.finishModelCheck);
  await page.keyboard.press("Escape");
  await expect(page.getByRole("dialog")).toHaveCount(0);
  await page.evaluate(() => window.finishModelCheck());
  expect(await requests(page)).toHaveLength(0);
});

test("a preview from the former directory cannot seed a new transfer", async (t) => {
  const page = await fixture(t);
  await preview(page);
  await page.evaluate(() => window.changeLocation("move"));
  await expect(page.getByRole("dialog").locator(".markdown")).toHaveCount(0, { timeout: 1000 });
  await expect(button(page, "引用到新对话")).toHaveCount(0);
  expect(await requests(page)).toHaveLength(0);
});

async function submitReview(page) {
  await button(page, "找对话").click();
  await page.getByRole("dialog").getByText("本地原对话", { exact: true }).click();
  await button(page, "邀请评审").click();
  const dialog = page.getByRole("dialog");
  await dialog.getByLabel("评审要求").fill("请核对原对话");
  await dialog.getByRole("checkbox", { name: /确认让/ }).check();
  await button(dialog, "开始评审").click();
  return dialog;
}

test("a dispatched review remains active after closing, with a late error notice", async (t) => {
  const page = await fixture(t);
  const dialog = await submitReview(page);
  await page.waitForFunction(() => window.sent.length === 1);
  expect((await requests(page))[0]).toMatchObject({
    chatID: "local", turnID: "local-turn", criteria: "请核对原对话",
  });
  await expect(button(dialog, "取消")).toHaveCount(0, { timeout: 800 });
  await expect(dialog.getByRole("status")).toContainText("请求已发出");
  await button(dialog, "关闭窗口").click();
  await page.evaluate(() => window.rejectReview());
  await expect(page.getByRole("status")).toContainText("评审检查未通过");
  expect(await requests(page)).toHaveLength(1);
});

for (const kind of ["move", "cancel"]) {
  test("a review rechecks its destination before dispatch on " + kind, async (t) => {
    const page = await fixture(t, true);
    const dialog = await submitReview(page);
    await page.waitForFunction(() => window.finishModelCheck);
    if (kind === "move") {
      await page.evaluate(() => window.changeLocation("move"));
      await expect(page.locator('main button[title="在访达中打开 /fixture/moved"]')).toHaveCount(1);
    } else {
      await button(dialog, "取消").click();
      await expect(dialog).toHaveCount(0);
    }
    await page.evaluate(() => window.finishModelCheck());
    if (kind === "move") {
      await expect(dialog.getByRole("alert")).toContainText("工作区已变更", { timeout: 800 });
      await expect(button(dialog, "开始评审")).toBeDisabled();
    }
    expect(await requests(page)).toHaveLength(0);
  });
}

for (const payload of ["message", "attachment"]) {
  test("editing " + payload + " keeps its original login when probing another account", async (t) => {
    const page = await fixture(t, false, true);
    const input = page.getByLabel("输入问题");
    await expect(button(page, "选择模型 1")).toHaveText("合成模型");
    if (payload === "message") await input.fill("请核对原来的草稿");
    else {
      await button(page, "添加资料").click();
      await expect(button(page,"合同.txt")).toBeVisible();
    }
    if (payload === "message") {
      await button(page,"加评审").click();
      await page.getByLabel("评审要求").fill("只评审原来的账号");
      await expect(button(page, "选择模型 评审1")).toHaveText("合成模型");
    }
    await page.evaluate(() => {window.login = "b".repeat(32)});
    await button(page,"设置").click();
    await button(page,"账号").click();
    await button(page,"绑定 Codex 账号").click();
    await button(page,"检查本机登录").click();
    await expect(page.getByText(/已确认身份/)).toBeVisible();
    await button(page,"取消").click();
    await button(page,"设置").click();
    if (payload === "message") await expect(input).toHaveValue("请核对原来的草稿");
    else await expect(button(page,"合同.txt")).toBeVisible();
    await page.waitForFunction(() => window.catalogRequests.length > 1);
    const last = await page.evaluate(() => window.catalogRequests.at(-1));
    expect(last.loginID).toBe("a".repeat(32));
    await expect(page.locator(".member-alert")).toContainText("登录与所选账号不一致");
    if (payload === "attachment") await input.fill("消息");
    await button(page,"发送").click();
    await expect(page.getByRole("alert").last()).toBeVisible();
    expect(await requests(page)).toHaveLength(0);
    await button(page,"选择账号 1").click();
    await page.getByRole("option", { name: "改用本机当前登录" }).click();
    await expect(page.locator(".member-alert")).toHaveCount(0);
    await expect(button(page,"选择模型 1")).toHaveText("合成模型");
    await button(page,"发送").click();
    await page.waitForFunction(() => window.sent.length === 1);
    const [request] = await requests(page);
    expect(request.targets[0].loginID).toBe("b".repeat(32));
    expect(request.review).toBeUndefined();
    if (payload === "attachment") expect(request.files[0].name).toBe("合同.txt");
    else expect(request.prompt).toBe("请核对原来的草稿");
    await page.evaluate(() => window.acceptSend());
  });
}

test("changing login in a verified empty origin opens a separate chat without the old transcript", async t => {
  const page = await fixture(t, false, true, true);
  await page.locator(".open-chat", {hasText:"本地原对话"}).click();
  await expect(page.locator(".origin")).toBeVisible();
  await page.getByLabel("输入问题").fill("请只发送这句话");
  await page.evaluate(() => {window.login = "b".repeat(32)});
  await button(page,"选择账号 1").click();
  await page.getByRole("option", {name:"改用本机当前登录"}).click();
  await expect(page.locator(".fork-note")).toContainText("另开对话");
  await expect(button(page,"选择模型 1")).toHaveText("合成模型");
  await button(page,"发送").click();
  await page.waitForFunction(() => window.sent.length === 1);
  const [request] = await requests(page);
  expect(request.chatID).toBeUndefined();
  expect(request.context).toBeUndefined();
  expect(request.prompt).toBe("请只发送这句话");
  expect(request.targets[0].loginID).toBe("b".repeat(32));
});
