import { expect, test } from "@playwright/test";
import { workbench, ask } from "./support.mjs";
import { mkdir, realpath, readFile, writeFile } from "node:fs/promises";
import { join } from "node:path";

const button = (page, name) => page.getByRole("button", { name, exact: true });
const choose = (page, name) => page.getByRole("option", { name, exact: true }).click();
const state = async (session) => JSON.parse(await readFile(join(session.dir, "workspace.json"), "utf8"));
test("one responder, inline model, effort, fast and two independent reviews", async ({ page }, info) => {
  const session = await workbench(page, info);
  await expect(button(page, "加一位")).toBeVisible();
  await expect(page.locator(".participant")).toHaveCount(1);
  await expect(page.locator(".participant .platform-pick")).toHaveText("Codex");
  await expect(button(page, "选择模型 1")).toContainText("GPT-6.3 Astra");
  await button(page, "选择模型 1").click();
  await choose(page, "GPT-6.2 Sol");
  await button(page, "思考程度 1").click();
  await choose(page, "高");
  await button(page, "快速模式 1").click();
  await button(page, "加评审").click();
  await page.getByLabel("评审要求").fill("核对预算");
  await button(page, "加评审").click();
  await expect(page.locator(".participant")).toHaveCount(3);
  await expect(page.getByRole("dialog")).toHaveCount(0);
  await expect(button(page, "加评审")).toHaveCount(0);
  await ask(page, "规划本周活动");
  await expect(page.getByRole("article", { name: "评审意见" })).toHaveCount(2);
  await expect(page.locator("article.judge .markdown")).toHaveCount(2);
  const turn = (await state(session)).chats[0].turns[0];
  expect(turn.replies).toHaveLength(1);
  expect(turn.replies[0].target).toMatchObject({
    route: "codex",
    model: "gpt-6.2-sol",
    effort: "high",
    serviceTier: "priority",
  });
  expect(turn.extraJudges).toHaveLength(1);
  expect(turn.criteria).toBe("核对预算");
  expect(session.errors).toEqual([]);
});
test("three answers are explicit, review remains read-only and a fourth is opt-in", async ({ page }, info) => {
  const session = await workbench(page, info);
  await button(page, "加一位").click();
  await button(page, "加一位").click();
  await expect(button(page, "加一位")).toHaveCount(0);
  await expect(page.locator(".participant")).toHaveCount(3);
  await expect(page.locator(".permission-pick")).toContainText("只读");
  await button(page, "加评审").click();
  await button(page, "加评审").click();
  await ask(page, "三方讨论");
  await expect(page.getByRole("article", { name: "评审意见" })).toHaveCount(2);
  await expect(page.locator("article.judge .markdown")).toHaveCount(2);
  const turn = (await state(session)).chats[0].turns[0];
  expect(turn.permission).toBe("readonly");
  expect(turn.replies).toHaveLength(3);
  expect(
    new Set([...turn.replies, turn.judge, ...turn.extraJudges].map((r) => JSON.stringify(r.target))).size,
  ).toBe(5);
});
test("multiple directories, separate workspaces, @ reference, move task and archive", async ({
  page,
}, info) => {
  const paths = [];
  for (const label of ["主目录", "参考材料", "另一版"]) {
    const path = info.outputPath(label);
    await mkdir(path, { recursive: true });
    paths.push(await realpath(path));
  }
  await writeFile(join(paths[2], "安排.md"), "仅另一版的资料");
  const session = await workbench(page, info, { folders: paths.slice(0, 2), folder: paths[2] });
  await button(page, "更多新建选项").click();
  await button(page, "新建项目").click();
  await button(page, "选择文件夹").click();
  await page.getByLabel("项目名称").fill("春日活动");
  await button(page, "创建项目").click();
  await button(page, "更多新建选项").click();
  await button(page, "新建工作区").click();
  await button(page, "选择文件夹").click();
  await page.getByLabel("工作区名称").fill("排期调整");
  await button(page, "创建工作区").click();
  await expect(button(page, "切换工作区")).toContainText("排期调整");
  await page.getByLabel("输入问题").fill("@安排");
  await button(page, "安排.md").click();
  await expect(page.locator(".attachment")).toHaveCount(1);
  await button(page, "对话权限").click();
  await choose(page, "工作区读写 · 无需询问");
  await ask(page, "输出时间计划");
  await expect(page.locator("article.answer .markdown")).toHaveCount(1);
  const ws = await state(session);
  const project = ws.projects.at(-1);
  expect(project.related).toEqual([paths[1]]);
  expect(ws.chats[0].workspaceID).toBe(project.workspaces[0].id);
  expect(ws.chats[0].turns[0].files[0]).toMatchObject({
    text: "", path: join(paths[2], "安排.md"), kind: "file", stamp: expect.any(String)
  });
  expect(JSON.stringify(ws.chats)).not.toContain("仅另一版的资料");
  await button(page, "工作区").click();
  await expect(page.locator(".sidebar")).toContainText("排期调整");
  await page.locator(".open-chat", { hasText: "输出时间计划" }).hover();
  await button(page, "管理 输出时间计划").click();
  await button(page, "移动对话").click();
  await page.getByLabel("目标工作区").selectOption("");
  await button(page, "确认移动").click();
  await expect.poll(async () => (await state(session)).chats[0].workspaceID).toBeUndefined();
  await expect(button(page, "对话权限")).toHaveText("工作区读写 · 逐次询问", { timeout: 1300 });
  expect((await state(session)).chats[0].turns[0].permission).toBe("auto");
  await page.locator(".open-chat", { hasText: "输出时间计划" }).hover();
  await button(page, "管理 输出时间计划").click();
  await button(page, "归档对话").click();
  await expect.poll(async () => (await state(session)).chats[0].archived).toBe(true);
  expect(session.errors).toEqual([]);
});
test("settings split accounts from models, general limits and tool switches", async ({ page }, info) => {
  const session = await workbench(page, info);
  await button(page, "设置").click();
  await expect(page.getByRole("heading", { name: "设置" })).toBeVisible();
  for (const name of ["常用", "账号", "Agent", "模型", "技能与工具"]) await expect(button(page, name)).toBeVisible();
  await page.getByLabel("回答人数上限").selectOption("4");
  await expect.poll(async () => (await state(session)).preferences.answerLimit).toBe(4);
  await page.getByLabel("历史范围").selectOption("7");
  await expect.poll(async () => (await state(session)).preferences.historyDays).toBe(7);
  await button(page, "技能与工具").click();
  await expect(page.getByText(/全部已启用技能的正文/)).toBeVisible({ timeout: 1400 });
  await button(page, "添加工具").click();
  await page.getByLabel("工具名称").fill("测试服务");
  await page.getByLabel("服务地址").fill("https://tools.example.invalid/mcp");
  await button(page, "添加").click();
  await page.getByRole("switch", { name: "启用 测试服务" }).click();
  await expect.poll(async () => (await state(session)).extensions[0].enabled).toBe(true);
  await button(page, "新对话").click();
  await expect(page.locator(".participant")).toHaveCount(1);
  await button(page, "加一位").click();
  await button(page, "加一位").click();
  await button(page, "加一位").click();
  await expect(page.locator(".participant")).toHaveCount(4);
});

async function previewLocal(page) {
  const project = page.locator('[aria-label="切换项目"]');
  const current = await project.count() ? (await project.textContent()).trim() : "";
  await button(page, "找对话").click();
  const dialog = page.getByRole("dialog");
  if (current) await dialog.getByLabel("筛选项目").selectOption({ label: current });
  await expect(dialog.getByText("正在查找", { exact: true })).toHaveCount(0);
  const linked = dialog.getByRole("button", { name: "预览原会话 本机历史" });
  if (await linked.count()) await linked.click();
  else await dialog.getByRole("button", { name: /本机历史/ }).click();
  await expect(page.locator("dialog .native-preview")).toHaveText("预览内容", { timeout: 1700 });
}
test("moving an untouched native conversation keeps an editable local record without restoring an empty team", async ({
  page,
}, info) => {
  const session = await workbench(page, info);
  await button(page, "更多新建选项").click();
  await button(page, "新建项目").click();
  await page.getByLabel("项目名称").fill("来源项目");
  await button(page, "创建项目").click();
  await expect(button(page, "切换项目")).toHaveText("来源项目");
  await previewLocal(page);
  await button(page, "继续原会话").click();
  await expect(page.locator(".origin")).toContainText("原会话");
  const opened = (await state(session)).chats[0].id;
  await page.locator(".open-chat", { hasText: "本机历史" }).hover();
  await button(page, "管理 本机历史").click();
  await button(page, "移动对话").click();
  await page.getByLabel("目标项目").selectOption({ index: 0 });
  await button(page, "确认移动").click();
  await expect(page.locator(".origin")).toContainText("历史引用");
  await expect(button(page, "恢复原选择")).toHaveCount(0, { timeout: 900 });
  await expect(button(page, "选择模型 1")).toHaveText("GPT-6.3 Astra");
  await ask(page, "在新目录确认计划");
  await expect(page.locator("article.answer .markdown")).toHaveCount(1);
  const { chats } = await state(session);
  expect(chats).toHaveLength(1);
  expect(chats[0].id).toBe(opened);
  expect(chats[0].turns[0].replies[0].target.model).toBe("gpt-6.3-astra");
  expect(chats[0].turns[0].replies[0].nativeID).not.toBe("native-private");
  expect(chats[0].turns[0].context).toBeUndefined();
  expect(session.errors).toEqual([]);
});
test("manual discovery rechecks versions and group membership instead of jumping to an old local copy", async ({
  page,
}, info) => {
  const session = await workbench(page, info);
  await previewLocal(page);
  await button(page, "继续原会话").click();
  await expect(page.locator(".origin")).toContainText("原会话");
  await ask(page, "确认周末活动");
  await expect(page.getByText("周末手作集市")).toBeVisible();
  await previewLocal(page);
  await expect(button(page, "继续原会话")).toBeDisabled();
  await expect(page.getByRole("dialog")).toContainText("进度不同");
  await page.keyboard.press("Escape");
  await button(page, "邀请评审").click();
  await button(page, "开始评审").click();
  await expect(page.locator(".judge .markdown")).toHaveCount(1);
  await previewLocal(page);
  await expect(button(page, "继续原会话")).toBeDisabled();
  await expect(page.getByRole("dialog")).toContainText("多方回答或评审");
  await expect(page.getByRole("dialog").getByRole("button", { name: "引用到新对话" })).toBeEnabled();
  expect(session.calls.filter((c) => c.method === "history.open")).toHaveLength(1);
  expect(session.calls.filter((c) => c.method === "history.preview")).toHaveLength(3);
  expect(session.errors).toEqual([]);
});

test("legacy turns cannot inherit write access from the default for new conversations", async ({
  page,
}, info) => {
  const session = await workbench(page, info);
  await ask(page, "旧日程");
  await expect(button(page, "邀请评审")).toBeVisible();
  const before = await state(session);
  delete before.chats[0].turns[0].permission;
  before.preferences = { ...before.preferences, permission: "auto" };
  // Only the test bridge's next start should see a pre-permission legacy record.
  await writeFile(join(session.dir, "workspace.json"), JSON.stringify(before));
  await session.restart();
  await expect(button(page, "对话权限")).toHaveText("工作区读写 · 无需询问");
  await page.locator(".open-chat", { hasText: "旧日程" }).click();
  await expect(button(page, "对话权限")).toHaveText("只读", { timeout: 1300 });
  await ask(page, "查一下旧日程");
  await expect(page.locator("article.answer .markdown")).toHaveCount(2);
  expect((await state(session)).chats[0].turns[1].permission).toBe("readonly");
  expect(session.errors).toEqual([]);
});

test("paste a screenshot, send alone and preview both pictures after reopening", async ({ page }, info) => {
  const session = await workbench(page, info);
  await expect(button(page, "引用工作区文件")).toHaveCount(0);
  const input = page.getByLabel("输入问题");
  await input.evaluate(async el => {
    const canvas = document.createElement("canvas");
    canvas.width = 72;
    canvas.height = 56;
    const context = canvas.getContext("2d");
    context.fillStyle = "#6a91ff";
    context.fillRect(0, 0, 72, 56);
    context.fillStyle = "#fbfbff";
    context.fillRect(14, 14, 44, 28);
    const blob = await new Promise(resolve => canvas.toBlob(resolve));
    const data = new DataTransfer();
    data.items.add(new File([blob], "截图.png", { type: blob.type }));
    el.dispatchEvent(new ClipboardEvent("paste", { clipboardData: data, bubbles: true, cancelable: true }));
  });
  await expect(page.locator(".attachment img")).toBeVisible();
  await expect(button(page, "发送")).toBeEnabled();
  await button(page, "发送").click();
  await expect(page.locator(".user-message .photo img")).toBeVisible();
  await expect(page.locator(".answer .photo img")).toBeVisible();
  const turn = (await state(session)).chats[0].turns[0];
  expect(turn.files[0].image).toMatch(/^data:image\/png;base64,/);
  expect(turn.files[0].text).toBe("");
  expect(turn.prompt).not.toContain("base64");
  await session.restart();
  await page.locator(".open-chat", { hasText: turn.prompt }).click();
  await page.locator(".answer .photo").click();
  await expect(page.locator("dialog img")).toHaveJSProperty("naturalWidth", 72);
  await button(page, "添加到输入框").click();
  await expect(page.locator(".attachment img")).toBeVisible();
  expect(session.errors).toEqual([]);
  expect(session.requests).toEqual([]);
});

test("choose FewPeers subscription, bind a single provider, set visible models and disable without redirecting drafts", async ({page}, info) => {
  const session = await workbench(page, info);
  await button(page, "设置").click();
  await button(page, "账号").click();
  await expect(page.getByRole("heading", {name:"OpenAI"})).toBeVisible();
  await expect(page.getByRole("heading", {name:"Google"})).toBeVisible();
  await expect(page.getByText("codex@example.invalid", { exact: false })).toBeVisible();
  await expect(page.getByText(/剩余 73/).first()).toBeVisible();
  await expect(page.getByRole("heading", {name:"本机助手"})).toHaveCount(0);
  await button(page,"Agent").click();
  await expect(button(page,"配置 FewPeers")).toHaveAttribute("aria-pressed","true");
  await expect(page.getByRole("checkbox",{name:"使用 ChatGPT 订阅",exact:true})).toBeChecked();
  await page.getByRole("checkbox",{name:"使用 Google 账号",exact:true}).uncheck();
  await button(page,"保存连接").click();
  await expect.poll(async ()=>(await state(session)).agentLinks?.fewpeers).toEqual(["codex"]);
  await button(page,"配置 ChatGPT 订阅 的模型").click();
  await expect(page.getByLabel("平台",{exact:true})).toHaveValue("fewpeers");
  await expect(page.getByLabel("账号",{exact:true}).locator("option:checked")).toContainText("Codex");
  await button(page,"设 GPT-6.2 Sol 为默认").click();
  await page.getByLabel("设为新对话的默认连接").check();
  await button(page,"保存设置").click();
  await expect(page.getByText("新对话默认使用这个平台和账号。")).toBeVisible();
  await button(page,"设置").click();
  await expect(button(page,"选择回答平台 1")).toHaveText("FewPeers");
  await expect(button(page,"选择模型 1")).toContainText("GPT-6.2 Sol");
  await ask(page,"通过已选订阅工作");
  await expect(page.locator(".answer .markdown")).toHaveCount(1);
  const target = (await state(session)).chats[0].turns[0].replies[0].target;
  expect(target).toMatchObject({route:"codex", executor:"fewpeers",model:"gpt-6.2-sol"});
  await button(page,"新对话").click();
  await page.getByLabel("输入问题").fill("旧草稿");
  await button(page,"设置").click();
  await button(page,"Agent").click();
  await page.getByRole("checkbox",{name:"使用 ChatGPT 订阅",exact:true}).uncheck();
  await button(page,"保存连接").click();
  await expect.poll(async ()=>(await state(session)).agentLinks.fewpeers).toEqual([]);
  await button(page,"设置").click();
  await expect(page.getByLabel("输入问题")).toHaveValue("旧草稿");
  await expect(page.locator(".member-alert")).toContainText(/未关联/);
  expect(session.calls.filter(c=>c.method==="chat.send")).toHaveLength(1);
  await session.restart();
  await expect(button(page,"选择回答平台 1")).toHaveText("Codex");
  await button(page,"选择回答平台 1").click();
  await choose(page,"FewPeers");
  await expect(button(page,"配置 FewPeers")).toBeVisible();
  await button(page,"自动使用兼容账号").click();
  await expect.poll(async ()=>(await state(session)).agentLinks?.fewpeers).toBeUndefined();
  expect(session.errors).toEqual([]);
});

test("reject damaged clipboard and inline pictures without loading remote images", async ({page}, info) => {
  const session = await workbench(page, info);
  const input = page.getByLabel("输入问题");
  await input.fill("检查内联图片");
  await input.evaluate(el => {
    const data = new DataTransfer();
    data.items.add(new File([new Uint8Array([137,80,78,71,13,10,26,10])],"bad.png",{type:"image/png"}));
    el.dispatchEvent(new ClipboardEvent("paste", {clipboardData:data, bubbles:true, cancelable:true}));
  });
  await expect(page.getByText(/图片损坏或过大/)).toBeVisible({timeout:2000});
  await expect(page.locator(".attachment img")).toHaveCount(0);
  await expect(input).toHaveValue("检查内联图片");
  await button(page,"发送").click();
  const content = page.locator(".answer .markdown");
  await expect(content.getByText("〔图片已损坏〕")).toBeVisible();
  await expect(content.getByText("〔远程示意〕")).toBeVisible();
  await expect(content.locator("img")).toHaveCount(1);
  await expect(content.locator("img")).toHaveJSProperty("naturalWidth",1);
  await content.locator(".photo").click();
  await expect(page.locator("dialog img")).toHaveJSProperty("naturalWidth",1);
  await expect(page.locator("dialog img")).toHaveAttribute("alt", /图 1: A\/B/);
  await button(page,"添加到输入框").click();
  await expect(page.locator(".attachment img")).toBeVisible();
  await input.fill("再看这张图");
  await button(page,"发送").click();
  await expect(page.locator(".user-message .photo img")).toHaveJSProperty("naturalWidth",1);
  const [first, followup] = (await state(session)).chats[0].turns;
  expect(first.replies[0].target.model).toBeTruthy();
  expect(first.replies[0].modelUsed).toBe(first.replies[0].target.model);
  const repeated = followup.files[0];
  expect(repeated.name).toBe("图片.gif");
  expect(repeated.image).toMatch(/^data:image\/gif;base64,/);
  expect(session.errors).toEqual([]);
  expect(session.requests).toEqual([]);
});

test("one text-only client keeps a group image in the draft for answers and reviews", async ({page},info) => {
  const session=await workbench(page,info);
  const input=page.getByLabel("输入问题");
  for (const who of ["回答","评审"]) {
    await button(page,who==="回答"?"加一位":"加评审").click();
    await button(page,"选择"+who+"平台 "+(who==="回答"?2:1)).click();
    await choose(page,"Grok Build");
    await input.fill("看这张图");
    await input.evaluate(async el => {
      const blob=await new Promise(resolve=>document.createElement("canvas").toBlob(resolve));
      const data=new DataTransfer();
      data.items.add(new File([blob],"sample.png",{type:blob.type}));
      el.dispatchEvent(new ClipboardEvent("paste",{clipboardData:data,bubbles:true,cancelable:true}));
    });
    await expect(page.locator(".attachment img")).toBeVisible();
    await button(page,"发送").click();
    await expect(page.getByText(/不支持图片输入/)).toBeVisible({timeout:2500});
    await expect(input).toHaveValue("看这张图");
    await expect(page.locator(".attachment img")).toBeVisible();
    expect((await state(session)).chats?.length??0).toBe(0);
    if(who==="回答") await session.restart();
  }
  expect(session.errors).toEqual([]);
  expect(session.requests).toEqual([]);
});

for (const missing of ["login", "model", "both"]) test("reopening a verified legacy origin keeps the pending draft and pins its next question, missing " + missing, async ({page},info)=>{
  const session = await workbench(page,info);
  await previewLocal(page);
  await button(page,"继续原会话").click();
  await expect(page.locator(".origin")).toBeVisible();
  const prior=await state(session);
  const pin=prior.chats[0].origin.target.loginID;
  expect(pin).toMatch(/^[a-f0-9]{32}$/);
  expect(prior.chats[0].origin.target.model).toBe("gpt-6.2-sol");
  if (missing !== "model") delete prior.chats[0].origin.target.loginID;
  if (missing !== "login") prior.chats[0].origin.target.model = "";
  await writeFile(join(session.dir,"workspace.json"), JSON.stringify(prior));
  await session.restart();
  await page.locator(".open-chat",{hasText:"本机历史"}).click();
  await expect(page.locator(".origin")).toBeVisible();
  await button(page,"添加资料").click();
  await expect(button(page,"安排.txt")).toBeVisible();
  const input=page.getByLabel("输入问题");
  await input.fill("请根据原生历史复核");
  await previewLocal(page);
  await button(page,"继续原会话").click();
  await expect(page.locator("dialog")).toHaveCount(0);
  await expect(input).toHaveValue("请根据原生历史复核");
  await expect(button(page,"安排.txt")).toBeVisible();
  await button(page,"发送").click();
  await expect(page.getByText("已在原会话继续")).toBeVisible({timeout:2600});
  const saved=await state(session);
  expect(saved.chats).toHaveLength(1);
  expect(saved.chats[0].origin.target.loginID).toBe(pin);
  expect(saved.chats[0].origin.target.model).toBe("gpt-6.2-sol");
  expect(saved.chats[0].turns[0].replies[0].target.model).toBe("gpt-6.2-sol");
  expect(saved.chats[0].turns[0].replies[0].target.loginID).toBe(pin);
  expect(saved.chats[0].turns[0].files[0].name).toBe("安排.txt");
  expect(session.calls.filter(c=>c.method==="chat.send")).toHaveLength(1);
  expect(session.errors).toEqual([]);
});

test("a verified untouched origin can continue on the same login when only its named binding is enabled", async ({page}, info) => {
  const session = await workbench(page, info);
  await previewLocal(page);
  await button(page,"继续原会话").click();
  await expect(page.locator(".origin")).toBeVisible();
  const input = page.getByLabel("输入问题");
  await input.fill("沿用原生历史和同一个登录");
  const source = (await state(session)).chats[0];
  const pin = source.origin.target.loginID;
  expect(pin).toMatch(/^[a-f0-9]{32}$/);
  await button(page,"设置").click();
  await button(page,"账号").click();
  await button(page,"绑定 Codex 账号").click();
  await page.getByLabel("账号名称").fill("同一登录");
  await button(page,"检查本机登录").click();
  await button(page,"保存账号").click();
  await expect(page.getByRole("dialog")).toHaveCount(0);
  await button(page,"Agent").click();
  await button(page,"配置 Codex").click();
  await page.getByRole("checkbox",{name:"使用 ChatGPT 订阅",exact:true}).uncheck();
  await button(page,"保存连接").click();
  await expect.poll(async ()=>(await state(session)).agentLinks?.codex).toEqual(["codex/"+pin]);
  await button(page,"设置").click();
  await expect(input).toHaveValue("沿用原生历史和同一个登录");
  await previewLocal(page);
  await expect(page.getByRole("dialog")).toContainText("同一登录");
  await button(page,"继续原会话").click();
  await expect(page.getByRole("dialog")).toHaveCount(0);
  await expect(input).toHaveValue("沿用原生历史和同一个登录");
  await expect(button(page,"选择账号 1")).toContainText("同一登录");
  await button(page,"发送").click();
  await expect(page.getByText("已在原会话继续")).toBeVisible({timeout:2600});
  const saved = await state(session);
  expect(saved.chats).toHaveLength(1);
  expect(saved.chats[0].id).toBe(source.id);
  expect(saved.chats[0].origin.target.accountID).toBe(pin);
  expect(saved.chats[0].turns[0].replies[0].target.accountID).toBe(pin);
  expect(session.calls.filter(c=>c.method==="chat.send")).toHaveLength(1);
  expect(session.errors).toEqual([]);
});
