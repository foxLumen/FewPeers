import { test, expect } from "@playwright/test";
import { mkdir, realpath, writeFile, readFile } from "node:fs/promises";
import { join } from "node:path";
import { ask, guideShot, workbench } from "./support.mjs";

const button = (page, name) => page.getByRole("button", { name, exact: true });
const state = async (session) => JSON.parse(await readFile(join(session.dir, "workspace.json"), "utf8"));

async function addProject(page, name) {
  await button(page, "更多新建选项").click();
  await button(page, "新建项目").click();
  await button(page, "选择文件夹").click();
  await page.getByLabel("项目名称").fill(name);
  await button(page, "创建项目").click();
  await expect(page.getByRole("dialog")).toHaveCount(0);
}

test("@ by partial name finds nested files and picks the intended duplicate", async ({ page }, info) => {
  const root = info.outputPath("材料");
  for (const path of ["甲", "乙"]) {
    await mkdir(join(root, "分组", path), { recursive: true });
    await writeFile(join(root, "分组", path, "计划书.md"), path);
  }
  const folder = await realpath(root);
  const session = await workbench(page, info, { folder });
  await addProject(page, "社区活动");
  const input = page.getByLabel("输入问题");
  await input.fill("@计划");
  await expect(page.locator(".fm-row")).toHaveCount(2);
  await page.locator(".fm-row").filter({ hasText: "分组/乙" }).click();
  await expect(page.locator(".attachment")).toHaveCount(1);
  await ask(page, "说明计划");
  await expect(page.locator("article.answer .markdown")).toHaveCount(1);
  expect((await state(session)).chats[0].turns[0].files[0].path).toBe(join(folder, "分组/乙/计划书.md"));
  expect(session.errors).toEqual([]);
});

test("a slow @ scan gives way to the last keyword without consuming more slots", async ({ page }, info) => {
  const root = info.outputPath("慢目录");
  await mkdir(root);
  await writeFile(join(root, "项目计划书.md"), "内容");
  const session = await workbench(page, info, { folder: await realpath(root) });
  await addProject(page, "计划");
  await page.evaluate(() => {
    const bridge = window.webkit.messageHandlers.fewpeers;
    const send = bridge.postMessage;
    window.scans = [];
    bridge.postMessage = (packet) => {
      if (packet.method === "files.list") {
        window.scans.push(packet.params.query);
        if (window.scans.length === 1) {
          window.finishScan = () => send(packet);
          return;
        }
      }
      return send(packet);
    };
  });
  const input = page.getByLabel("输入问题");
  await input.fill("@项");
  await expect.poll(() => page.evaluate(() => window.scans)).toEqual(["项"]);
  await input.fill("@项目");
  await page.waitForTimeout(200);
  await input.fill("@项目计划");
  await page.waitForTimeout(200);
  expect(await page.evaluate(() => window.scans)).toEqual(["项"]);
  await page.evaluate(() => window.finishScan());
  await expect(page.locator(".fm-row")).toHaveText(/项目计划书/);
  expect(await page.evaluate(() => window.scans)).toEqual(["项", "项目计划"]);
  expect(session.errors).toEqual([]);
});

const choose = (page, name) => page.getByRole("option", { name, exact: true }).click();

test("moving the new draft preserves the group, reviewers and prompt but releases scoped picks", async ({
  page,
}, info) => {
  for (const name of ["甲", "乙"]) await mkdir(info.outputPath(name), { recursive: true });
  const root = await realpath(info.outputPath("甲"));
  const workspace = await realpath(info.outputPath("乙"));
  await writeFile(join(root, "计划.md"), "原位置");
  const session = await workbench(page, info, { folders: [root], folder: workspace });
  await addProject(page, "筹备");
  await button(page, "更多新建选项").click();
  await button(page, "新建工作区").click();
  await button(page, "选择文件夹").click();
  await page.getByLabel("工作区名称").fill("活动");
  await button(page, "创建工作区").click();
  await button(page, "切换工作区").click();
  await choose(page, "主工作区");
  const input = page.getByLabel("输入问题");
  await input.fill("@计划");
  await button(page, "计划.md").click();
  await button(page, "添加资料").click();
  await expect(page.locator(".attachment")).toHaveCount(2);
  await input.fill("请一起核对活动方案");
  await button(page, "选择模型 1").click();
  await choose(page, "GPT-6.2 Sol");
  await button(page, "思考程度 1").click();
  await choose(page, "高");
  await button(page, "加一位").click();
  await button(page, "加评审").click();
  await page.getByLabel("评审要求").fill("是否遗漏环节");
  const labels = await page.locator(".participant .model-pick").allTextContents();
  await button(page, "切换工作区").click();
  await choose(page, "活动");
  await expect(input).toHaveValue("请一起核对活动方案");
  await expect(page.locator(".participant")).toHaveCount(3);
  await expect(page.locator(".attachment")).toHaveCount(1);
  await expect(page.locator(".attachment")).toContainText("安排.txt");
  await button(page, "切换项目").click();
  await choose(page, "我的空间");
  await expect(input).toHaveValue("请一起核对活动方案");
  await expect(page.getByLabel("评审要求")).toHaveValue("是否遗漏环节");
  await expect(button(page, "思考程度 1")).toContainText("高");
  await expect(button(page, "选择模型 1")).toHaveText("GPT-6.2 Sol");
  await expect(page.locator(".participant")).toHaveCount(3);
  expect(labels).toHaveLength(3);
  await expect(page.locator(".participant .model-pick")).toHaveText(labels);
  expect(session.calls.filter((c) => c.method === "chat.send")).toHaveLength(0);
  await button(page, "发送").click();
  await expect(page.locator("article.judge")).toHaveCount(1);
  const saved = await state(session);
  expect(saved.chats[0].projectID).toBe(saved.projects.find((p) => p.name === "我的空间").id);
  expect(saved.chats[0].turns[0]).toMatchObject({
    criteria: "是否遗漏环节",
    prompt: "请一起核对活动方案",
    files: [{ name: "安排.txt" }],
  });
  expect(saved.chats[0].turns[0].replies[0].target).toMatchObject({ model: "gpt-6.2-sol", effort: "high" });
  expect(session.errors).toEqual([]);
});

test("new workspace follows project root and offers only registered Git checkouts", async ({ page }, info) => {
  const root = info.outputPath("展览");
  await mkdir(root, { recursive: true });
  const folder = await realpath(root);
  const session = await workbench(page, info, { folders: [folder], folder: folder + "/排期" });
  await addProject(page, "展览");
  await page.evaluate((root) => {
    const bridge = window.webkit.messageHandlers.fewpeers,
      send = bridge.postMessage;
    bridge.postMessage = (packet) => {
      if (packet.method === "native.worktrees") {
        const rows =
          packet.params.folder === root
            ? [
                { path: root, branch: "main" },
                { path: root + "/排期", branch: "draft" },
              ]
            : [];
        window.fewpeersReceive({ id: packet.id, result: { items: rows } });
        return;
      }
      if (packet.method === "native.folder") window.picker = packet.params;
      return send(packet);
    };
  }, folder);
  await button(page, "更多新建选项").click();
  await button(page, "新建工作区").click();
  const owner = page.getByLabel("所属项目");
  await expect(page.getByLabel("项目位置")).toHaveAttribute("title", folder);
  await expect(page.getByText("Git · main")).toBeVisible();
  await owner.selectOption({ label: "我的空间" });
  await expect(page.getByLabel("项目位置")).not.toHaveAttribute("title", folder);
  await expect(page.getByText("Git · main")).toHaveCount(0);
  await owner.selectOption({ label: "展览" });
  await page.getByRole("button", { name: /draft.*排期/ }).click();
  expect(await page.evaluate(() => window.picker)).toEqual({ folder, worktree: folder + "/排期" });
  await expect(page.getByLabel("工作区名称")).toHaveValue("draft");
  expect(session.errors).toEqual([]);
});

test("choosing a new project inside the draft moves the selected model without sending", async ({
  page,
}, info) => {
  const session = await workbench(page, info);
  await button(page, "选择模型 1").click();
  await choose(page, "GPT-6.2 Sol");
  await button(page, "加评审").click();
  await page.getByLabel("评审要求").fill("保留原来的选择");
  await page.getByLabel("输入问题").fill("稍后发送");
  await button(page, "切换项目").click();
  await choose(page, "新建项目");
  await page.getByLabel("项目名称").fill("新建项目草稿");
  await button(page, "创建项目").click();
  await expect(button(page, "切换项目")).toHaveText("新建项目草稿");
  await expect(page.getByLabel("输入问题")).toHaveValue("稍后发送");
  await expect(button(page, "选择模型 1")).toHaveText("GPT-6.2 Sol");
  await expect(page.getByLabel("评审要求")).toHaveValue("保留原来的选择");
  expect(session.calls.filter((c) => c.method === "chat.send")).toHaveLength(0);
});

test("one search spans projects, platforms and dates, then continues under the result's workspace", async ({
  page,
}, info) => {
  const root = info.outputPath("出品");
  await mkdir(root, { recursive: true });
  await mkdir(join(root, "图文"));
  const folder = await realpath(root);
  const session = await workbench(page, info, { folders: [folder], folder: join(folder, "图文") });
  await addProject(page, "出品");
  await button(page, "更多新建选项").click();
  await button(page, "新建工作区").click();
  await button(page, "选择文件夹").click();
  await button(page, "创建工作区").click();
  await expect(button(page, "切换工作区")).toHaveText("图文");
  await button(page, "切换项目").click();
  await choose(page, "我的空间");
  await ask(page, "工作台本地搜索");
  await expect(button(page, "邀请评审")).toBeVisible();
  await button(page, "找对话").click();
  const dialog = page.getByRole("dialog");
  await expect(button(dialog, "其他应用")).toHaveCount(0);
  const projects = dialog.getByLabel("筛选项目");
  const platform = dialog.getByLabel("筛选平台");
  const time = dialog.getByLabel("查找时段");
  for (const control of [projects, platform, time]) await expect(control).toHaveValue("");
  const hits = dialog.locator(".list-entry");
  await expect(hits).toHaveCount(4);
  if (process.env.FEWPEERS_EVIDENCE) await guideShot(page, "build/search.png");
  await projects.selectOption({ label: "出品" });
  await expect(hits).toHaveCount(2);
  await platform.selectOption({ label: "FewPeers" });
  await expect(hits).toHaveCount(0);
  await platform.selectOption({ label: "Codex" });
  await time.selectOption({ label: "自定义" });
  await dialog.getByLabel("结束日期").fill("2000-06-01");
  await expect(hits).toHaveCount(0);
  await time.selectOption({ label: "最近 7 天" });
  await dialog.getByRole("searchbox").fill("本机历史");
  await expect(hits).toHaveCount(2);
  expect(session.calls.filter((c) => c.method === "history.preview")).toHaveLength(0);
  await hits.filter({ hasText: "出品 / 图文" }).getByRole("button").click();
  await expect(dialog.locator(".native-preview")).toHaveText("预览内容");
  await button(dialog, "返回列表").click();
  await expect(projects.locator("option:checked")).toHaveText("出品");
  await expect(dialog.getByRole("searchbox")).toHaveValue("本机历史");
  await hits.filter({ hasText: "出品 / 图文" }).getByRole("button").click();
  await button(dialog, "继续原会话").click();
  await expect(page.locator(".origin")).toContainText("原会话");
  const data = await state(session);
  const project = data.projects.find((row) => row.name === "出品");
  const imported = data.chats.find((c) => c.origin);
  expect(imported).toMatchObject({ projectID: project.id, workspaceID: project.workspaces[0].id });
  expect(session.calls.filter((c) => c.method === "history.open")).toHaveLength(1);
  expect(session.errors).toEqual([]);
});

test("task search, hiding, restoring and confirmed deletion preserve the source chat", async ({
  page,
}, info) => {
  const session = await workbench(page, info);
  await ask(page, "场地查验");
  await button(page, "加入看板").click();
  await page.getByLabel("任务标题").fill("确认天气");
  await page.getByLabel("任务说明").fill("准备 Plan B");
  await page.getByLabel("进度").selectOption("review");
  await button(page, "创建任务").click();
  await button(page, "看板").click();
  const search = page.getByRole("searchbox", { name: "搜索任务" });
  await search.fill("plan b");
  await expect(page.locator(".review .task")).toHaveCount(1);
  await search.fill("场地查验");
  await expect(page.locator(".review .task")).toHaveCount(1);
  await search.fill("无此任务");
  await expect(page.locator(".task")).toHaveCount(0);
  await search.fill("天气");
  const manage = button(page, "管理任务 确认天气");
  await manage.click();
  if (process.env.FEWPEERS_EVIDENCE) {
    await expect(page.locator(".toast")).toHaveCount(0);
    await guideShot(page, "build/board.png");
  }
  await button(page, "隐藏任务").click();
  await expect(page.locator(".task")).toHaveCount(0);
  await session.restart();
  await button(page, "看板").click();
  await expect(page.locator(".task")).toHaveCount(0);
  await button(page, "已隐藏").click();
  await expect(page.locator(".review .task")).toHaveCount(1);
  await button(page, "列表").click();
  await manage.click();
  await button(page, "恢复任务").click();
  await expect(manage).toHaveCount(0);
  await button(page, "已隐藏").click();
  await expect(page.locator(".board-list .task-status")).toContainText("待确认");
  await manage.click();
  await button(page, "删除任务").click();
  await button(page, "取消").click();
  await expect(manage).toBeVisible();
  await manage.click();
  await button(page, "删除任务").click();
  await button(page, "确认删除").click();
  await expect(manage).toHaveCount(0);
  expect((await state(session)).cards).toHaveLength(0);
  expect((await state(session)).chats).toHaveLength(1);
  expect(session.calls.filter((row) => row.method === "card.delete")).toHaveLength(1);
  expect(session.errors).toEqual([]);
});
