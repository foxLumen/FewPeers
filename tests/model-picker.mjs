// Exercise the real picker and settings against a bounded synthetic IPC bridge.
// --baseline and --measure print only timing samples and fixture checks.
import { strict as assert } from "node:assert";
import { createHash } from "node:crypto";
import { existsSync } from "node:fs";
import { resolve } from "node:path";
import { chromium, expect } from "@playwright/test";
import { build } from "esbuild";

const measuring = process.argv.includes("--measure") || process.argv.includes("--baseline");
const fixture = Array.from({ length: 24 }, (_, i) => ({
  id: "demo-" + i,
  name: "Demo " + i,
  default: i === 4,
  efforts: ["low", "medium"],
  defaultEffort: "medium",
  fastTier: "priority",
}));
const entry = `
  import { useState } from "react";
  import { createRoot } from "react-dom/client";
  import { ShellContext } from "./shell";
  import { Participant, useDisplayedModels, readOnlyReason } from "./participants";
  import { ModelSettings } from "./account-settings";
  import { invalidateCatalog, accountsFor, cachedCatalog, loadCatalog, addition, displayedChoice, pickerSelection } from "./catalog";
  import { ROUTES, selectionConflict } from "./model";
  import "./styles.css";

  const cfg = window.cfg;
  const project = { id: "sample", name: "项目" };
  const workspace = { projects: [project], ...cfg.workspace };
  const connections = Object.fromEntries(ROUTES.map(route => [route, {
    available: (cfg.routes ?? ["codex"]).includes(route), remembered: false
  }]));
  const snap = { workspace, connections, accountStatus: cfg.status };
  const shell = { project, workspaceID: "work", snap, page: "chat", toast: () => {},
    show: panel => { window.panel = panel; }, action: (method, params) => {
      window.calls.push({ method, params });
    },
  };
  window.invalidate = invalidateCatalog;
  window.accountsFor = name => accountsFor(snap, name);
  window.addition = used => addition(snap, used, project.id, "work");
  window.readOnlyReason = readOnlyReason;
  window.selectionConflict = selectionConflict;
  window.pickerSelection = pickerSelection;
  window.displayed = (t, w = "work") => displayedChoice(snap, t, project.id, w);
  window.cached = (t, w = "work") => cachedCatalog(project.id, w, t);
  window.load = (t, w = "work") => loadCatalog(project.id, w, t, true);
  window.calls = [];
  window.fewpeers = { postMessage({ id, method, params }) {
    if (method !== "models.list") throw Error("unexpected request");
    window.calls.push({ method, params });
    const { route, accountID } = params.target;
    const result = cfg.responses?.[accountID] ?? cfg.responses?.[route] ?? cfg.catalog;
    const error = cfg.errors?.[route] ?? cfg.error;
    const reply = () => {
      window.received = performance.now();
      window.fewpeersReceive({ id, result, error });
    };
    if (cfg.hold || cfg.holdRoute === route) window.release = reply;
    else setTimeout(reply, cfg.delay ?? 0);
  }};
  function Picker() {
    const selection = useDisplayedModels();
    const [value, choose] = useState(cfg.initial ?? { route: "codex", model: "" });
    window.choice = value;
    window.trySend = async () => {
      try { return await selection.resolve(value, cfg.locked, cfg.files); }
      catch (e) { return { error: e.message }; }
    };
    return <Participant selection={selection} value={value} choose={choose} index={0} kind={cfg.kind} />;
  }
  const root = createRoot(document.getElementById("root"));
  if (cfg.measure) {
    // End at the first complete, selectable list in the DOM. No IPC
    // acknowledgement or Playwright polling interval is used as the clock.
    const watch = new MutationObserver(() => {
      const button = document.querySelector(".model-pick");
      if (!button || button.disabled || button.textContent !== "Demo 4") return;
      if (button.getAttribute("aria-expanded") !== "true") button.click();
      const options = Array.from(document.querySelectorAll('[role="option"]')).filter(el => el.title.startsWith("demo-"));
      if (options.length !== 24 || options.some(el => el.disabled)) return;
      window.sample = {
        ms: performance.now() - window.started,
        received: !!window.received,
        choices: options.map(el => [el.title, el.textContent, el.getAttribute("aria-selected") === "true"]),
      };
      watch.disconnect();
    });
    watch.observe(document.body, { childList: true, subtree: true, attributes: true, characterData: true });
  }
  window.started = performance.now();
  root.render(<ShellContext.Provider value={shell}>
    {cfg.settings ? <ModelSettings initial={cfg.initial} onAccounts={() => {}} /> : <Picker />}
  </ShellContext.Provider>);
`;

async function compile(path) {
  const product = await build({
    stdin: { contents: entry, loader: "tsx", resolveDir: resolve(path) },
    bundle: true, minify: true, write: false, jsx: "automatic", target: "safari16.4",
    define: { "process.env.NODE_ENV": '"production"' }, outfile: "example.js",
  });
  const text = ext => product.outputFiles.find(f => f.path.endsWith(ext)).text;
  const js = text(".js"), css = text(".css");
  return { js, css, hash: createHash("sha256").update(js).update(css).digest("hex").slice(0, 16) };
}

async function setup(browser, bundle, cfg = {}) {
  const page = await browser.newPage({ locale: "zh-CN", viewport: { width: 1000, height: 720 } });
  page.setDefaultTimeout(3500);
  const errors = [];
  page.on("pageerror", error => errors.push(error.message));
  await page.route("**/*", route => route.request().isNavigationRequest()
    ? route.fulfill({ contentType: "text/html", body: '<!DOCTYPE html><div id="root"></div>' })
    : route.abort());
  async function start(options) {
    await page.goto("https://picker.invalid/");
    await page.evaluate(config => { window.cfg = config; }, { catalog: { models: fixture }, ...options });
    await page.addStyleTag({ content: bundle.css });
    await page.addScriptTag({ content: bundle.js });
  }
  await start(cfg);
  return {
    page, start,
    button: page.getByRole("button", { name: "选择模型 1", exact: true }),
    click: name => page.getByRole("option", { name, exact: true }).click(),
    async close() { await page.close(); assert.deepEqual(errors, []); },
  };
}

async function benchmark(browser) {
  const beforeOnly = process.argv.includes("--baseline");
  const evid = beforeOnly ? "EVID-M-001" : process.env.MODEL_EVID || "EVID-M-002";
  assert.match(evid, /^EVID-M-\d{3}$/);
  const baseline = await compile("build/baseline/ui");
  const final = beforeOnly ? undefined : await compile("ui");
  for (let round = 1; round <= (beforeOnly ? 3 : 5); round++) {
    const order = beforeOnly ? [baseline] : round % 2 ? [baseline, final] : [final, baseline];
    for (const bundle of order) {
      const variant = bundle === baseline ? "baseline" : "final";
      const options = { delay: 300, measure: true };
      const { page, start, close } = await setup(browser, bundle, options);
      for (const state of ["cold", "reopen"]) {
        if (state === "reopen") await start(options);
        await page.waitForFunction(() => !!window.sample);
        const { ms, received, choices } = await page.evaluate(() => window.sample);
        assert.deepEqual(choices, fixture.map(m => [m.id, m.name, m.default]));
        await page.getByRole("option", { name: "Demo 9", exact: true }).click();
        await page.getByRole("button", { name: "快速模式 1" }).click();
        const target = await page.evaluate(async () => JSON.parse(JSON.stringify(await window.trySend())));
        assert.deepEqual(target, { route: "codex", model: "demo-9", effort: "medium", serviceTier: "priority" });
        const calls = await page.evaluate(() => window.calls);
        assert.deepEqual(calls, [{ method: "models.list", params: {
          projectID: "sample", workspaceID: "work", target: { route: "codex", model: "", accountID: undefined, executor: undefined }
        } }]);
        assert.ok(await page.evaluate(() => !!window.received));
        console.log(JSON.stringify({
          evid, round, variant, state, build: bundle.hash,
          engine: browser.version(), input: "demo24-delay300", ms, received, matched: choices.length, targetOK: true,
        }));
      }
      await close();
    }
  }
}

async function check(browser) {
  const app = await compile("ui");
  await checkDisplayedChoice(browser, app);
  await checkFewPeersModels(browser, app);
  await checkCursorLegacyFast(browser, app);
  await checkLoginScope(browser, app);
  const codex = { route: "codex", model: "" };
  const picker = await setup(browser, app, {
    catalog: { models: fixture.map(m => ({ ...m, extra: "must-not-persist" })), plan: "private-plan",
      limits: [{ label: "private-limit" }], billingNotice: "private-warning" }
  });
  const { page, start, button, click } = picker;
  await expect(button).toHaveText("Demo 4");
  const disk = await page.evaluate(() => JSON.stringify(localStorage));
  assert.ok(disk.includes("demo-9"), "model names did not survive reload");
  assert.doesNotMatch(disk, /must-not-persist|private-/);
  await start({ hold: true });
  await expect(button).toHaveText("Demo 4", { timeout: 1000 });
  await button.click();
  await click("Demo 9");
  await expect(button).toHaveText("Demo 9");
  const waiting = page.evaluate(async () => {
    const result = await window.trySend();
    window.done = true;
    return result;
  });
  await page.waitForFunction(() => !!window.release);
  assert.equal(await page.evaluate(() => !!window.done), false);
  await page.evaluate(() => window.release());
  assert.equal((await waiting).model, "demo-9");
  await page.evaluate(() => { window.cfg.hold = false; window.cfg.error = "离线"; });
  await button.click();
  await click("刷新列表");
  await expect(page.getByText(/离线/)).toBeVisible();
  await expect(button).toBeEnabled();
  await expect(button).toHaveText("Demo 9");
  assert.match((await page.evaluate(() => window.trySend())).error, /离线/);
  await page.evaluate(() => {
    window.cfg.error = "";
    window.cfg.catalog.models = window.cfg.catalog.models.filter(m => m.id !== "demo-9");
  });
  await button.click();
  await click("刷新列表");
  await expect(page.locator(".member-alert")).toContainText("未找到所选型号");
  assert.match((await page.evaluate(() => window.trySend())).error, /不可用/);
  await page.evaluate(() => window.invalidate("sample"));
  await start({ hold: true });
  await page.waitForFunction(() => !!window.release);
  await expect(button).not.toHaveText("Demo 4");
  await page.evaluate(() => window.invalidate());
  await page.evaluate(() => window.release());
  await expect(page.locator(".member-alert")).toContainText("变化");
  assert.equal(await page.evaluate(() => localStorage.length), 0);
  await start({});
  await expect(button).toHaveText("Demo 4");
  assert.equal(await page.evaluate(t => window.cached(t, "other"), codex), undefined);
  assert.equal(await page.evaluate(t => window.cached({ ...t, accountID: "new" }), codex), undefined);
  assert.equal(await page.evaluate(t => window.cached({ ...t, executor: "fewpeers" }), codex), undefined);
  await page.evaluate(() => { for (const key of Object.keys(localStorage)) localStorage.setItem(key, "{bad"); });
  await start({ hold: true });
  await page.waitForFunction(() => !!window.release);
  await expect(button).not.toHaveText("Demo 4");
  await page.evaluate(() => window.release());
  await expect(button).toHaveText("Demo 4");
  await picker.close();

  const pi = await setup(browser, app, {
    initial: { route: "pi", model: "" }, routes: ["pi"], catalog: { models: [
      { id: "google/gemini-4-neon", name: "Gemini Neon", efforts: ["high"], defaultEffort: "high" },
      { id: "google-ai-ultra/gemini-4-neon", name: "Gemini 4 Neon", efforts: ["low"], fastTier: "fast" },
      { id: "test/another", name: "Another" },
    ] },
  });
  await expect(pi.button).toHaveText("Gemini 4 Neon（google）");
  await pi.button.click();
  await pi.click("Gemini 4 Neon（google-ai-ultra）");
  await pi.page.setViewportSize({ width: 930, height: 660 });
  assert.ok(await pi.button.locator(".ellipsis").evaluate(e => e.scrollWidth <= e.clientWidth),
    "the selected provider must be distinguishable even in narrow windows");
  assert.equal((await pi.page.evaluate(() => window.trySend())).model, "google-ai-ultra/gemini-4-neon");
  await pi.button.click();
  await pi.click("Another");
  await expect(pi.button).toHaveText("Another");
  await pi.close();

  const loginA = "a".repeat(32), loginB = "b".repeat(32);
  const unbound = await setup(browser, app, {
    initial: {route: "codex", model: "", executor: "fewpeers"},
    catalog: {models: fixture, loginID: loginA},
  });
  await expect(unbound.button).toHaveText("Demo 4");
  assert.equal((await unbound.page.evaluate(() => window.trySend())).loginID, loginA);
  await unbound.start({ initial: {route: "codex", model: "", executor: "fewpeers"},
    catalog: {models: fixture, loginID: loginB} });
  await expect(unbound.button).toHaveText("Demo 4");
  assert.match((await unbound.page.evaluate(() => window.trySend())).error, /登录.*变化/);
  await unbound.button.click();
  await unbound.click("刷新列表");
  await expect.poll(async () => (await unbound.page.evaluate(() => window.trySend())).loginID).toBe(loginB);
  await unbound.close();

  const gpt = await setup(browser, app, {
    initial: {route:"pi",model:""}, routes:["pi"],
    catalog: {models:[{id:"openai/gpt-6.3",name:"GPT"},{id:"openai/gpt-6.2",name:"GPT"}]},
  });
  await expect(gpt.button).toContainText("6.3");
  await gpt.button.click();
  await gpt.page.getByRole("option", {name:/6.2/}).click();
  assert.equal((await gpt.page.evaluate(() => window.trySend())).model,"openai/gpt-6.2");
  await gpt.close();

  const sonnet = await setup(browser, app, {
    initial: {route:"pi",model:""}, routes:["pi"],
    catalog: {models:[
      {id:"anthropic/claude-sonnet-4.5",name:"Claude Sonnet"},
      {id:"anthropic/claude-sonnet-4.6",name:"Claude Sonnet"},
      {id:"partner/claude-sonnet-4.6",name:"Claude Sonnet 4.6"},
      {id:"anthropic/special-7",name:"別名"},
    ]},
  });
  await expect(sonnet.button).toHaveText("Claude Sonnet 4.5");
  await sonnet.button.click();
  await sonnet.click("Claude Sonnet 4.6（anthropic）");
  assert.equal((await sonnet.page.evaluate(() => window.trySend())).model,"anthropic/claude-sonnet-4.6");
  await sonnet.button.click();
  await sonnet.click("別名");
  await sonnet.close();

  const vision = await setup(browser, app, {
    initial: {route:"pi",model:"a/text"}, routes:["pi"], files:[{kind:"image",name:"demo.png"}],
    catalog:{models:[{id:"a/text",name:"Text",imageInput:false},{id:"a/vision",name:"Vision",imageInput:true}]},
  });
  await expect(vision.button).toContainText("Text");
  assert.match((await vision.page.evaluate(() => window.trySend())).error, /图片/);
  await vision.button.click();
  await vision.click("Vision");
  assert.equal((await vision.page.evaluate(() => window.trySend())).model,"a/vision");
  await vision.start({ initial: {route:"gemini",model:"photo"},routes:["gemini"],files:[{kind:"folder",name:"sample"}],
    catalog:{models:[{id:"photo",name:"Photo",imageOutput:true}]} });
  await expect(vision.button).toContainText("Photo");
  assert.match((await vision.page.evaluate(() => window.trySend())).error, /文件夹/);
  await vision.close();

  const coldStart = await setup(browser, app, {routes:["codex","pi","cursor"],hold:true});
  await coldStart.page.waitForFunction(() => window.calls.some(c => c.params.target.route === "cursor"));
  assert.ok(await coldStart.page.evaluate(() => !window.received && window.calls.some(c => c.params.target.route === "pi")));
  await coldStart.close();

  const autoTarget = { route: "cursor", model: "auto" };
  const legacyAuto = {
    routes: ["cursor"], initial: autoTarget,
    workspace: { modelRules: [{ target: autoTarget, visible: ["auto"] }] },
    catalog: { models: [{ id: "default", name: "Auto" }, { id: "demo", name: "Other" }] },
  };
  const upgraded = await setup(browser, app, legacyAuto);
  await expect(upgraded.button).toHaveText("Auto", {timeout: 1800});
  await upgraded.button.click();
  await expect(upgraded.page.getByRole("option", { name: "Other" })).toHaveCount(0);
  await upgraded.click("Auto");
  assert.equal((await upgraded.page.evaluate(() => window.trySend())).model, "default");
  await upgraded.start({ ...legacyAuto, settings: true });
  await expect(upgraded.page.getByLabel("显示 Auto", {exact:true})).toBeChecked();
  await expect(upgraded.page.getByLabel("显示 Other", {exact:true})).not.toBeChecked();
  await upgraded.page.getByLabel("显示 Other", {exact:true}).check();
  await upgraded.page.getByLabel("显示 Other", {exact:true}).uncheck();
  await upgraded.page.getByRole("button", {name:"保存设置"}).click();
  const updatedRule = await upgraded.page.evaluate(() => window.calls.at(-1));
  assert.equal(updatedRule.method, "models.save");
  assert.equal(updatedRule.params.target.model, "default");
  assert.deepEqual(updatedRule.params.visible, ["default"]);
  await upgraded.close();

  const blocked = { models: fixture, billingNotice: "无法确认订阅计费" };
  const cursor = { routes: ["cursor"], initial: { route: "cursor", model: "" }, catalog: blocked };
  const settings = await setup(browser, app, { ...cursor, settings: true });
  await settings.page.getByRole("button", { name: "设 Demo 9 为默认" }).click();
  await settings.page.getByRole("button", { name: "保存设置" }).click();
  const saved = await settings.page.evaluate(() => window.calls.at(-1));
  assert.equal(saved.method, "models.save");
  assert.equal(saved.params.target.model, "demo-9");
  assert.ok(!saved.params.makeDefault);
  await settings.start({ ...cursor, settings: true });
  await expect(settings.page.getByLabel("设为新对话的默认连接")).toBeDisabled();
  await settings.close();
  const restricted = await setup(browser, app, cursor);
  await expect(restricted.button).toHaveText("Demo 4");
  await restricted.button.click();
  await restricted.click("Demo 9");
  assert.match((await restricted.page.evaluate(() => window.trySend())).error, /无法确认订阅计费/);
  await restricted.page.evaluate(() => window.invalidate());
  await restricted.start({ ...cursor, catalog: {models:fixture, confirmBilling:true, billingNotice:"按原应用计费，发送前确认"} });
  await expect(restricted.page.locator(".member-note")).toContainText("发送前确认");
  await expect(restricted.button).toHaveText("Demo 4");
  assert.equal((await restricted.page.evaluate(() => window.trySend())).model, "demo-4");
  assert.ok(await restricted.page.evaluate(() => Object.values(localStorage).every(v => !/confirmBilling|billingNotice|原应用计费/.test(v))));
  await restricted.close();

  const apiID = "3".repeat(32);
  const piTarget = {route:"pi",model:"demo-4"};
  const addFromPi = {
    routes:["pi","codex"], initial: piTarget, catalog: {models:[fixture[4]]},
    workspace: {
      agentLinks: {codex:[]},
      accounts:[{name:"按量", target:{route:"deepseek", accountID:apiID, model:"demo-4"}}],
    },
    status:{[apiID]: {available:true}},
  };
  const compare = await setup(browser, app, addFromPi);
  const proposed = () => compare.page.evaluate(t => window.addition([t]), piTarget);
  await expect(compare.button).toHaveText("Demo 4");
  assert.equal((await proposed())?.executor, "fewpeers", "an available subscription was skipped for a metered key");
  for (const order of [["codex"], ["codex","deepseek/"+apiID], ["deepseek/"+apiID,"codex"]]) {
    await compare.start({...addFromPi, workspace:{...addFromPi.workspace,agentLinks:{codex:[],fewpeers:order}}});
    await expect(compare.button).toHaveText("Demo 4");
    const next = await proposed();
    assert.equal(next?.route, order[0].split("/")[0]);
    if (next.route === "codex") assert.equal(next.executor,"fewpeers");
    else assert.equal(next.accountID,apiID);
  }
  await compare.start({routes:["codex"],catalog:{models:[fixture[4]]}});
  await expect(compare.button).toHaveText("Demo 4");
  assert.equal(await compare.page.evaluate(() => window.addition([{route:"codex",model:"demo-4"}])), undefined,
    "the same client cannot be added a second time through its subscription alias");
  for (const route of ["codex", "antigravity"]) {
    const native = { route, loginID: "a".repeat(32), model: "demo-4", effort: "medium" };
    const direct = { ...native, executor: "fewpeers" };
    const collision = (a, b) => compare.page.evaluate(([left,right]) => window.selectionConflict(left,right), [a,b]);
    assert.equal(await collision(native, direct), true);
    assert.equal(await collision(native, { ...direct, effort: "high" }), false);
  }
  await compare.close();

  const warm = await setup(browser, app, { routes: ["codex", "pi", "antigravity", "deepseek"] });
  await warm.page.waitForFunction(() => window.calls.some(c => c.params.target.route === "pi"));
  await warm.page.waitForFunction(() => !!window.cached({ route: "pi" }));
  assert.ok(await warm.page.evaluate(() => window.calls.every(c => c.method === "models.list" && !c.params.target.executor
    && c.params.target.route !== "deepseek")));
  const switchPlatform = async name => {
    await warm.page.getByRole("button", { name: "选择回答平台 1" }).click();
    await warm.click(name);
  };
  await switchPlatform("FewPeers");
  await expect(warm.page.locator(".billing-pick")).toContainText("Codex");
  await warm.page.locator(".billing-pick").click();
  await warm.page.getByRole("option", { name: /Antigravity/ }).click();
  await expect(warm.button).toHaveText("Demo 4");
  const subscription = await warm.page.evaluate(() => window.trySend());
  assert.equal(subscription.route, "antigravity");
  assert.equal(subscription.executor, "fewpeers");
  await warm.start({ routes: ["codex", "antigravity", "deepseek"], workspace: {
    default: { route: "deepseek", model: "demo-4" },
  } });
  await switchPlatform("FewPeers");
  await expect(warm.page.locator(".billing-pick")).toContainText("DeepSeek");
  await warm.start({ routes: ["codex", "antigravity", "deepseek"], workspace: {
    agentLinks: { fewpeers: ["antigravity"] },
  } });
  assert.deepEqual(await warm.page.evaluate(() => window.accountsFor("fewpeers").map(t => [t.executor, t.route])),
    [["fewpeers", "antigravity"]]);
  await switchPlatform("FewPeers");
  await expect(warm.page.locator(".billing-pick")).toContainText("Antigravity");
  assert.match(await warm.page.evaluate(t => window.readOnlyReason([t]), subscription), /只读/);
  await warm.start({ routes: ["codex"], workspace: { agentLinks: { fewpeers: [] } } });
  await switchPlatform("FewPeers");
  assert.equal(await warm.page.evaluate(() => window.panel?.tab), "agents");
  await warm.start({ routes: ["codex"], workspace: { agentLinks: { codex: [] } } });
  await expect(warm.page.locator(".member-alert")).toContainText("未关联");
  assert.match((await warm.page.evaluate(() => window.trySend())).error, /未关联/);
  assert.equal(await warm.page.evaluate(() => window.calls.length), 0);
  await warm.close();

  // FewPeers owns the local thread. A previous turn is not permission to
  // bypass a model withdrawal on the subscription's installed client.
  const resume = await setup(browser, app, {
    initial: { route: "codex", executor: "fewpeers", model: "gone" }, locked: true,
  });
  await expect(resume.page.locator(".member-alert")).toContainText("未找到所选型号");
  assert.match((await resume.page.evaluate(() => window.trySend())).error, /不可用/);
  await resume.close();
}

async function checkDisplayedChoice(browser, app) {
  const loginID = "f".repeat(32);
  const initial = { route: "codex", executor: "fewpeers", model: "" };
  const cfg = {
    initial,
    kind: "评审",
    catalog: { loginID, models: fixture },
    workspace: { modelRules: [{ projectID: "sample", workspaceID: "work", target: initial, visible: ["demo-1", "demo-3"] }] },
  };
  const { page, close } = await setup(browser, app, cfg);
  await expect(page.locator(".model-pick")).toHaveText("Demo 1");
  const choices = await page.evaluate(t => ([
    window.displayed(t),
    window.displayed(t, "no-directory"),
    window.displayed({ ...t, model: "demo-4" }),
    window.displayed({ ...t, model: "demo-3", effort: "low", serviceTier: "priority" }),
    window.displayed({ ...t, loginID: "e".repeat(32) }),
  ]), initial);
  assert.deepEqual(choices, [
    { ...initial, loginID, model: "demo-1", effort: "medium" },
    initial,
    { ...initial, model: "demo-4" },
    { ...initial, loginID, model: "demo-3", effort: "low", serviceTier: "priority" },
    { ...initial, loginID: "e".repeat(32) },
  ]);
  assert.equal(await page.evaluate(() => window.calls.length), 1, "moving the draft must not probe any model");
  await close();

  // A stale in-memory list for a different login must not alter a pinned
  // draft or its send target, even when both logins have the same model ID.
  const pinned = { ...initial, loginID, model: "demo-1" };
  const stale = await setup(browser, app, { ...cfg, initial: pinned });
  await expect(stale.page.locator(".model-pick")).toHaveText("Demo 1");
  const result = await stale.page.evaluate(t => {
    const catalog = window.cached(t);
    catalog.loginID = "e".repeat(32);
    const rendered = window.pickerSelection(t, catalog);
    const moved = window.displayed(t);
    return { rendered, moved, cached: window.cached(t) };
  }, pinned);
  assert.deepEqual(result.moved, pinned);
  assert.deepEqual(result.rendered.target, pinned);
  assert.deepEqual(result.rendered.models, []);
  assert.equal(result.cached, undefined);
  assert.match((await stale.page.evaluate(() => window.trySend())).error, /登录.*变化/);
  await stale.close();
}

async function checkFewPeersModels(browser, app) {
  const login = "a".repeat(32), google = "b".repeat(32);
  const office = "c".repeat(32), personal = "d".repeat(32), removed = "e".repeat(32);
  const deepseek = accountID => ({ route: "deepseek", model: "ds", accountID });
  const shared = { id: "shared", name: "同名型号" };
  const cfg = {
    initial: { route: "codex", model: "start", executor: "fewpeers", loginID: login, serviceTier: "priority" },
    routes: ["codex", "antigravity", "deepseek", "gemini", "glm"],
    workspace: {
      accounts: [
        { name: "工作", target: deepseek(office) },
        { name: "个人", target: deepseek(personal) },
        { name: "失效", target: deepseek(removed) },
      ],
      agentLinks: { fewpeers: ["codex", "antigravity", "gemini", "glm",
        ...[office, personal, removed].map(id => "deepseek/" + id)] },
      modelRules: [{ projectID: "sample", workspaceID: "work", target: deepseek(office), visible: ["ds"] }],
    },
    status: { [office]: { available: true }, [personal]: { available: true }, [removed]: { available: false } },
    responses: {
      codex: { loginID: login, models: [{ id: "start", name: "起始型号", fastTier: "priority" }] },
      antigravity: { loginID: google, models: [shared] },
      gemini: { models: [{ ...shared, efforts: ["low", "high"], defaultEffort: "high" }] },
      glm: { models: [{ id: "glm-test", name: "智谱型号" }] },
      [office]: { models: [{ id: "ds", name: "深度" }, { id: "hidden", name: "已隐藏" }] },
      [personal]: { models: [{ id: "ds", name: "深度" }] },
    },
  };
  for (const kind of ["回答", "评审", "接手"]) {
    const { page, close } = await setup(browser, app, { ...cfg, kind });
    const picker = page.locator(".model-pick");
    const list = page.getByRole("listbox");
    const option = (name, source) => list.getByRole("option", { name, exact: true }).filter({ hasText: source });
    const send = () => page.evaluate(async () => JSON.parse(JSON.stringify(await window.trySend())));
    await expect(picker).toHaveText("起始型号");
    assert.equal(await page.evaluate(() => window.calls.some(c => ["glm","gemini","deepseek"].includes(c.params.target.route))), false);
    await picker.click();
    await expect(option("同名型号", "Google 订阅")).toBeVisible();
    await expect(option("同名型号", "Gemini API")).toBeVisible();
    await expect(option("起始型号", "ChatGPT 订阅")).toHaveAttribute("aria-selected", "true");
    await expect(option("智谱型号", "智谱")).toBeVisible();
    await expect(option("深度", "工作")).toBeVisible();
    await expect(option("深度", "个人")).toBeVisible();
    await expect(list).not.toContainText(/已隐藏|失效/);
    const loaded = await page.evaluate(() => window.calls.map(c => c.params.target)
      .filter(t => t.route === "deepseek").map(t => t.accountID));
    assert.deepEqual(loaded.sort(), [office, personal].sort(), "never probe disabled or unlinked keys");
    const search = page.getByLabel("搜索选项");
    await search.fill("Gemini API");
    await expect(list.getByRole("option")).toHaveCount(1);
    await search.press("Enter");
    await expect(picker).toHaveText("同名型号");
    await expect(page.locator(".billing-pick")).toContainText("API");
    assert.deepEqual(await send(), { route: "gemini", model: "shared", effort: "high" });
    await picker.click();
    await expect(list.locator('[aria-selected="true"]')).toHaveCount(1);
    await expect(option("同名型号", "Gemini API")).toHaveAttribute("aria-selected", "true");
    await option("同名型号", "Google 订阅").click();
    await expect(page.locator(".billing-pick")).toContainText("订阅");
    assert.deepEqual(await send(), { route: "antigravity", executor: "fewpeers", model: "shared", loginID: google });
    await picker.click();
    await option("深度", "个人").click();
    assert.deepEqual(await send(), deepseek(personal));
    await picker.click();
    await option("深度", "工作").click();
    assert.deepEqual(await send(), deepseek(office));
    await picker.click();
    await search.fill("glm-test");
    await search.press("Enter");
    assert.deepEqual(await send(), { route: "glm", model: "glm-test" });
    await picker.click();
    await page.evaluate(() => {
      window.cfg.responses.gemini.models = [{ id: "new", name: "刷新后的型号" }];
    });
    await list.getByRole("option", { name: "刷新列表" }).click();
    await expect(option("刷新后的型号", "Gemini API")).toBeVisible();
    await expect(option("同名型号", "Gemini API")).toHaveCount(0);
    await expect(option("同名型号", "Google 订阅")).toBeVisible();
    assert.deepEqual(await send(), { route: "glm", model: "glm-test" });
    await close();
  }

  const delayed = await setup(browser, app, { ...cfg, kind: "评审", holdRoute: "codex", errors: { gemini: "离线" } });
  const { page } = delayed;
  await page.waitForFunction(() => !!window.release);
  await page.locator(".model-pick").click();
  const list = page.getByRole("listbox");
  await expect(list).toContainText("离线");
  await list.getByRole("option", { name: "智谱型号", exact: true }).click();
  await page.evaluate(() => { window.release(); window.cfg.holdRoute = ""; window.cfg.errors = {}; });
  await expect(page.locator(".model-pick")).toHaveText("智谱型号");
  assert.equal((await page.evaluate(() => window.trySend())).route, "glm");
  await page.locator(".model-pick").click();
  await expect(list.getByRole("option", { name: "同名型号" })).toHaveCount(2);
  await delayed.close();
}

async function checkCursorLegacyFast(browser, app) {
  const accountID = "c".repeat(32);
  const initial = { route: "cursor", accountID, model: "x-fast", effort: "low" };
  const base = { id: "x", name: "Demo", fastTier: "fast", efforts: ["low", "high"], defaultEffort: "high" };
  const literal = { id: "x-fast", name: "Literal" };
  const other = { id: "y", name: "Other" };
  const cfg = {
    routes: ["cursor"], initial, status: { [accountID]: { available: true } },
    workspace: {
      accounts: [{ name: "Sample", target: initial }],
      modelRules: [{ target: initial, visible: ["x-fast"] }],
    },
    catalog: { models: [base, other] },
  };
  const { page, start, button, click, close } = await setup(browser, app, cfg);
  const send = () => page.evaluate(async () => JSON.parse(JSON.stringify(await window.trySend())));
  const speed = page.getByRole("button", { name: "快速模式 1" });
  const effort = page.getByRole("button", { name: "思考程度 1" });
  const migrated = { ...initial, model: "x", serviceTier: "fast" };
  await expect(button).toHaveText("Demo", { timeout: 1800 });
  await expect(effort).toContainText("低");
  await expect(speed).toHaveAttribute("aria-pressed", "true");
  assert.deepEqual(await send(), migrated);
  await button.click();
  await expect(page.getByRole("option", { name: "Other" })).toHaveCount(0);
  await page.keyboard.press("Escape");
  await effort.click();
  await click("高");
  assert.deepEqual(await send(), { ...migrated, effort: "high" });
  await speed.click();
  assert.deepEqual(await send(), { ...initial, model: "x", effort: "high" });

  await start({ ...cfg, settings: true });
  await expect(page.getByLabel("显示 Demo", { exact: true })).toBeChecked();
  const showOther = page.getByLabel("显示 Other", { exact: true });
  await expect(showOther).not.toBeChecked();
  await expect(page.getByRole("button", { name: "保存设置" })).toBeDisabled();
  await showOther.check();
  await showOther.uncheck();
  await page.getByRole("button", { name: "保存设置" }).click();
  const saved = await page.evaluate(() => window.calls.at(-1));
  assert.equal(saved.method, "models.save");
  assert.deepEqual(saved.params.target, migrated);
  assert.deepEqual(saved.params.visible, ["x"]);

  const reload = async options => {
    await page.evaluate(() => window.invalidate());
    await start({ ...cfg, ...options });
    await expect(button).toBeEnabled();
  };
  const both = { models: [base, literal] };
  const old = { route: "cursor", accountID, model: literal.id };
  await reload({ initial: old, catalog: both });
  await expect(button).toHaveText("Literal");
  assert.deepEqual(await send(), old);
  // A restart can show a saved CLI list before the live ACP lookup.
  await start({ ...cfg, initial: old });
  await expect(button).toHaveText("Literal");
  assert.deepEqual(await send(), { ...migrated, effort: base.defaultEffort });
  await reload({ initial: old, catalog: both, workspace: {
    ...cfg.workspace, modelRules: [{ target: migrated, visible: ["x"] }],
  } });
  assert.match((await send()).error, /不可用/, "a hidden literal must not map to a visible base");
  await reload({ catalog: { models: [{ ...base, fastTier: undefined }] } });
  assert.match((await send()).error, /不可用/);
  await reload({ initial: { ...initial, effort: "max" } });
  assert.match((await send()).error, /不可用/);
  await reload({ initial: { ...initial, serviceTier: "fast" } });
  assert.match((await send()).error, /不可用/);
  await reload({ catalog: { ...cfg.catalog, billingNotice: "无法确认计费" } });
  assert.match((await send()).error, /无法确认计费/);
  await close();
}

async function checkLoginScope(browser, app) {
  const loginA = "a".repeat(32), loginB = "b".repeat(32);
  const current = { route: "codex", executor: "fewpeers", model: "" };
  const original = { ...current, model: "a-model", loginID: loginA };
  const a = { loginID: loginA, models: [{ id: "a-model", name: "A only" }, { id: "a-2", name: "A alternative" }] };
  const b = { loginID: loginB, models: [{ id: "b-model", name: "B only" }] };
  const picker = await setup(browser, app, { initial: current, catalog: a });
  const { page, button, click } = picker;
  await expect(button).toHaveText("A only");
  assert.equal((await page.evaluate(() => window.trySend())).loginID, loginA);

  await page.evaluate(({ current, b }) => {
    window.cfg.catalog = b;
    return window.load(current);
  }, { current, b });
  const reopened = await page.evaluate(original => window.cached(original), original);
  assert.ok(!reopened || reopened.loginID === loginA && reopened.models.every(m => m.id !== "b-model"),
    "B's refresh replaced the model list for a conversation explicitly pinned to A");
  await picker.start({ initial: original, catalog: b });
  await button.click();
  await expect(page.getByRole("option", { name: "B only" })).toHaveCount(0);
  await click("刷新列表");
  await expect(page.locator(".member-alert")).toContainText(/登录.*变化/);
  const last = await page.evaluate(() => window.calls.at(-1));
  assert.equal(last.params.target.loginID, loginA);

  await picker.start({ initial: original, catalog: a });
  await expect(button).toHaveText("A only");
  await button.click();
  await click("A alternative");
  await expect(button).toHaveText("A alternative");
  assert.equal(await page.evaluate(() => window.choice.loginID), loginA);
  assert.equal((await page.evaluate(() => window.trySend())).loginID, loginA);

  await page.evaluate(() => window.invalidate());
  await picker.start({ initial: current, catalog: a });
  await expect(button).toHaveText("A only");
  await page.evaluate(() => { window.cfg.hold = true; });
  const delayed = page.evaluate(original => window.load(original).then(
    () => "accepted", error => error.message,
  ), original);
  await page.waitForFunction(login => !!window.release && window.calls.some(c => c.params.target.loginID === login), loginA);
  const refreshed = await page.evaluate(({ current, b }) => {
    window.cfg.hold = false;
    window.cfg.catalog = b;
    return window.load(current);
  }, { current, b });
  assert.equal(refreshed.loginID, loginB, "a new login lookup waited for the prior login's pending request");
  await page.evaluate(() => window.release());
  assert.match(await delayed, /变化/, "account A repopulated the cache with a late result");
  assert.equal(await page.evaluate(original => window.cached(original), original), undefined);
  assert.ok(!(await page.evaluate(() => JSON.stringify(localStorage))).includes(loginA));

  for (const mode of ["full", "uncacheable"]) {
    await page.evaluate(() => window.invalidate());
    await picker.start({ initial: current, catalog: a });
    await expect(button).toHaveText("A only");
    const active = await page.evaluate(async ({ current, b, mode }) => {
      if (mode === "full") {
        Storage.prototype.setItem = () => { throw new DOMException("full", "QuotaExceededError"); };
      } else {
        b.models[0].name = "B".repeat(257);
      }
      window.cfg.catalog = b;
      await window.load(current);
      return window.cached(current)?.models[0].id;
    }, { current, b, mode });
    assert.equal(active, "b-model", "new identity must work in memory despite storage failure");
    await picker.start({initial: current, catalog: b, hold: true});
    assert.equal(await page.evaluate(t => window.cached(t)?.loginID, current), undefined,
      mode + " must not restore the old login's unnamed list");
    assert.ok(!(await page.evaluate(() => JSON.stringify(localStorage))).includes(loginA));
    await page.waitForFunction(() => !!window.release);
    await page.evaluate(() => window.release());
    await expect(button).toHaveText("B only");
  }
  await picker.close();
}

const browser = await chromium.launch({ channel: existsSync("/Applications/Google Chrome.app") ? "chrome" : undefined });
try {
  if (measuring) await benchmark(browser);
  else await check(browser);
} finally {
  await browser.close();
}
