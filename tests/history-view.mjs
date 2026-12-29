// Isolated renderer. All history, accounts and message bodies below are synthetic.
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
      import { Conversation } from "./ui/chat";
      import { SearchDialog } from "./ui/history";
      import { Sidebar } from "./ui/navigation";
      import { ShellContext } from "./ui/shell";
      import { usageRows } from "./ui/usage-math";
      import "./ui/styles.css";
      const target = { route: "codex", model: "fixture" };
      const project = { id: "p", name: "示例项目" };
      const messages = [
        { role: "user", content: "想看原问题" },
        { role: "assistant", content: "值得**保留这里**的细节" },
      ];
      const preview = "我\\n想看原问题\\n\\nCodex\\n值得**保留这里**的细节";
      const origin = { target, messages, preview, truncated: true };
      const sample = { id: "c", projectID: "p", title: "本地会话", origin, turns: [] };
      const turns = [{
        id: "t", at: Date.now(), prompt: "追问这个方案",
        replies: [{ id: "reply", target, text: "考虑**图书馆**场地", status: "done" }],
      }];
      window.calls = [];
      window.webkit = { messageHandlers: { fewpeers: { postMessage({ method, id }) {
        window.calls.push(method);
        if(method === "history.preview" && window.expired) {
          window.expired=false;
          return window.fewpeersReceive({id,error:"历史列表已更新，请重新选择"});
        }
        const result = method === "history.list" ? { limited: true, items: [{ title: "远处的花园", key: "garden", route: "codex" }] }
          : method === "history.preview" ? { ...origin, title: "远处的花园" }
          : { models: [{ id: "fixture", name: "示例模型" }] };
        window.fewpeersReceive({ id, result });
      } } } };
      function Fixture() {
        const [chat, change] = useState(sample);
        const [draft, update] = useState({ prompt: "已有草稿", targets: [target], files: [] });
        const [panel, show] = useState();
        const [notice, toast] = useState("");
        const close = () => show(undefined);
        window.changeChat = style => change(style === "continued" ? { ...sample, turns }
          : { ...sample, origin: { target, preview: "旧版摘录\\n\\n我\\n不能冒充用户" } });
        const referenced = {
          id: "moved", projectID: "p", title: "搬移后的记录", updated: 2, turns: [],
          reference: { title: "旧日安排", target: {route: "grok", model: "weekday"}, preview: "AI 回答",
            messages: [{role:"assistant",content:"可见的对话段落"}] },
        };
        const reviewed = {
          id: "verified", projectID: "p", title: "评审过的安排", updated: 3, turns: [{
            ...turns[0], judge: {id:"judged",target:{route:"pi",model:"sample/one"}, status:"done",text:"核过了"}
          }]
        };
        const snap = {
          connections: { codex: { available: true } },
          workspace: { projects: [project], chats: [chat, referenced, reviewed], cards: [], preferences: { discoveryDisabled: true } },
        };
        const shell = {
          snap, chat, draft, project, page: "chat", show, toast,
          setDraft: updates => update(prev => ({ ...prev, ...updates })),
          select: () => close(),
          action: async (method) => { window.calls.push(method); return { id: chat.id }; },
          submitQuestion: async () => { window.calls.push("chat.send"); },
        };
        window.files = draft.files;
        window.usage = usageRows([chat]);
        window.transfer = panel?.context;
        return <ShellContext.Provider value={shell}>
          <div className="desktop">
            <Sidebar collapsed={false} toggle={() => {}} />
            <main><Conversation chat={chat} /><output>{notice}</output></main>
          </div>
          {panel?.type === "search" && <SearchDialog selected={panel.selected} close={close}/>}
        </ShellContext.Provider>;
      }
      createRoot(document.getElementById("root")).render(<Fixture />);
    `,
  },
  platform: "browser",
  jsx: "automatic",
  bundle: true,
  write: false,
  outfile: "history-fixture.js",
  define: { "process.env.NODE_ENV": '"production"' },
});

const browser = await chromium.launch({
  channel: existsSync("/Applications/Google Chrome.app") ? "chrome" : undefined,
});
try {
  const page = await browser.newPage({ viewport: { width: 940, height: 700 }, locale: "zh-CN" });
  page.setDefaultTimeout(3500);
  const errors = [];
  page.on("pageerror", (e) => errors.push(e.message));
  await page.route("**/*", (route) => {
    errors.push("network access");
    return route.abort();
  });
  await page.setContent('<div id="root"></div>');
  for (const file of bundle.outputFiles) {
    if (file.path.endsWith(".css")) await page.addStyleTag({ content: file.text });
    else await page.addScriptTag({ content: file.text });
  }
  const button = (name, parent = page) => parent.getByRole("button", { name, exact: true });
  const files = () => page.evaluate(() => window.files);
  const quote = button("引用选中文字");
  const dialog = page.getByRole("dialog");
  const body = page.locator(".chat-body");
  const question = body.locator(".bubble").first();
  const answer = body.locator(".markdown").first();
  const select = async (locator) => {
    await locator.scrollIntoViewIfNeeded();
    await locator.evaluate((el) => {
      const range = document.createRange();
      range.selectNodeContents(el);
      const selection = window.getSelection();
      selection.removeAllRanges();
      selection.addRange(range);
    });
  };
  await expect(page.locator(".sidebar")).toBeVisible();
  await expect(question).toHaveText("想看原问题");
  await expect(answer.locator("strong")).toHaveText("保留这里");
  expect((await question.boundingBox()).x).toBeGreaterThan((await answer.boundingBox()).x + 50);
  await expect(body).toContainText("仅展示最近部分");
  expect(await page.evaluate(() => window.usage)).toHaveLength(0);
  await expect(quote).toHaveCount(0);

  // Select part of a native question using an actual pointer drag.
  const points = await question.evaluate((el) => {
    const range = document.createRange();
    range.setStart(el.firstChild, 2);
    range.setEnd(el.firstChild, 5);
    const box = range.getBoundingClientRect();
    return [box.left + 1, box.right - 1, box.y + box.height / 2];
  });
  await page.mouse.move(points[0], points[2]);
  await page.mouse.down();
  await page.mouse.move(points[1], points[2], { steps: 6 });
  await page.mouse.up();
  await quote.click();
  expect(await files()).toEqual([{ name: expect.stringMatching(/^引用/), text: "原问题" }]);
  await expect(page.getByLabel("输入问题")).toHaveValue("已有草稿");
  await page.getByRole("button", { name: /^移除 引用/ }).click();
  expect(await files()).toEqual([]);
  await select(answer.locator("strong"));
  await quote.click();
  expect((await files())[0].text).toBe("保留这里");

  await page.evaluate(() => window.changeChat("continued"));
  await expect(body.locator(".bubble")).toHaveCount(2);
  await expect(answer).toContainText("保留这里");
  await expect(body.locator(".markdown")).toHaveCount(2);
  expect(await page.evaluate(() => window.usage)).toHaveLength(1);
  await select(body.locator(".bubble").last());
  await quote.click();
  await select(body.locator(".markdown strong").last());
  await quote.click();
  expect((await files()).map((f) => f.text)).toEqual(["保留这里", "追问这个方案", "图书馆"]);
  await expect(page.getByLabel("输入问题")).toHaveValue("已有草稿");
  await select(body);
  await expect(quote).toHaveCount(0);
  await select(answer.locator("strong"));
  await expect(quote).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(quote).toHaveCount(0);
  await select(answer.locator("strong"));
  await expect(quote).toBeVisible();
  const scroll = page.locator(".chat-scroll");
  await scroll.dispatchEvent("scroll");
  await page.evaluate(() => new Promise(done => requestAnimationFrame(() => requestAnimationFrame(done))));
  await expect(quote).toBeVisible({timeout:1000});
  await scroll.evaluate(el => {
    el.style.height = "80px";
    el.style.flex = "0 0 80px";
    el.style.paddingBottom = "0";
    el.lastElementChild.style.marginBottom = "800px";
    el.scrollTop = el.scrollHeight;
  });
  await expect(quote).toHaveCount(0);
  await scroll.evaluate(el => {
    el.removeAttribute("style");
    el.lastElementChild.style.removeProperty("margin-bottom");
    el.scrollTop = 0;
  });
  await expect(quote).toBeVisible();
  await page.keyboard.press("Escape");
  expect(await files()).toHaveLength(3);

  await expect(button("本机历史", page.locator(".sidebar"))).toHaveCount(0);
  await button("找对话").click();
  await expect(dialog.getByPlaceholder("搜索所有项目中的对话")).toBeVisible();
  const search = dialog.getByPlaceholder("搜索所有项目中的对话");
  const list = dialog.locator(".list-entry");
  for (const word of ["Grok Build", "weekday", "可见的对话段落"]) {
    await search.fill(word);
    await expect(list).toHaveCount(1, { timeout: 1300 });
    await expect(list).toContainText("搬移后的记录");
    await expect(list.locator("small")).toContainText("Grok Build");
  }
  await search.fill("");
  const filter = dialog.getByLabel("筛选平台");
  await filter.selectOption("grok");
  await expect(list).toHaveCount(1);
  await expect(list).toContainText("搬移后的记录");
  await filter.selectOption("pi");
  await expect(list).toHaveCount(1);
  await expect(list).toContainText("评审过的安排");
  await filter.selectOption("");
  await search.fill("保留这里");
  await expect(dialog).toContainText("本地会话");
  await expect(button("其他应用", dialog)).toHaveCount(0);
  await search.fill("不存在的标题");
  await expect(dialog).toContainText("有 1 个来源只查到部分记录");
  await expect(dialog).toContainText("部分记录无法读取");
  await expect(dialog).toContainText("已查到的记录中没有匹配");
  await expect(dialog.locator(".search-coverage")).toContainText("示例项目 / 主工作区 · Codex · 1 条");
  await search.fill("花园");
  const lookups = () => page.evaluate(() => window.calls.filter(m=>m==="history.list").length);
  const count = await lookups();
  await page.evaluate(() => { window.expired = true; });
  await dialog.getByText("远处的花园").click();
  await expect(dialog).toContainText("历史列表已更新");
  await button("刷新此来源",dialog).click({timeout:1300});
  await expect(search).toHaveValue("花园");
  await expect.poll(lookups).toBe(count+1);
  await dialog.getByText("远处的花园").click();
  await expect(dialog.locator(".bubble")).toHaveText("想看原问题");
  await expect(dialog.locator(".markdown strong")).toHaveText("保留这里");
  await expect(button("继续原会话", dialog)).toBeEnabled();
  await expect(dialog).toContainText("原应用");
  await select(dialog.locator(".markdown strong"));
  await button("引用选段到新对话", dialog).click();
  expect(await page.evaluate(() => window.transfer)).toBe("保留这里");
  await page.evaluate(() => window.changeChat("old"));
  await expect(body).toContainText("不能冒充用户");
  await expect(body.locator(".bubble")).toHaveCount(0);
  await select(body.locator("pre"));
  await quote.click();
  expect((await files()).at(-1).text).toBe("旧版摘录\n\n我\n不能冒充用户");
  const calls = await page.evaluate(() => window.calls);
  expect(calls).not.toContain("history.open");
  expect(calls).not.toContain("chat.send");
  expect(errors).toEqual([]);
  console.log("History messages, local quotes and source selection passed");
} finally {
  await browser.close();
}
