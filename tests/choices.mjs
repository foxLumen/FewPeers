import { expect, test } from "@playwright/test";
import { join } from "node:path";
import { readFile, writeFile, mkdir, realpath } from "node:fs/promises";
import { workbench, ask } from "./support.mjs";

const button = (page, name) => page.getByRole("button", { name, exact: true });
const saved = async (session) => JSON.parse(await readFile(join(session.dir, "workspace.json"), "utf8"));

// The next lookup can designate a new default while the user is looking at
// the original selection. Only catalogue replies are adapted by this helper.
async function mutableCatalogue(page) {
  await page.addInitScript(() => {
    const now = Date.now.bind(Date);
    window.advanceCatalogue = () => {
      window.changed = true;
      Date.now = () => now() + 181000;
    };
    let deliver;
    Object.defineProperty(window, "fewpeersReceive", {
      configurable: true,
      set: (handler) => {
        deliver = (packet) => {
          const rows = packet.result?.models;
          if (Array.isArray(rows)) {
            if (window.changed) {
              rows[0].default = false;
              rows[1].default = true;
              if (rows[0].defaultEffort === "medium") rows[0].defaultEffort = "high";
              if (window.retire) rows.shift();
            }
            for (let i = 0; i < 6; i++) rows.push({ id: "more-" + i, name: "候选 " + i });
          }
          handler(packet);
        };
      },
      get: () => deliver,
    });
  });
}
test("the advertised model and effort survive a change to the catalogue default", async ({ page }, info) => {
  await mutableCatalogue(page);
  const session = await workbench(page, info);
  await expect(button(page, "选择模型 1")).toHaveText("GPT-6.3 Astra");
  await expect(button(page, "思考程度 1")).toContainText("中");
  await page.getByLabel("输入问题").fill("核对这份说明");
  await page.evaluate(() => window.advanceCatalogue());
  await button(page, "发送").click();
  await expect(button(page, "邀请评审")).toBeVisible();
  expect((await saved(session)).chats[0].turns[0].replies[0].target).toMatchObject({
    model: "gpt-6.3-astra",
    effort: "medium",
  });
  expect(session.calls.filter((c) => c.method === "models.list").length).toBeGreaterThanOrEqual(2);
  expect(session.errors).toEqual([]);
});

test("a withdrawn default never silently changes the outgoing recipient", async ({ page }, info) => {
  await mutableCatalogue(page);
  const session = await workbench(page, info);
  await expect(button(page, "选择模型 1")).toHaveText("GPT-6.3 Astra");
  await page.evaluate(() => {
    window.retire = true;
    window.advanceCatalogue();
  });
  await ask(page, "未获同意不能转发");
  await expect(page.getByRole("alert")).toContainText("不可用", { timeout: 1400 });
  await expect(page.getByLabel("输入问题")).toHaveValue("未获同意不能转发");
  expect(session.calls.filter((c) => c.method === "chat.send")).toHaveLength(0);
  await button(page, "选择模型 1").click();
  await page.getByRole("option", { name: "刷新列表" }).click();
  await expect(button(page, "选择模型 1")).toHaveText("GPT-6.2 Sol");
  await button(page, "发送").click();
  await expect(button(page, "邀请评审")).toBeVisible();
  expect((await saved(session)).chats[0].turns[0].replies[0].target.model).toBe("gpt-6.2-sol");
  expect(session.errors).toEqual([]);
});

for (const action of ["评审", "接力"]) {
  test(action + "Enter with no results never submits the dialog", async ({ page }, info) => {
    await mutableCatalogue(page);
    const session = await workbench(page, info);
    await ask(page, "制定活动方案");
    await expect(button(page, "邀请评审")).toBeVisible();
    await button(page, action === "评审" ? "邀请评审" : "接着做").click();
    const panel = page.getByRole("dialog");
    const field = panel.getByLabel(action === "评审" ? "评审要求" : "下一步要求");
    await field.fill("不能通过搜索框提交");
    await panel.locator(".model-pick").click();
    const search = panel.getByLabel("搜索选项");
    await search.fill("zz-no-such-model");
    await expect(panel.locator(".fp-empty")).toBeVisible();
    await search.press("Enter");
    await expect(panel.locator(".fp-empty")).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(field).toHaveValue("不能通过搜索框提交", { timeout: 900 });
    expect(session.calls.filter((c) => c.method === "chat.send")).toHaveLength(1);
    expect(session.calls.filter((c) => c.method === "chat.review")).toHaveLength(0);
    expect(session.errors).toEqual([]);
  });
}
test("legacy chats with unrecorded model never advertise a new catalogue default as their own", async ({
  page,
}, info) => {
  const session = await workbench(page, info);
  await ask(page, "旧版未保存参数");
  await expect(button(page, "邀请评审")).toBeVisible();
  const before = await saved(session);
  const reply = before.chats[0].turns[0].replies[0];
  reply.target = { route: "codex", model: "" };
  reply.modelUsed = "gpt-6.2-sol";
  await writeFile(join(session.dir, "workspace.json"), JSON.stringify(before));
  await session.restart();
  await page.locator(".open-chat", { hasText: "旧版未保存参数" }).click();
  await expect(button(page, "选择模型 1")).toHaveText("原会话型号", { timeout: 1300 });
  await button(page, "选择模型 1").click();
  await page.getByRole("option", { name: "GPT-6.2 Sol" }).click();
  await expect(button(page, "恢复原选择")).toBeVisible();
  await button(page, "恢复原选择").click();
  await expect(button(page, "选择模型 1")).toHaveText("原会话型号");
  expect(session.calls.filter((c) => c.method === "chat.send")).toHaveLength(1);
  expect(session.errors).toEqual([]);
});

test("implicit and explicit use of the same API effort cannot submit two identical paid roles", async ({
  page,
}, info) => {
  const session = await workbench(page, info, { empty: true });
  await button(page, "设置").click();
  await button(page, "账号").click();
  await button(page, "添加账号").click();
  await button(page.getByRole("dialog"), "DeepSeek").click();
  await page.getByLabel("账号名称").fill("预算组");
  await page.getByLabel("API 密钥", { exact: true }).fill("only-test-catalog");
  await button(page, "保存账号").click();
  await expect(button(page, "管理 预算组")).toBeVisible();
  await button(page, "设置").click();
  await expect(button(page, "选择模型 1")).toHaveText("deepseek-flash");
  await button(page, "加评审").click();
  await button(page, "选择模型 评审1").click();
  await page.getByRole("option", { name: "deepseek-flash", exact: true }).click();
  await ask(page, "核实预算");
  await expect(page.getByRole("alert")).toContainText("相同的模型组合", { timeout: 1300 });
  expect(session.calls.filter((c) => c.method === "chat.send")).toHaveLength(0);
  await button(page, "思考程度 评审1").click();
  await page.getByRole("option", { name: "低", exact: true }).click();
  await button(page, "发送").click();
  await expect(page.locator(".judge .markdown")).toHaveCount(1);
  const { chats } = await saved(session);
  const first = chats[0].turns[0];
  expect(first.replies[0].target.effort).toBe("high");
  expect(first.judge.target.effort).toBe("low");
  expect(session.errors).toEqual([]);
});

test("a review and a handoff keep the models visible in their own editors", async ({ page }, info) => {
  await mutableCatalogue(page);
  const session = await workbench(page, info);
  await ask(page, "按实际接收者核对");
  await button(page, "邀请评审").click();
  const dialog = page.getByRole("dialog");
  await expect(dialog.locator(".model-pick")).toHaveText("Gemini 4 Neon");
  await page.evaluate(() => window.advanceCatalogue());
  await button(page, "开始评审").click();
  await expect(page.locator(".judge .markdown")).toHaveCount(1);
  expect((await saved(session)).chats[0].turns[0].judge.target.model).toBe("gemini-4-neon");
  await page.locator("article.judge").getByRole("button", { name: "接着做" }).click();
  // The handoff shows the last local list until the user refreshes.
  // Neither the refresh below nor later dispatch can rewrite prior turns.
  await expect(dialog.locator(".model-pick")).toHaveText("GPT-6.3 Astra");
  await dialog.locator(".model-pick").click();
  await dialog.getByRole("option", { name: "刷新列表" }).click();
  await expect(dialog.locator(".model-pick")).toHaveText("GPT-6.2 Sol");
  await page.getByLabel("下一步要求").fill("只参考这段");
  await page.evaluate(() => {
    const now = Date.now.bind(Date);
    window.changed = false;
    Date.now = () => now() + 181000;
  });
  await button(page, "开始新对话").click();
  await expect(button(page, "查看来源对话")).toBeVisible();
  expect((await saved(session)).chats[1].turns[0].replies[0].target.model).toBe("gpt-6.2-sol");
  expect(session.errors).toEqual([]);
});

async function holdFirstCatalogue(page) {
  await page.addInitScript(() => {
    let deliver;
    Object.defineProperty(window, "fewpeersReceive", {
      configurable: true,
      set: (handler) => {
        deliver = (packet) => {
          if (packet.result?.models && Array.isArray(packet.result.models) && !window.heldCatalogue) {
            window.heldCatalogue = () => handler(packet);
            return;
          }
          handler(packet);
        };
      },
      get: () => deliver,
    });
  });
}

test("submitting before a first model has been displayed waits for the lookup and still requires a fresh click", async ({
  page,
}, info) => {
  await holdFirstCatalogue(page);
  const session = await workbench(page, info);
  await page.waitForFunction(() => !!window.heldCatalogue);
  await ask(page, "看清型号再发送");
  await page.evaluate(() => window.heldCatalogue());
  await expect(button(page, "选择模型 1")).toHaveText("GPT-6.3 Astra");
  await expect(page.getByRole("alert")).toContainText("核对");
  expect(session.calls.filter((c) => c.method === "chat.send")).toHaveLength(0);
  await expect(page.getByLabel("输入问题")).toHaveValue("看清型号再发送");
  await button(page, "发送").click();
  await expect(button(page, "邀请评审")).toBeVisible();
  expect(session.calls.filter((c) => c.method === "chat.send")).toHaveLength(1);
  expect(session.errors).toEqual([]);
});

test("switching the real folder keeps the draft and invalidates the pending lookup and any late send", async ({
  page,
}, info) => {
  await holdFirstCatalogue(page);
  const folder = info.outputPath("新资料");
  await mkdir(folder, { recursive: true });
  const session = await workbench(page, info, { folder: await realpath(folder) });
  await page.waitForFunction(() => !!window.heldCatalogue);
  await ask(page, "仅限之前的目录");
  await button(page, "关联本地文件夹").click();
  await button(page, "选择文件夹").click();
  await button(page, "保存更改").click();
  await expect(button(page, "在访达中打开工作区")).toBeVisible();
  await page.evaluate(() => window.heldCatalogue());
  await expect(page.getByLabel("输入问题")).toBeEditable();
  await expect(page.getByLabel("输入问题")).toHaveValue("仅限之前的目录");
  await expect(button(page, "选择模型 1")).toHaveText("GPT-6.3 Astra");
  expect(session.calls.filter((c) => c.method === "chat.send")).toHaveLength(0);
  expect(session.calls.filter((c) => c.method === "models.list")).toHaveLength(2);
  await ask(page, "在这里重新开始");
  await expect(button(page, "邀请评审")).toBeVisible();
  expect((await saved(session)).chats).toHaveLength(1);
  expect(session.errors).toEqual([]);
});

for (const action of ["评审", "接力"]) {
  test(action + " keeps the draft and recipient after model and account settings", async ({ page }, info) => {
    const session = await workbench(page, info);
    await ask(page, "比较两个会场");
    await expect(button(page, "邀请评审")).toBeVisible();
    await button(page, action === "评审" ? "邀请评审" : "接着做").click();
    const field = page.getByLabel(action === "评审" ? "评审要求" : "下一步要求");
    await field.fill("特别留意场地大小");
    if (action === "接力") await page.locator("#transfer-context").fill("只传递这段经过编辑的内容");
    const panel = page.locator("dialog.chat-collab");
    const picker = panel.locator(".model-pick");
    await expect(picker).not.toHaveText(/获取模型|选择模型/);
    const model = await picker.innerText();
    await picker.click();
    await panel.getByRole("option", { name: "管理可见模型" }).click();
    const settings = page.getByRole("dialog", { name: "账号与模型" });
    await expect(settings.getByLabel("作用范围")).toBeVisible({ timeout: 1400 });
    await page.keyboard.press("Escape");
    await expect(field).toHaveValue("特别留意场地大小");
    await expect(picker).toHaveText(model);
    await panel.locator(".billing-pick").click();
    await panel.getByRole("option", { name: "管理账号" }).click();
    const account = page.getByRole("dialog", { name: "添加账号" });
    await expect(account.getByLabel("账号名称")).toBeFocused();
    await button(account, "取消").click();
    await expect(field).toHaveValue("特别留意场地大小");
    await expect(picker).toHaveText(model);
    if (action === "接力")
      await expect(page.locator("#transfer-context")).toHaveValue("只传递这段经过编辑的内容");
    expect(session.calls.filter((c) => c.method === "chat.send")).toHaveLength(1);
    expect(session.calls.filter((c) => c.method === "chat.review")).toHaveLength(0);
    expect(session.errors).toEqual([]);
  });
}

test("a searched folder opens its contents without the parent filter and restores the original caret", async ({
  page,
}, info) => {
  const dir = info.outputPath("资料库");
  await mkdir(join(dir, "合同"), { recursive: true });
  await writeFile(join(dir, "合同", "草案.md"), "只含报价");
  const session = await workbench(page, info, { folder: await realpath(dir) });
  await button(page, "关联本地文件夹").click();
  await button(page, "选择文件夹").click();
  await button(page, "保存更改").click();
  await expect(button(page, "在访达中打开工作区")).toBeVisible();
  const field = page.getByLabel("输入问题");
  await field.fill("请检查 @合同");
  await button(page, "合同").click();
  await expect(button(page, "草案.md")).toBeVisible({ timeout: 1100 });
  await field.press("Enter");
  await expect(field).toHaveValue("请检查 ");
  await expect(field).toBeFocused();
  await expect(page.locator(".composer")).toContainText("草案.md");
  expect(session.calls.filter((c) => c.method === "files.read")).toHaveLength(0);
  expect(session.calls.filter((c) => c.method === "files.reference")).toHaveLength(1);
  expect(session.calls.filter((c) => c.method === "chat.send")).toHaveLength(0);
  expect(session.errors).toEqual([]);
});

async function onlyCodex(page, offline = false) {
  await page.addInitScript((failOnce) => {
    const now = Date.now.bind(Date);
    window.switchModels = () => {
      window.otherModel = true;
      Date.now = () => now() + 181000;
    };
    let deliver;
    Object.defineProperty(window, "fewpeersReceive", {
      configurable: true,
      set: (handler) => {
        deliver = (packet) => {
          const connections = packet.result?.connections;
          if (connections)
            for (const [key, value] of Object.entries(connections))
              if (key !== "codex") value.available = false;
          const rows = packet.result?.models;
          if (Array.isArray(rows)) {
            if (failOnce) {
              failOnce = false;
              return handler({ id: packet.id, error: "模型暂时不可用" });
            }
            packet.result.models = [rows[window.otherModel ? 1 : 0]];
          }
          handler(packet);
        };
      },
      get: () => deliver,
    });
  }, offline);
}

test("FewPeers starts with the advertised subscription until the user prioritizes an API", async ({ page }, info) => {
  await onlyCodex(page);
  const session = await workbench(page, info);
  await button(page, "设置").click();
  await button(page, "账号").click();
  await button(page, "添加账号").click();
  await button(page.getByRole("dialog"), "DeepSeek").click();
  await page.getByLabel("账号名称").fill("备用");
  await page.getByLabel("API 密钥", { exact: true }).fill("only-test-api");
  await button(page, "保存账号").click();
  await expect(button(page, "管理 备用")).toBeVisible();
  const api = (await saved(session)).accounts[0].target;
  await button(page, "Agent").click();
  await button(page, "配置 Codex").click();
  for (const name of ["使用 ChatGPT 订阅", "使用 DeepSeek API · 备用"])
    await page.getByRole("checkbox", { name, exact: true }).uncheck();
  await button(page, "保存连接").click();
  await expect.poll(async () => (await saved(session)).agentLinks?.codex).toEqual([]);
  await button(page, "配置 FewPeers").click();
  const first = page.locator(".agent-option").filter({ has: page.locator(".agent-first") });
  await expect(first).toContainText("ChatGPT 订阅");
  await button(page, "设置").click();
  await button(page, "新对话").click();
  await expect(button(page, "选择回答平台 1")).toHaveText("FewPeers");
  await expect(button(page, "选择模型 1")).toHaveText("GPT-6.3 Astra");
  await ask(page, "使用当前订阅");
  await expect(button(page, "邀请评审")).toBeVisible();
  const original = (await saved(session)).chats[0].turns[0].replies[0].target;
  expect(original).toMatchObject({ executor: "fewpeers", route: "codex", loginID: expect.stringMatching(/^[a-f0-9]{32}$/) });
  await button(page, "设置").click();
  await button(page, "Agent").click();
  await button(page, "优先使用 DeepSeek API · 备用").click();
  await button(page, "保存连接").click();
  await expect.poll(async () => (await saved(session)).agentLinks.fewpeers).toEqual(["deepseek/" + api.accountID, "codex"]);
  await button(page, "设置").click();
  await expect(button(page, "选择模型 1")).toHaveText("GPT-6.3 Astra");
  await button(page, "新对话").click();
  await expect(button(page, "选择账号 1")).toHaveText("DeepSeek · 备用 · API");
  expect(session.requests).toEqual([]);
  expect(session.errors).toEqual([]);
});

for (const role of ["回答", "评审", "接手"]) {
  test("removing an extra " + role + " row never forgets the visible model", async ({ page }, info) => {
    await onlyCodex(page);
    const session = await workbench(page, info);
    const first = button(page, "选择模型 1");
    await expect(first).toHaveText("GPT-6.3 Astra");
    if (role !== "回答") {
      await ask(page, "检查这个草稿");
      await expect(button(page, "邀请评审")).toBeVisible();
      await button(page, role === "评审" ? "邀请评审" : "接着做").click();
      await expect(page.getByRole("dialog").locator(".model-pick")).toHaveText("GPT-6.3 Astra");
    }
    const view = role === "回答" ? page : page.getByRole("dialog");
    await button(view, role === "回答" ? "加一位" : role === "评审" ? "加评审" : "添加接手者").click();
    await button(view, "移除" + role + "者 2").click();
    await expect(view.locator(".model-pick")).toHaveText("GPT-6.3 Astra");
    await page.evaluate(() => window.switchModels());
    if (role === "回答") await ask(page, "请保留第一款模型");
    if (role === "评审") {
      await view.getByRole("checkbox").check();
      await button(view, "开始评审").click();
    }
    if (role === "接手") {
      await view.getByLabel("下一步要求").fill("写成摘要");
      await button(view, "开始新对话").click();
    }
    await expect(view.getByRole("alert")).toContainText("不可用", { timeout: 1300 });
    expect(session.calls.filter((c) => c.method === "chat.send")).toHaveLength(role === "回答" ? 0 : 1);
    expect(session.calls.filter((c) => c.method === "chat.review")).toHaveLength(0);
    expect(session.errors).toEqual([]);
  });
}

test("an undisplayed choice cannot authorize a recovered model lookup", async ({ page }, info) => {
  await onlyCodex(page, true);
  const session = await workbench(page, info);
  await expect(button(page, "选择模型 1")).toHaveText("选择模型");
  await page.evaluate(() => window.switchModels());
  await ask(page, "先确认型号再发送");
  await expect(page.getByRole("alert")).toContainText("模型", { timeout: 1300 });
  expect(session.calls.filter((c) => c.method === "chat.send")).toHaveLength(0);
  await button(page, "选择模型 1").click();
  await page.getByRole("option", { name: "刷新列表" }).click();
  await expect(button(page, "选择模型 1")).toHaveText("GPT-6.2 Sol");
  await button(page, "发送").click();
  await expect(button(page, "邀请评审")).toBeVisible();
  expect((await saved(session)).chats[0].turns[0].replies[0].target.model).toBe("gpt-6.2-sol");
  expect(session.errors).toEqual([]);
});

test("a saved API conversation compares the effective default, while retaining the original identity", async ({
  page,
}, info) => {
  const session = await workbench(page, info, { empty: true });
  await button(page, "设置").click();
  await button(page, "账号").click();
  await button(page, "添加账号").click();
  await button(page.getByRole("dialog"), "DeepSeek").click();
  await page.getByLabel("账号名称").fill("原始选择");
  await page.getByLabel("API 密钥", { exact: true }).fill("fixture-model-only");
  await button(page, "保存账号").click();
  await expect(button(page, "管理 原始选择")).toBeVisible();
  await button(page, "设置").click();
  await expect(button(page, "选择模型 1")).toHaveText("deepseek-flash");
  // Create the exact saved shape used before explicit reasoning levels.
  await page.evaluate(() => {
    const forward = window.desktopCall;
    window.desktopCall = (packet) => {
      if (packet.method === "chat.send") {
        delete packet.params.targets[0].effort;
        window.desktopCall = forward;
      }
      return forward(packet);
    };
  });
  await ask(page, "上一轮的选择");
  await expect(button(page, "邀请评审")).toBeVisible();
  await button(page, "加评审").click();
  await button(page, "选择模型 评审1").click();
  await page.getByRole("option", { name: "deepseek-flash", exact: true }).click();
  await ask(page, "延续原问题");
  await expect(page.getByRole("alert")).toContainText("相同的模型组合", { timeout: 1500 });
  expect(session.calls.filter((c) => c.method === "chat.send")).toHaveLength(1);
  await button(page, "移除评审者 1").click();
  await button(page, "发送").click();
  await expect(button(page, "邀请评审")).toHaveCount(2);
  const turns = (await saved(session)).chats[0].turns;
  expect(turns[0].replies[0].target.effort).toBeUndefined();
  expect(turns[1].replies[0].target).toEqual(turns[0].replies[0].target);
  expect(session.errors).toEqual([]);
});

test("appending a reviewer compares the effective original level without altering the original", async ({
  page,
}, info) => {
  const session = await workbench(page, info, { empty: true });
  await button(page, "设置").click();
  await button(page, "账号").click();
  await button(page, "添加账号").click();
  await button(page.getByRole("dialog"), "DeepSeek").click();
  await page.getByLabel("账号名称").fill("旧版评审");
  await page.getByLabel("API 密钥", { exact: true }).fill("fixture-model-only");
  await button(page, "保存账号").click();
  await expect(button(page, "管理 旧版评审")).toBeVisible();
  await button(page, "设置").click();
  await expect(button(page, "选择模型 1")).toHaveText("deepseek-flash");
  await button(page, "加评审").click();
  await expect(button(page, "选择模型 评审1")).toHaveText("deepseek-v4-pro");
  await page.evaluate(() => {
    const forward = window.desktopCall;
    window.desktopCall = (packet) => {
      if (packet.method === "chat.send") {
        delete packet.params.review.target.effort;
        window.desktopCall = forward;
      }
      return forward(packet);
    };
  });
  await ask(page, "先请一人评审");
  await button(page, "追加评审").click();
  const dialog = page.getByRole("dialog");
  await button(dialog, "选择模型 评审1").click();
  await page.getByRole("option", { name: "deepseek-v4-pro", exact: true }).click();
  await expect(button(dialog, "思考程度 评审1")).toContainText("高");
  await expect(dialog.getByRole("alert")).toContainText("已参加本轮评审", { timeout: 1500 });
  await expect(button(dialog, "开始评审")).toBeDisabled();
  expect(session.calls.filter((c) => c.method === "chat.review")).toHaveLength(0);
  await button(dialog, "思考程度 评审1").click();
  await page.getByRole("option", { name: "低", exact: true }).click();
  await button(dialog, "开始评审").click();
  await expect(dialog).toHaveCount(0);
  expect(session.calls.filter((c) => c.method === "chat.review")).toHaveLength(1);
  const turn = (await saved(session)).chats[0].turns[0];
  expect(turn.judge.target.effort).toBeUndefined();
  expect(turn.extraJudges[0].target.effort).toBe("low");
  expect(session.errors).toEqual([]);
});
