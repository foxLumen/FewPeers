// Standalone Chromium regression. The fixture supplies synthetic workspaces and records every bridge call.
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
      import { Board, CardDialog } from "./ui/board";
      import { ShellContext } from "./ui/shell";
      import "./ui/styles.css";

      const projects = [
        { id: "fair", name: "春日市集", workspaces: [
          { id: "design", name: "宣传物料" },
          { id: "prep", name: "活动筹备" },
          { id: "old", name: "去年物料", archived: true },
        ] },
        { id: "personal", name: "个人空间" },
        { id: "studio", name: "工作室" },
        { id: "archived", name: "归档项目", archived: true },
      ];
      const chats = [
        { id: "design-chat", projectID: "fair", workspaceID: "design", title: "摊位海报配色" },
        { id: "prep-chat", projectID: "fair", workspaceID: "prep", title: "采购与备货" },
        { id: "root-chat", projectID: "fair", title: "场地初步安排" },
        { id: "closed-chat", projectID: "personal", title: "上次读书会", archived: true },
        { id: "personal-chat", projectID: "personal", title: "这周读书会" },
      ];
      const date = new Date(2026, 11, 28, 10).getTime();
      const cards = [
        { id: "poster", projectID: "fair", workspaceID: "design", stage: "todo",
          title: "确认海报尺寸", detail: "和打印店核对", chatID: "design-chat", updated: date + 4 },
        { id: "reading", projectID: "personal", stage: "doing",
          title: "整理读书会笔记", detail: "", chatID: "closed-chat", updated: date + 3 },
        { id: "place", projectID: "fair", stage: "review",
          title: "预订室内场地", detail: "SUPPLIERNUMBER".repeat(80), updated: date + 2 },
        { id: "guide", projectID: "fair", workspaceID: "design", stage: "done",
          title: "校对上手指南", detail: "", updated: date + 1 },
        { id: "old", projectID: "fair", workspaceID: "old", stage: "todo",
          title: "归档工作区任务", detail: "", updated: date },
        { id: "archived", projectID: "archived", stage: "todo",
          title: "归档项目任务", detail: "", updated: date },
      ];
      window.calls = [];
      let nextID = 0;
      function Fixture() {
        const [items, setItems] = useState(cards);
        window.largeBoard = () => setItems(Array.from({ length: 804 }, (_, n) => ({
          id: "task-" + n, projectID: "fair", stage: ["todo", "doing", "review", "done"][n % 4],
          title: "事项 " + n, detail: n < 8 ? "首批核对" : "", hidden: n < 4, updated: date + n,
        })));
        const [panel, show] = useState();
        const [notice, toast] = useState("");
        window.openFromChat = () => show({
          type: "card", projectID: "fair", workspaceID: "design", chatID: "design-chat",
          title: "从海报对话添加", detail: "可接着处理的事项",
        });
        const shell = {
          snap: { workspace: { projects, chats, cards: items } },
          project: projects[0], workspaceID: "design", page: "board", show, toast,
          select: (...args) => window.calls.push(["select", ...args]),
          action: async (method, params) => {
            window.calls.push([method, params]);
            if (window.rejectNext) {
              window.rejectNext = false;
              throw new Error("测试：保存失败");
            }
            if (method === "card.move") {
              setItems(all => all.map(card => card.id === params.id ? { ...card, stage: params.stage } : card));
            } else if (method === "card.delete") {
              setItems(all => all.filter(card => card.id !== params.id));
            } else {
              const id = params.id ?? "new-" + ++nextID;
              setItems(all => [...all.filter(card => card.id !== id), {
                ...params, previous: undefined, id, updated: date + 20 + nextID,
              }]);
            }
          },
        };
        return <ShellContext.Provider value={shell}><Board />
          {panel && <CardDialog data={panel} close={() => show(undefined)} />}
          <output>{notice}</output>
        </ShellContext.Provider>;
      }
      createRoot(document.getElementById("root")).render(<Fixture />);
    `,
  },
  outfile: "board-fixture.js",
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
  const page = await browser.newPage({ viewport: { width: 1000, height: 680 }, locale: "zh-CN" });
  const errors = [];
  page.on("pageerror", (error) => errors.push(String(error)));
  await page.route("**/*", (route) => route.abort());
  await page.setContent('<div id="root" style="display:flex;flex-direction:column"></div>');
  for (const file of bundle.outputFiles) {
    if (file.path.endsWith(".css")) await page.addStyleTag({ content: file.text });
    else await page.addScriptTag({ content: file.text });
  }

  const button = (name, parent = page) => parent.getByRole("button", { name, exact: true });
  const select = (name, parent = page) => parent.getByRole("combobox", { name, exact: true });
  const columns = page.locator(".columns");
  const column = (stage) => columns.locator(".column." + stage);
  const stats = page.getByRole("group", { name: "任务统计" });
  const board = page.locator(".board");
  const dialog = page.getByRole("dialog");
  const calls = () => page.evaluate(() => window.calls);
  const lastCall = async () => (await calls()).at(-1);
  async function verifyFit() {
    expect(await board.evaluate((node) => node.scrollWidth <= node.clientWidth)).toBe(true);
    for (const entry of await page.locator(".task,.board-list tr").all()) {
      const fit = await entry.evaluate(node => [node.scrollWidth, node.clientWidth, node.textContent.slice(0,22)]);
      expect(fit[0], String(fit)).toBeLessThanOrEqual(fit[1]+1);
    }
  }

  await expect(select("项目筛选")).toHaveValue("");
  await expect(stats).toContainText(/共\s*4\s*项任务/);
  for (const stage of ["todo", "doing", "review", "done"]) {
    await expect(column(stage).locator(".task")).toHaveCount(1);
  }
  await expect(board).not.toContainText("归档工作区任务");
  await expect(board).not.toContainText("归档项目任务");
  for (const viewport of [{ width: 620, height: 550 }, { width: 1400, height: 960 }]) {
    await page.setViewportSize(viewport);
    if (process.env.FEWPEERS_EVIDENCE) await page.screenshot({path:"build/board-" + viewport.width + ".png"});
    await verifyFit();
  }
  await button("列表").click();
  await expect(button("列表")).toHaveAttribute("aria-pressed", "true");
  const rows = page.getByRole("table", { name: "任务列表" }).getByRole("row");
  await expect(rows).toHaveCount(5);
  await expect(rows.filter({ hasText: "确认海报尺寸" })).toContainText("春日市集");
  const archivedLink = rows.filter({ hasText: "整理读书会笔记" }).locator(".task-link");
  await expect(archivedLink).toContainText("已归档");
  await expect(archivedLink).not.toHaveRole("button");
  await page.setViewportSize({ width: 620, height: 550 });
  await verifyFit();
  await select("项目筛选").selectOption("fair");
  await expect(rows).toHaveCount(4);
  await expect(stats).toContainText(/共\s*3\s*项任务/);
  const lookup = page.getByRole("searchbox", { name: "搜索任务" });
  await lookup.fill("上次读书会");
  await expect(board).toContainText("没有匹配的任务");
  await lookup.fill("宣传物料");
  await expect(rows).toHaveCount(3);
  await expect(rows.nth(1)).toContainText("确认海报尺寸");
  await lookup.fill("");
  await select("项目筛选").selectOption("studio");
  await expect(board).toContainText("暂无任务");
  await select("项目筛选").selectOption("");
  await button("四列看板").click();

  const linked = column("todo").locator(".task", { hasText: "确认海报尺寸" });
  await linked.locator(".task-link").click();
  expect(await lastCall()).toEqual(["select", "fair", "design-chat"]);
  await page.evaluate(() => { window.rejectNext = true; });
  await linked.dragTo(column("doing"));
  await expect(page.getByText("测试：保存失败")).toBeVisible();
  await expect(linked).toBeVisible();
  await linked.dragTo(column("doing"));
  await expect(column("doing").locator(".task")).toHaveCount(2);
  expect(await lastCall()).toEqual(["card.move", { id: "poster", stage: "doing" }]);
  await expect(column("doing").locator(".task", { hasText: "确认海报尺寸" })).toContainText("春日市集");
  await column("doing").locator(".task", { hasText: "确认海报尺寸" }).locator(".open-task").click();
  await expect(button("保存更改", dialog)).toBeInViewport({ ratio: 1 });
  await expect(select("关联对话", dialog)).toBeInViewport({ ratio: 1 });
  await expect(dialog.getByText("春日市集", { exact: true })).toBeVisible();
  await expect(select("项目", dialog)).toHaveCount(0);
  await expect(select("工作区", dialog)).toHaveValue("design");
  await expect(select("关联对话", dialog)).toHaveValue("design-chat");
  await select("工作区", dialog).selectOption("prep");
  await expect(select("关联对话", dialog)).toHaveValue("");
  await expect(dialog.getByText(/保存后解除原关联/)).toBeVisible();
  await expect(select("关联对话", dialog).getByRole("option", { name: "场地初步安排" })).toHaveCount(0);
  await select("工作区", dialog).selectOption("design");
  await expect(select("关联对话", dialog)).toHaveValue("design-chat");
  await select("工作区", dialog).selectOption("prep");
  await select("关联对话", dialog).selectOption("prep-chat");
  await select("进度", dialog).selectOption("review");
  await button("保存更改", dialog).click();
  expect(await lastCall()).toEqual(["card.save", expect.objectContaining({
    id: "poster", projectID: "fair", workspaceID: "prep", chatID: "prep-chat", stage: "review",
  })]);
  const edited = column("review").locator(".task", { hasText: "确认海报尺寸" });
  await edited.locator(".open-task").click();
  await button("解除关联", dialog).click();
  await button("保存更改", dialog).click();
  expect(await lastCall()).toEqual(["card.save", expect.objectContaining({ id: "poster", chatID: "" })]);
  await button("开始对话", edited).click();
  expect(await lastCall()).toEqual(["select", "fair", undefined, "chat", "poster"]);
  await edited.locator(".open-task").click();
  await button("删除任务", dialog).click();
  await button("取消", dialog).click();
  await expect(page.getByLabel("任务标题")).toHaveValue("确认海报尺寸");
  await button("删除任务", dialog).click();
  await button("确认删除", dialog).click();
  expect(await lastCall()).toEqual(["card.delete", { id: "poster" }]);
  await expect(edited).toHaveCount(0);

  await column("doing").locator(".open-task").click();
  await expect(select("关联对话", dialog)).toHaveValue("closed-chat");
  await expect(select("关联对话", dialog).getByRole("option", { name: "上次读书会（已归档）" })).toHaveCount(1);
  await button("保存更改", dialog).click();
  expect(await lastCall()).toEqual(["card.save", expect.objectContaining({
    id: "reading", projectID: "personal", workspaceID: "", chatID: "closed-chat",
  })]);

  await select("项目筛选").selectOption("personal");
  const count = (await calls()).length;
  await column("todo").locator(".add-card").click();
  await expect(select("项目", dialog)).toHaveValue("personal");
  await expect(select("工作区", dialog)).toHaveValue("");
  await expect(select("关联对话", dialog).getByRole("option", { name: "上次读书会（已归档）" })).toHaveCount(0);
  await expect(button("创建任务", dialog)).toBeDisabled();
  await page.getByLabel("任务标题").fill("准备活动清单");
  await select("项目", dialog).selectOption("fair");
  await expect(select("工作区", dialog)).toHaveValue("");
  await expect(select("关联对话", dialog).getByRole("option", { name: "场地初步安排" })).toHaveCount(1);
  await button("创建任务", dialog).click();
  expect((await calls()).length).toBe(count + 1);
  expect(await lastCall()).toEqual(["card.save", expect.objectContaining({
    projectID: "fair", workspaceID: "", stage: "todo", title: "准备活动清单",
  })]);

  await page.evaluate(() => window.openFromChat());
  await expect(select("项目", dialog)).toHaveValue("fair");
  await expect(select("工作区", dialog)).toHaveValue("design");
  await expect(select("关联对话", dialog)).toHaveValue("design-chat");
  await button("创建任务", dialog).click();
  expect(await lastCall()).toEqual(["card.save", expect.objectContaining({
    projectID: "fair", workspaceID: "design", chatID: "design-chat", title: "从海报对话添加",
  })]);
  await select("项目筛选").selectOption("");
  await expect(column("todo").locator(".task")).toHaveCount(2);
  // Search and counts must cover more than the visible batch, including hidden items.
  await page.evaluate(() => window.largeBoard());
  await expect(stats).toContainText(/共\s*800\s*项任务/);
  for (const stage of ["todo", "doing", "review", "done"]) {
    await expect(column(stage).locator(".column-count")).toHaveText("200");
    await expect(column(stage).locator(".task")).toHaveCount(50);
  }
  await button("显示更多任务", column("todo")).click();
  await expect(column("todo").locator(".task")).toHaveCount(100);
  await expect(column("doing").locator(".task")).toHaveCount(50);
  await button("列表").click();
  await expect(rows).toHaveCount(101);
  await button("显示更多任务").click();
  await expect(rows).toHaveCount(201);
  await lookup.fill("首批核对");
  await expect(rows).toHaveCount(5);
  await expect(rows.filter({hasText:"事项 7"})).toHaveCount(1);
  await expect(button("已隐藏")).toContainText("4");
  await button("已隐藏").click();
  await expect(rows).toHaveCount(5);
  await expect(rows.filter({hasText:"事项 0"})).toHaveCount(1);
  await expect(button("显示更多任务")).toHaveCount(0);
  await button("已隐藏").click();
  await lookup.clear();
  await expect(rows).toHaveCount(101);
  expect(errors).toEqual([]);
  console.log("Board view passed");
} finally {
  await browser.close();
}
