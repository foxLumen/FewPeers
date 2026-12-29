// Run the actual compiled shell, native file helper and SQLite store.
// User-controlled panels and the model transport are test doubles.
// None of the switches below are compiled into the installed executable.
import { _electron as electron, expect } from "@playwright/test";
import { cp, mkdir, mkdtemp, rm, realpath, writeFile, readFile, stat } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import assert from "node:assert/strict";
import { textPDF } from "./workspace-pdf.mjs";
const root = await realpath(await mkdtemp(join(tmpdir(), "fp-shell-check-")));
const sample = join(root, "周末计划");
const outside = join(root,"独立目录");
const output = resolve("build");
const appDir = join(root, "electron");
const env = { ...process.env, HOME: root, CFFIXED_USER_HOME: root };
delete env.ELECTRON_RUN_AS_NODE;
const errors = [];
let client, win;
const button = (name) => win.getByRole("button", { name, exact: true });
const option = (name) => win.getByRole("option", { name, exact: true });
async function launch() {
  client = await electron.launch({ args: [appDir], env, timeout: 15000 });
  win = await client.firstWindow();
  win.setDefaultTimeout(4800);
  win.on("pageerror", (err) => errors.push(err.message));
  win.on("request", (req) => {
    if (/^https?:/.test(req.url())) errors.push("renderer attempted to make a network request");
  });
  await expect(win.locator(".desktop")).toBeVisible({ timeout: 12000 });
  assert.equal(win.url(), "fewpeers://desktop/index.html");
  assert.equal(await client.evaluate(({ app }) => app.isPackaged), false);
  await client.evaluate(({ dialog, shell }, folder) => {
    globalThis.record = { confirmations: 0, openings: [], reveals: [] };
    dialog.showOpenDialog = async (_win, opts) => {
      if (!opts.properties.includes("openFile")) return {canceled:false,filePaths:[folder]};
      globalThis.selection = opts;
      return { canceled: false, filePaths: globalThis.paths ?? [folder + "/项目说明.txt"] };
    };
    dialog.showSaveDialog = async () => ({ canceled:false,filePath:folder + "/另存.png" });
    dialog.showMessageBox = async () => {
      globalThis.record.confirmations++;
      return new Promise((resolve) => {
        globalThis.answer = (value) => resolve({ response: value });
      });
    };
    shell.openPath = async (p) => {
      globalThis.record.openings.push(p);
      return "";
    };
    shell.showItemInFolder = (p) => globalThis.record.reveals.push(p);
  }, sample);
}
async function shot(name) {
  await win.screenshot({ scale: "css", path: join(output, "shell-" + name + ".png") });
}
async function answer(allow) {
  await expect.poll(() => client.evaluate(() => typeof globalThis.answer)).toBe("function");
  await client.evaluate(
    (_, value) => {
      globalThis.answer(value);
      delete globalThis.answer;
    },
    allow ? 1 : 0,
  );
}
try {
  await mkdir(sample);
  await mkdir(outside);
  await writeFile(join(outside, "draft.go"), "package demo");
  await mkdir(join(root, "state"));
  await writeFile(join(sample, "README"), "周末活动的说明");
  await writeFile(join(sample, "活动安排.PDF"), textPDF("Weekend plan"));
  await writeFile(join(sample, "项目说明.txt"), "预算三千元");
  await cp(join(output, "electron"), appDir, { recursive: true });
  await cp(join(output, "ui"), join(root, "ui"), { recursive: true });
  await cp(join(output, "pipe-tests"), join(root, "test-core"));
  await cp(join(output, "FewPeers.app/Contents/MacOS/FewPeersSystem"), join(root, "FewPeersSystem"));
  await writeFile(
    join(root, "FewPeersCore"),
    '#!/bin/sh\nexport FEWPEERS_TEST_DIR="$HOME/state" FEWPEERS_TEST_SQLITE=1\nexec "$HOME/test-core" -test.run=^TestDesktopFixture$\n',
    { mode: 0o700 },
  );
  await launch();
  await expect(button("选择模型 1")).toContainText("GPT-6.3 Astra");
  await shot("start");
  await button("更多新建选项").click();
  await button("新建项目").click();
  await button("选择文件夹").click();
  await expect(win.getByLabel("项目名称")).toHaveValue("周末计划");
  await button("创建项目").click();
  await expect(button("切换项目")).toContainText("周末计划");
  await button("在访达中打开工作区").click();
  // A discarded OS pick must not weaken the origin of a later workspace
  // pick of the very same unchanged file. Existing checks below move the
  // chat away, back and relaunch the app before verifying revocation.
  await client.evaluate((_, path) => { globalThis.paths = [path]; }, join(sample,"README"));
  await button("添加资料").click();
  await button("移除 README").click();
  await expect(win.locator(".attachment")).toHaveCount(0);
  await client.evaluate(() => { delete globalThis.paths; });
  await button("添加资料").click();
  await expect(win.locator(".attachment")).toHaveCount(1);
  const panel = await client.evaluate(() => globalThis.selection);
  assert.equal(panel.defaultPath, sample);
  assert.ok(["openFile","openDirectory","multiSelections"].every(prop=>panel.properties.includes(prop)));
  assert.equal(panel.filters, undefined);
  await button("项目说明.txt").click();
  await expect(win.locator("dialog")).toContainText("文件引用");
  await expect(win.locator("dialog")).not.toContainText("预算三千元");
  await win.keyboard.press("Escape");
  await win.getByLabel("输入问题").fill("@READ");
  await button("README").click();
  await expect(win.locator(".attachment")).toHaveCount(2);
  await button("README").click();
  await expect(button("打开文件")).toHaveCount(0);
  await button("在访达中显示").click();
  await win.keyboard.press("Escape");
  await win.getByLabel("输入问题").fill("@活动安排");
  await button("活动安排.PDF").click();
  await expect(win.locator(".attachment")).toHaveCount(3);
  await button("活动安排.PDF").click();
  await expect(win.locator("dialog")).toContainText("文件引用");
  await expect(win.locator("dialog")).not.toContainText("Weekend plan");
  await win.keyboard.press("Escape");
  await button("对话权限").click();
  await option("完全访问").click();
  await win.getByLabel("输入问题").fill("请按说明准备活动");
  await button("发送").click();
  await answer(false);
  await expect(win.getByRole("alert")).toContainText("已取消");
  await expect(win.getByLabel("输入问题")).toHaveValue("请按说明准备活动");
  await expect(win.locator(".open-chat", { hasText: "请按说明准备活动" })).toHaveCount(0);
  await button("发送").click();
  await answer(true);
  await expect(win.locator(".answer .markdown")).toHaveCount(1);
  await expect(button("对话权限")).not.toContainText("完全访问");
  await expect(win.locator(".open-chat", { hasText: "请按说明准备活动" })).toHaveCount(1);
  assert.deepEqual(await client.evaluate(() => globalThis.record), {
    confirmations: 2,
    openings: [sample],
    reveals: [join(sample, "README")],
  });
  await button("邀请评审").click();
  await win.getByLabel("评审要求").fill("核对预算");
  await button("开始评审").click();
  await expect(win.locator("article.judge .markdown")).toHaveCount(1);
  await shot("review");
  // Use real UI pixels from this synthetic test, large enough to catch
  // constrained layouts and accidental image resizing on the save path.
  const png = await win.locator("article.judge").screenshot({scale:"css"});
  const width = png.readUInt32BE(16);
  assert.ok(width>240);
  await writeFile(join(outside, "图片.png"), png);
  await button("新对话").click();
  await client.evaluate((_, paths) => { globalThis.paths = paths; },
    [outside, join(outside,"draft.go"), join(outside,"图片.png")]);
  await button("添加资料").click();
  await expect(win.locator(".attachment")).toHaveCount(3);
  await expect(win.locator(".attachment img")).toHaveCount(1);
  await button("独立目录").click();
  await expect(win.locator("dialog")).toContainText("文件夹引用");
  await win.keyboard.press("Escape");
  await win.getByLabel("输入问题").fill("查看本次图片");
  await button("发送").click();
  await expect(win.locator(".answer .photo img")).toBeVisible();
  await win.locator(".answer .photo").click();
  await button("另存图片").click();
  await expect.poll(async ()=>(await readFile(join(sample,"另存.png")).catch(()=>Buffer.alloc(0))).equals(png)).toBeTruthy();
  await win.keyboard.press("Escape");
  await expect(win.locator(".answer")).toContainText("测试图片已收到");
  await expect(win.locator(".answer .photo img")).toHaveJSProperty("naturalWidth", width);
  for (const [selector,max] of [[".user-message .photo",220],[".answer .photo",342]]) {
    const rect=await win.locator(selector).boundingBox();
    assert.ok(rect && rect.width<=max, selector+" is wider than the image preview");
  }
  await shot("media");
  await button("新对话").click();
  await win.getByLabel("输入问题").fill("审批写入");
  await button("发送").click();
  await expect(win.getByRole("dialog", { name: "允许创建文件？" })).toBeVisible();
  await button("拒绝").click();
  await expect(win.locator(".reply-error")).toContainText("未获本次操作授权");
  await button("新对话").click();
  await button("加一位").click();
  await button("加一位").click();
  await button("加评审").click();
  await button("加评审").click();
  await win.getByLabel("评审要求").fill("请核对预算，并说明最容易忽略的两点。");
  await win.getByLabel("输入问题").fill("重新比较三个方案");
  await expect(win.locator(".participant")).toHaveCount(5);
  await shot("team");
  await button("发送").click();
  await expect(win.locator("article.judge .markdown")).toHaveCount(2);
  await shot("answers");
  await button("用量").click();
  await expect(win.locator(".usage")).toBeVisible();
  await shot("usage");
  await button("设置").click();
  await button("模型").click();
  await expect(button("保存设置")).toBeVisible();
  await shot("models");
  await client.close();
  client = undefined;
  assert.ok((await stat(join(root, "state/workspace.sqlite"))).size > 0);
  await launch();
  await button("对话").click();
  await win.locator(".open-chat", { hasText: "重新比较三个方案" }).click();
  await expect(win.locator("article.judge .markdown")).toHaveCount(2);
  await win.locator(".open-chat", { hasText: "查看本次图片" }).click();
  await expect(win.locator(".answer .photo img")).toHaveJSProperty("naturalWidth", width);
  await expect(win.locator(".user-message .photo img")).toHaveJSProperty("naturalWidth", width);
  await win.locator(".open-chat", { hasText: "请按说明准备活动" }).click();
  await button("README").click();
  await expect(win.locator("dialog")).toContainText(join(sample,"README"));
  await expect(win.locator("dialog")).not.toContainText("周末活动的说明");
  await button("在访达中显示").click();
  await expect.poll(() => client.evaluate(() => globalThis.record.reveals)).toEqual([join(sample, "README")]);
  await win.keyboard.press("Escape");
  await button("活动安排.PDF").click();
  await expect(win.locator("dialog")).toContainText("文件引用");
  await expect(win.locator("dialog")).not.toContainText("Weekend plan");
  await win.keyboard.press("Escape");
  await button("项目说明.txt").click();
  await button("打开文件").click();
  await expect
    .poll(() => client.evaluate(() => globalThis.record.openings))
    .toEqual([join(sample, "项目说明.txt")]);
  await win.keyboard.press("Escape");
  // Unsent text and a separate OS selection stay in the old draft.
  // Moving away and back cannot revive the unsent workspace permission.
  await button("添加资料").click();
  await win.getByLabel("输入问题").fill("@READ");
  await win.locator(".file-menu .fm-row").filter({hasText:"README"}).first().click();
  await expect(win.locator(".attachment")).toHaveCount(2);
  await win.getByLabel("输入问题").fill("保留草稿内容");
  // Only the two workspace picks lose access on move. Reopening the
  // app cannot restore the grants, even though the files still exist.
  await win.getByTitle("移动到其他项目或工作区").click();
  await expect(win.locator("dialog")).toContainText("工作区引用将失效");
  await win.getByLabel("目标项目").selectOption({ index: 0 });
  await button("确认移动").click();
  const expired = () => win.locator(".given-files .file-pill").filter({ hasText:"已失效" });
  await expect(expired()).toHaveCount(2);
  await win.getByTitle("移动到其他项目或工作区").click();
  await win.getByLabel("目标项目").selectOption({ label:"周末计划" });
  await button("确认移动").click();
  await expect(win.getByLabel("输入问题")).toHaveValue("保留草稿内容");
  await expect(win.locator(".attachment")).toHaveCount(1);
  await expect(win.locator(".attachment")).toContainText("项目说明.txt");
  await expect(expired()).toHaveCount(2);
  await client.close();
  await launch();
  await button("对话").click();
  await win.locator(".open-chat", { hasText: "请按说明准备活动" }).click();
  await expect(expired()).toHaveCount(2);
  await expect(button("README")).toHaveCount(0);
  await expect(button("活动安排.PDF")).toHaveCount(0);
  await button("项目说明.txt").click();
  await button("打开文件").click();
  await expect.poll(() => client.evaluate(() => globalThis.record.openings)).toEqual([join(sample,"项目说明.txt")]);
  assert.deepEqual(errors, []);
  console.log("Full Electron shell, independent OS selection, revoked workspace picks after move and restart, approvals and 3+2 workflow passed");
} catch (err) {
  if (win && !win.isClosed()) await shot("error");
  throw err;
} finally {
  if (client) await client.close();
  await rm(root, { recursive: true, force: true });
}
