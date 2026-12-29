// macOS: node tests/client-consent.mjs (after make app).
// The built Electron shell runs the real Go core and two offline ACP fixtures.
// A temporary Go overlay limits binary discovery to these two executables.
// Development mode avoids the packaged app's system Keychain restore.
import { _electron as electron, expect } from "@playwright/test";
import assert from "node:assert/strict";
import { execFile } from "node:child_process";
import { cp, mkdir, mkdtemp, readFile, realpath, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { promisify } from "node:util";
import { seedSQLiteWorkspace } from "./sqlite-fixture.mjs";

const run = promisify(execFile);
const repo = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const build = join(repo, "build");
const home = await realpath(await mkdtemp(join(tmpdir(), "fp-client-consent-")));
const project = join(home, "项目");
const shell = join(home, "electron");
const data = join(home, "Library", "Application Support", "FewPeers");
const bin = join(home, ".local", "bin");
const profile = (route) => join(home, "." + route);
const pick = {
  cursor: { platform: "Cursor", title: "Cursor", model: "cursor-fixture-4.7", label: "Cursor 4.7（测试）", mode: "ask" },
  grok: { platform: "Grok Build", title: "Grok", model: "grok-fixture-4", label: "Grok 4（测试）", mode: "plan" },
};

let app, win, isolated = false;
const errors = [];
const button = (name) => win.getByRole("button", { name, exact: true });
const option = (name) => win.getByRole("option", { name, exact: true });
const modal = () => win.getByRole("dialog", { name: /的计费设置发送一次/ });
const prompt = (route) => "请核对测试项目的会议时间 · " + pick[route].title;
const answer = (route) => win.getByRole("article", { name: pick[route].platform + " 的回答", exact: true });

function replaceOnce(source, needle, value) {
  assert.equal(source.split(needle).length, 2, "installed CLI discovery changed, stop before starting the core");
  return source.replace(needle, value);
}

async function setup() {
  assert.equal(process.platform, "darwin", "production ACP requires macOS Seatbelt");
  await run("/usr/bin/sandbox-exec", ["-p", "(version 1)(allow default)", "/usr/bin/true"]);
  for (const folder of [project, data, bin, profile("cursor"), profile("grok"), join(profile("cursor"), "projects")])
    await mkdir(folder, { recursive: true, mode: 0o700 });
  for (const route of ["cursor", "grok"])
    await writeFile(join(profile(route), "fixture"), "offline-consent-test", { mode: 0o600 });
  await writeFile(join(project, "protected.txt"), "合成工作区原件", { mode: 0o600 });
  await cp(join(build, "electron"), shell, { recursive: true });
  await cp(join(build, "ui"), join(home, "ui"), { recursive: true });
  const manifestPath = join(shell, "package.json");
  const manifest = JSON.parse(await readFile(manifestPath, "utf8"));
  assert.equal(manifest.main, "main.cjs");
  await writeFile(manifestPath, JSON.stringify({ ...manifest, main: "fixture-launcher.cjs" }));
  await writeFile(join(shell, "fixture-launcher.cjs"), `
const { app, session } = require("electron");
if (app.isPackaged || process.env.HOME !== ${JSON.stringify(home)}) throw Error("Expected an isolated development shell");
app.setPath("appData", ${JSON.stringify(dirname(data))});
app.whenReady().then(() => session.defaultSession.webRequest.onBeforeRequest(
  { urls: ["http://*/*", "https://*/*", "ws://*/*", "wss://*/*"] }, (_, respond) => respond({ cancel: true })
));
require("./main.cjs");
`);

  const manager = join(repo, "internal", "agents", "manager.go");
  let source = await readFile(manager, "utf8");
  source = replaceOnce(source, [
    'dirs := []string{"/opt/homebrew/bin", "/usr/local/bin", "/usr/bin", "/bin", "/usr/sbin", "/sbin"}',
    '\tif home != "" {',
    '\t\tfor _, s := range []string{".local/bin", ".npm-global/bin", ".grok/bin", ".bun/bin", ".volta/bin", "Library/pnpm"} {',
    '\t\t\tdirs = append(dirs, filepath.Join(home, s))',
    '\t\t}',
    '\t}',
  ].join("\n"), "dirs := []string{" + JSON.stringify(bin) + "}");
  source = replaceOnce(source, [
    '\t\tif route == "codex" {',
    '\t\t\tcandidates = append(candidates, "/Applications/Codex.app/Contents/Resources")',
    '\t\t}',
    '',
  ].join("\n"), "");
  const patch = join(home, "manager.go"), overlay = join(home, "overlay.json");
  await writeFile(patch, source);
  await writeFile(overlay, JSON.stringify({ Replace: { [manager]: patch } }));
  const options = { cwd: repo, timeout: 60000, env: {
    ...process.env, GOFLAGS: "", GOTOOLCHAIN: "local", GOPROXY: "off", GOSUMDB: "off", GOVCS: "*:off",
  } };
  const fixture = "./tests/testdata/client-consent";
  await run("go", ["build", "-mod=readonly", "-o", join(bin, "cursor-agent"), fixture], options);
  await cp(join(bin, "cursor-agent"), join(bin, "grok"));
  const core = join(home, "FewPeersCore");
  await run("go", ["build", "-mod=readonly", "-overlay", overlay, "-o", core, "./cmd/fewpeers"], options);
  await seedSQLiteWorkspace(core, home, {
    activeProject: "local",
    projects: [{ id: "local", name: "协议隔离验收", folder: project }],
    default: { route: "cursor", model: "" },
  });
}

async function launch() {
  app = await electron.launch({ args: [shell], cwd: home, timeout: 20000,
    env: { HOME: home, CFFIXED_USER_HOME: home, TMPDIR: home, PATH: "/usr/bin:/bin", LANG: "en_US.UTF-8" },
  });
  win = await app.firstWindow({ timeout: 12000 });
  win.setDefaultTimeout(7000);
  win.on("pageerror", (error) => errors.push(error.message));
  win.on("request", (request) => {
    if (/^https?:/.test(request.url())) errors.push("renderer attempted external HTTP");
  });
  const state = await app.evaluate(({ app }) => ({ packaged: app.isPackaged, userData: app.getPath("userData") }));
  assert.equal(state.packaged, false);
  assert.equal(state.userData, join(data, "Shell"), "Electron did not use the temporary profile");
  isolated = true;
  assert.equal(win.url(), "fewpeers://desktop/index.html");
  await expect(win.locator(".desktop")).toBeVisible();
  await expect(button("切换项目")).toContainText("协议隔离验收");
  await win.evaluate(() => {
    globalThis.testBillingApprovals = [];
    window.fewpeers.receive(({ event }) => {
      if (event?.kind === "approval" && event.purpose === "clientBilling") globalThis.testBillingApprovals.push(event.title);
    });
  });
}

async function trace(route) {
  const body = await readFile(join(profile(route), "trace.jsonl"), "utf8").catch(error => {
    if (error.code === "ENOENT") return "";
    throw error;
  });
  return body.split("\n").filter(Boolean).map((line) => JSON.parse(line));
}

async function sessions(route) {
  return (await trace(route)).filter(({ kind }) => kind === "session" || kind === "prompt");
}

async function choose(route) {
  const platform = button("选择回答平台 1");
  await platform.click();
  await option(pick[route].platform).click();
  await expect(platform).toContainText(pick[route].platform);
  const model = button("选择模型 1");
  await model.click();
  await option(pick[route].label).click();
  await expect(model).toContainText(pick[route].label);
  const effort = button("思考程度 1");
  await expect(effort).toContainText("高");
  await effort.click();
  await option("低").click();
  await expect(effort).toContainText("低");
  if (route === "cursor") {
    const fast = button("快速模式 1");
    await expect(fast).toHaveAttribute("aria-pressed", "false");
    await fast.click();
    await expect(fast).toHaveAttribute("aria-pressed", "true");
  }
}

async function send(question) {
  await expect(win.locator(".permission-pick.limited")).toHaveText("只读");
  await win.getByLabel("输入问题").fill(question);
  await button("发送").click();
}

async function awaitConsent(route, start = 0) {
  const dialog = modal();
  await expect(dialog).toHaveCount(1);
  await expect(dialog).toHaveAccessibleName("按 " + pick[route].title + " 的计费设置发送一次？");
  await expect(dialog).toContainText(pick[route].model);
  await expect(dialog).toContainText(project);
  await expect(dialog).toContainText(route === "cursor" ? "c***@e***" : "g***@e***");
  await expect(dialog).toContainText(route === "cursor" ? "保持只读" : "订阅剩余 84.50%");
  await expect(dialog).toContainText("额外");
  await expect(dialog).toContainText("只对这一次操作生效");
  const pending = (await trace(route)).slice(start);
  assert.deepEqual(pending.filter(({ kind }) => kind === "session" || kind === "prompt"), [], "a session started before approval");
  assert.equal(pending.some(({ selected }) => selected), false, "approved CLI arguments used before approval");
}

async function approveAndVerify(route, start, followUp = "") {
  await modal().getByRole("button", { name: "按原应用设置发送一次", exact: true }).click();
  await expect(modal()).toHaveCount(0);
  await expect(answer(route)).toHaveCount(followUp ? 2 : 1);
  const article = answer(route).last();
  const reply = article.locator(".markdown");
  await expect(reply).toHaveText("分段");
  await writeFile(join(profile(route), "release"), "1", { mode: 0o600 });
  await expect(reply).toHaveText("分段回答已完成");
  await expect(article.locator(".model-meta")).toHaveText(pick[route].model);
  await expect(article.locator(".reply-error")).toHaveCount(0);

  const calls = (await trace(route)).slice(start);
  const actions = calls.filter(({ kind }) => kind === "session" || kind === "prompt");
  assert.deepEqual(actions.map(({ kind }) => kind), ["session", "prompt"]);
  const [session, request] = actions;
  assert.equal(session.mode, pick[route].mode);
  assert.equal(session.workspaceWriteDenied, true);
  assert.equal(session.cwd, project);
  assert.equal(request.text, followUp
    ? "引用过往对话（user）\n" + prompt(route) + "\n\n引用过往对话（assistant）\n分段回答已完成\n\n" + followUp
    : prompt(route));
  const verified = calls.slice(calls.indexOf(session) + 1, calls.indexOf(request));
  const billing = verified.find(({ kind }) => kind === "billing");
  assert.ok(billing, "no billing recheck before sending");
  const login = verified.find(({ kind }) => kind === "login");
  assert.equal(login?.email, route + "@example.invalid");
  if (route === "cursor") {
    assert.equal(billing.email, login.email);
    assert.equal(await readFile(join(project, "protected.txt"), "utf8"), "合成工作区原件");
    await assert.rejects(readFile(join(profile(route), "projects", ".workspace-trusted")), { code: "ENOENT" });
    await expect.poll(async () => {
      try { await realpath(session.scratch); return false; }
      catch (error) { if (error.code !== "ENOENT") throw error; return true; }
    }).toBe(true);
  } else assert.equal(billing.used, 15.5);
}

async function continueChat(route) {
  const next = "请再核对一遍 · " + pick[route].title;
  const before = (await trace(route)).length;
  await rm(join(profile(route), "release"));
  await send(next);
  await awaitConsent(route, before);
  await approveAndVerify(route, before, next);
  assert.equal((await sessions(route)).length, 4);
}

try {
  await setup();
  await launch();
  await choose("cursor");
  await expect(win.locator(".member-note")).toContainText("发送前需确认原应用计费");
  await send("请取消这条测试消息");
  await awaitConsent("cursor");
  await win.screenshot({ path: join(build, "clients-confirm.png"), scale: "css" });
  await modal().getByRole("button", { name: "取消发送", exact: true }).click();
  await expect(modal()).toHaveCount(0);
  await expect(answer("cursor").locator(".reply-error")).toContainText("未确认原应用的计费设置");
  assert.deepEqual(await sessions("cursor"), [], "declining consent must not create a session or send a prompt");
  assert.equal((await trace("cursor")).some(({ selected }) => selected), false);

  await button("新对话").click();
  await choose("cursor");
  const cursorStart = (await trace("cursor")).length;
  await send(prompt("cursor"));
  await awaitConsent("cursor");
  await approveAndVerify("cursor", cursorStart);
  await continueChat("cursor");

  await button("新对话").click();
  await choose("grok");
  await expect(win.locator(".member-note")).toContainText("Grok 的订阅尚有余量");
  const grokStart = (await trace("grok")).length;
  await send(prompt("grok"));
  await awaitConsent("grok");
  await approveAndVerify("grok", grokStart);
  await continueChat("grok");
  const calls = await sessions("grok");

  await button("新对话").click();
  await choose("grok");
  await expect(win.locator(".member-note")).toContainText("Grok 的订阅尚有余量");
  const exhaustedStart = (await trace("grok")).length;
  await writeFile(join(profile("grok"), "exhausted"), "1", { mode: 0o600 });
  await send("请确认额度已耗尽");
  await expect(answer("grok").locator(".reply-error")).toContainText("本期订阅额度已用完");
  await expect(modal()).toHaveCount(0);
  const afterExhaustion = (await trace("grok")).slice(exhaustedStart);
  assert.ok(afterExhaustion.some(({ kind, used }) => kind === "billing" && used === 100));
  assert.ok(afterExhaustion.every(({ selected }) => !selected));

  await button("新对话").click();
  await choose("grok");
  const model = button("选择模型 1");
  await model.click();
  await option("刷新列表").click();
  await expect(win.locator(".member-alert")).toContainText("本期订阅额度已用完");
  await expect(model).toContainText(pick.grok.label);
  const draft = "刷新后仍没有订阅额度";
  await send(draft);
  await expect(win.getByRole("alert")).toContainText("本期订阅额度已用完");
  await expect(win.getByLabel("输入问题")).toHaveValue(draft);
  await expect(answer("grok")).toHaveCount(0);
  await expect(modal()).toHaveCount(0);
  assert.deepEqual(await sessions("grok"), calls, "exhausted Grok started a session or sent a prompt");
  assert.deepEqual(await win.evaluate(() => globalThis.testBillingApprovals), [
    ...Array(3).fill("按 Cursor 的计费设置发送一次？"), ...Array(2).fill("按 Grok 的计费设置发送一次？"),
  ]);
  assert.deepEqual(errors, []);
  console.log("PASS Cursor and Grok discovery, single-request consent, denied workspace writes, two streamed turns, and exhausted subscription");
} catch (error) {
  if (isolated && win && !win.isClosed()) await win.screenshot({ path: join(build, "clients-failure.png"), scale: "css" });
  throw error;
} finally {
  try { if (app) await app.close(); }
  finally { await rm(home, { recursive: true, force: true }); }
}
