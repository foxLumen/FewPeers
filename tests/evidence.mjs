import { expect, test } from "@playwright/test";
import { mkdir, writeFile } from "node:fs/promises";
import { Grants } from "../electron/policy.ts";
import { workbench, ask, chooseParallel, guideShot } from "./support.mjs";

// Uses only the test helper and synthetic material. Screenshots belong to the
// test output directory, not the user's desktop or the installed application.
test("activity planning, editable fork, selected handoff and board", async ({ page }, info) => {
  const notes = info.outputPath("安排.txt");
  const folder = info.outputPath("场地资料");
  await mkdir(folder, { recursive: true });
  await writeFile(notes, "总预算三千元，容纳三十位参与者。");
  const grants = new Grants();
  const files = await Promise.all([notes,folder].map(path => grants.selectAttachment(path)));
  // workbench uses a direct pipe. Mirror the host's removal of transient grants.
  const app = await workbench(page, info, { files: files.map(({grant, ...file}) => file) });
  const button = (name) => page.getByRole("button", { name, exact: true });
  const capture = async (name) => {
    if (await button("关闭提示").isVisible()) await button("关闭提示").click();
    await page.mouse.move(2, 2);
    await guideShot(page, info.outputPath(name + ".png"));
  };
  await expect(button("体验协作示例")).toBeVisible();
  await capture("home");
  await button("更多新建选项").click();
  await button("新建项目").click();
  await page.getByLabel("项目名称").fill("社区手作日");
  await button("创建项目").click();
  await expect(button("切换项目")).toHaveText("社区手作日");
  await chooseParallel(page);
  await button("添加资料").click();
  await expect(page.getByText("安排.txt")).toBeVisible();
  await expect(page.getByText("场地资料")).toBeVisible();
  await expect(page.getByText(/总预算三千元/)).toHaveCount(0);
  const question = "为 30 人设计一场周末手作活动，预算 3,000 元。请列出各项开支。";
  await page.getByLabel("输入问题").fill(question);
  await button("加评审").click();
  await page.getByLabel("评审要求").fill("复算开支，比较场地和天气风险，给出一份可执行的建议。");
  await expect(page.locator(".pre-review")).toHaveCount(1);
  await capture("ask");
  await button("移除评审者 1").click();
  await ask(page, question);
  await expect(button("邀请评审")).toBeVisible();
  await expect(page.getByText("周末手作集市")).toBeVisible();
  await expect(page.getByText("共享工作坊")).toBeVisible();
  await capture("answers");
  await button("邀请评审").click();
  await page.getByLabel("评审要求").fill("复算开支，比较场地和天气风险，给出一份可执行的建议。");
  await button("开始评审").click();
  const judge = page.getByLabel("评审意见");
  await expect(judge.getByRole("button", { name: "接着做" })).toBeVisible();
  await expect(judge).toContainText("300 元应急费用");
  await capture("review");

  // Opening and editing a fork does not automatically share its contents.
  await judge.getByRole("button", { name: "从这里分叉" }).click();
  const transfer = page.getByLabel("交接内容");
  await expect(transfer).toHaveValue(/300 元应急费用/);
  await expect(transfer).not.toHaveValue(/安排.txt|周末手作集市/);
  await button("带上此前完整对话").click();
  const whole = await transfer.inputValue();
  for (const text of [question, "安排.txt", "周末手作集市", "共享工作坊", "300 元应急费用"]) {
    expect(whole).toContain(text);
  }
  expect(whole).not.toContain("private-test");
  await transfer.fill("只保留已编辑的部分");
  await button("只用所选问答").click();
  await expect(transfer).toHaveValue("只保留已编辑的部分");
  await button("确认替换已编辑的内容").click();
  await expect(transfer).not.toHaveValue(/安排.txt|周末手作集市/);
  await button("取消").click();
  expect(app.calls.filter((c) => c.method === "chat.send")).toHaveLength(1);

  await judge.getByRole("button", { name: "接着做" }).click();
  await expect(transfer).toHaveValue(/300 元应急费用/);
  await expect(transfer).not.toHaveValue(/安排.txt|周末手作集市/);
  await page.getByLabel("下一步要求").fill("根据这个方案，起草一封志愿者邀请函。");
  await capture("handoff");
  await button("开始新对话").click();
  await expect(button("查看来源对话")).toBeVisible();
  await expect(page.getByText("来自测试助手的邀请函")).toBeVisible();
  await button("加入看板").click();

  const saveCard = async (title, detail, stage) => {
    await page.getByLabel("任务标题").fill(title);
    await page.getByLabel("任务说明").fill(detail);
    await page.getByRole("combobox", { name: "进度", exact: true }).selectOption(stage);
    await button("创建任务").click();
    await expect(page.getByRole("dialog")).toHaveCount(0);
  };
  await saveCard("邀请志愿者", "确认周六上午到场人数，附上活动分工。", "doing");
  await button("看板").click();
  for (const [title, detail, stage] of [
    ["准备材料包", "按 30 人准备，另留两份备用。", "todo"],
    ["核对场地", "向图书馆确认桌椅和开放时间。", "review"],
    ["确认活动预算", "总额 3,000 元，保留 300 元备用。", "done"],
  ]) {
    await button("新建任务").click();
    await saveCard(title, detail, stage);
  }
  await expect(page.locator(".task")).toHaveCount(4);
  await page.setViewportSize({ width: 960, height: 680 });
  for (const task of await page.locator(".task").all()) await expect(task).toBeInViewport({ ratio: 0.95 });
  await capture("board");
  await app.restart();
  await expect(button("切换项目")).toHaveText("社区手作日");
  await expect(page.getByLabel("输入问题")).toHaveValue("");
  await expect(page.locator(".round")).toHaveCount(0);
  await button("看板").click();
  await expect(page.locator(".task")).toHaveCount(4);
  await page.locator(".doing .task-link").click();
  await button("查看来源对话").click();
  await expect(judge).toContainText("300 元应急费用");
  await expect(page.locator(".open-chat")).toHaveCount(2);
  expect(app.calls.filter((c) => c.method === "chat.send")).toHaveLength(2);
  expect(app.calls.filter((c) => c.method === "chat.review")).toHaveLength(1);
  expect(app.requests).toEqual([]);
  expect(app.errors).toEqual([]);
});
