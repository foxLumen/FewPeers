import { test, expect } from "@playwright/test";
import { workbench, ask, chooseParallel } from "./support.mjs";

test("a project keeps its question, task and history after relaunch", async ({ page }, info) => {
  const app = await workbench(page, info);
  await page.getByRole("button", { name: "更多新建选项" }).click();
  await page.getByRole("button", { name: "新建项目" }).click();
  await page.getByLabel("项目名称").fill("春天的展览");
  await page.getByRole("button", { name: "创建项目" }).click();
  await expect(page.getByRole("button", { name: "切换项目" })).toHaveText("春天的展览");
  await ask(page, "写一份邀请函");
  await expect(page.getByText("来自测试助手的邀请函")).toBeVisible();
  await page.getByRole("button", { name: "加入看板" }).click();
  await page.getByRole("button", { name: "创建任务" }).click();
  await page.getByRole("button", { name: "看板", exact: true }).click();
  await expect(page.locator(".task .open-task")).toContainText("写一份邀请函");
  await app.restart();
  await page.getByRole("button", { name: "找对话" }).click();
  await page.getByPlaceholder("搜索所有项目中的对话").fill("邀请函");
  await page.getByRole("dialog").getByText("写一份邀请函").first().click();
  await expect(page.getByText("来自测试助手的邀请函")).toBeVisible();
});

test("parallel answers, independent review and editable handoff", async ({ page }, info) => {
  await workbench(page, info);
  await chooseParallel(page);
  await ask(page, "比较两份活动提案");
  await page.getByRole("button", { name: "邀请评审" }).click();
  await page.getByLabel("评审要求").fill("核对预算");
  await page.getByRole("button", { name: "开始评审" }).click();
  await expect(page.getByText("评审已核对预算")).toBeVisible();
  await page.getByRole("button", { name: "接着做" }).first().click();
  await page.getByLabel("交接内容").fill("只保留这句");
  await page.getByLabel("下一步要求").fill("接着写");
  await page.getByRole("button", { name: "开始新对话" }).click();
  await expect(page.getByText("交接资料正确")).toBeVisible();
  await page.getByRole("button", { name: "查看来源对话" }).click();
  await expect(page.getByText("评审已核对预算")).toBeVisible();
});

test("a task prepares a separate editable draft, linking it only on send", async ({ page }, info) => {
  await page.setViewportSize({ width: 960, height: 680 });
  const app = await workbench(page, info);
  const button = (name) => page.getByRole("button", { name, exact: true });
  const draft = page.getByLabel("输入问题");
  await draft.fill("与任务无关的普通草稿");
  await button("看板").click();
  await button("新建任务").click();
  await page.getByLabel("任务标题").fill("起草邀请函");
  await page.getByLabel("任务说明").fill("内部讨论资料，发送前删掉。");
  await button("创建任务").click();
  await button("开始对话").click();
  await expect(draft).toHaveValue("起草邀请函\n\n内部讨论资料，发送前删掉。");
  await draft.fill("只写邀请函");
  await button("新对话").click();
  await expect(draft).toHaveValue("与任务无关的普通草稿");
  await button("看板").click();
  await button("开始对话").click();
  await expect(draft).toHaveValue("只写邀请函");
  expect(app.calls.filter((c) => c.method === "chat.send")).toHaveLength(0);
  await button("发送").click();
  await expect(page.getByText("来自测试助手的邀请函")).toBeVisible();
  await expect(page.locator("main")).not.toContainText("内部讨论资料");
  await app.restart();
  await button("看板").click();
  await expect(page.locator(".todo .open-task")).toContainText("内部讨论资料");
  await page.locator(".task-link").filter({ hasText: "只写邀请函" }).click();
  await expect(page.getByText("来自测试助手的邀请函")).toBeVisible();
  expect(app.calls.filter((c) => c.method === "chat.send")).toHaveLength(1);
});

test("a preselected judge is opt-in, waits for both and runs only on that question", async ({ page }, info) => {
  await page.setViewportSize({ width: 960, height: 680 });
  const app = await workbench(page, info);
  const button = (name) => page.getByRole("button", { name, exact: true });
  await chooseParallel(page);
  await button("加评审").click();
  await page.getByLabel("评审要求").fill("核对预算");
  await expect(page.locator(".pre-review")).toContainText("Pi");
  await expect(page.locator(".pre-review")).toContainText("按 Pi 设置");
  expect(app.calls.filter((c) => c.method.startsWith("chat."))).toHaveLength(0);
  await ask(page, "我希望比较两个活动方案");
  await expect(page.getByText("评审已核对预算")).toBeVisible();
  await ask(page, "继续补充场地安排");
  await expect(button("邀请评审")).toBeVisible();
  await expect(page.getByText("评审已核对预算")).toHaveCount(1);
  await app.restart();
  await page.locator(".open-chat").first().click();
  await expect(page.getByText("评审已核对预算")).toHaveCount(1);
  expect(app.errors).toEqual([]);
});

test("changing the team clears an invitation, failed candidates need a manual review", async ({
  page,
}, info) => {
  const app = await workbench(page, info);
  const button = (name) => page.getByRole("button", { name, exact: true });
  await chooseParallel(page);
  await button("加评审").click();
  await expect(page.locator(".pre-review")).toBeVisible();
  await button("加一位").click();
  await expect(button("选择回答平台 3")).toContainText("Pi");
  await expect(page.locator(".pre-review")).toHaveCount(0);
  await button("加评审").click();
  await ask(page, "部分失败后检查邀请");
  await expect(page.getByText(/2 \/ 3 份回答已完成/)).toBeVisible();
  await expect(page.getByText(/尚未评审/)).toBeVisible();
  await expect(page.getByLabel("评审意见")).toHaveCount(0);
  await button("邀请评审").click();
  await expect(page.locator(".summary-box summary")).toHaveCount(2);
  await button("开始评审").click();
  await expect(page.getByLabel("评审意见")).toContainText("评审建议");
  await expect(button("重试")).toHaveCount(0);
  expect(app.errors).toEqual([]);
});
