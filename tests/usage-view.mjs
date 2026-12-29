// Standalone UI regression with synthetic data, no native bridge or external requests.
import { chromium, expect } from "@playwright/test";
import { build } from "esbuild";
import { existsSync } from "node:fs";

const bundle = await build({
  stdin: {
    loader: "tsx", resolveDir: process.cwd(),
    contents: `
      import { createRoot } from "react-dom/client";
      import "./ui/styles.css";
      import { Usage } from "./ui/usage";
      import { ROUTES } from "./ui/model";
      import { AccountDetails } from "./ui/account-details";
      import { ShellContext } from "./ui/shell";

      const root = createRoot(document.getElementById("root"));
      const personal = { route: "codex", model: "choice", accountID: "first" };
      const team = { route: "codex", model: "choice", accountID: "second" };
      const api = { route: "deepseek", model: "fast", accountID: "removed", executor: "codex" };
      const ready = { available: true, remembered: true };
      const projects = [
        { id: "p", name: "工作室", workspaces: [{ id: "w", name: "品牌组" }] },
        { id: "q", name: "个人" },
      ];
      const day = n => new Date(2026, 11, 28 - n, 12).getTime();
      const chat = {
        id: "c", title: "冬日市集的邀请函", projectID: "p", workspaceID: "w",
        turns: [{
          id: "t", at: day(1), prompt: "never rendered",
          replies: [
            { target: personal, at: day(0), status: "done", modelUsed: "actual", inputTokens: 1200, outputTokens: 300,
              metrics: { requests: 2, cacheRead: 720, cacheWrite: 90, uncached: 390, pairedInput: 1200, pairedRead: 720, durationMS: 5400,
                firstTokenMS: 400, modelMS: 4200 } },
            { target: api, at: day(1), status: "failed", inputTokens: 75, metrics: { requests: 1, costUSD: 0.013 } },
          ],
          judge: { target: team, status: "done", modelUsed: "editor", inputTokens: 150, outputTokens: 25,
            metrics: { requests: 1 } },
          priorUsage: [{ target: team, review: true, at: day(1), inputTokens: 18, metrics: { requests: 1 } }],
        }],
      };
      const old = {
        id: "d", title: "读书分享会", projectID: "q",
        turns: [{ id: "u", at: day(5), replies: [{ target: team, status: "done", modelUsed: "editor" }],
          priorUsage: [{ target: { ...team, accountID: "gone" }, at: day(5), metrics: { inputKnown: true, outputKnown: true } }],
        }],
      };
      const long = {
        ...old, title: "连续提问", turns: Array.from({length: 31}, (_, index) => ({
          id: "multi" + index, at: day(0) + index * 1000,
          replies: [{ target: personal, status: "done", modelUsed: "actual", inputTokens: 100, outputTokens: 20 }],
        })),
      };
      const reportedZero = {
        ...old, title: "区分明确零和缺失", turns: Array.from({length: 7}, (_, index) => ({
          id: "zero" + index, at: day(0) + index * 1000,
          replies: [{ target: { route: "glm", model: "fixture" }, status: "done", modelUsed: "actual",
            ...(index === 6 ? {} : { inputTokens: 100, outputTokens: 20,
              metrics: { requests: index === 0 ? 3 : 1, cacheRead: 0, cacheWrite: 0, pairedInput: 100 } }) }],
        })),
      };
      const more = [830, 1803, 3100, 917, 2050, 417].map((tokens, i) => ({
        id: "demo" + i, projectID: "q", title: ["封面插画建议", "整理周报", "日本旅行清单", "年度活动日历", "筹备会纪要", "志愿者招募"][i],
        turns: [{ id: "t" + i, at: day(i + 1), replies: [{
          target: personal, status: "done", modelUsed: "actual", inputTokens: tokens, outputTokens: 420,
          metrics: { requests: 1, durationMS: 7000, modelMS: 6900, firstTokenMS: 720, uncached: tokens - 400, cacheRead: 400, pairedInput: tokens, pairedRead: 400 },
        }] }],
      }));
      const partial = {
        ...old, title: "部分记录", turns: [{ id: "t", at: day(0), replies: [{
          target: personal, status: "done", inputTokens: 120, outputTokens: 5,
          metrics: { requests: 3, partial: true, cacheRead: 110, uncached: 70, unpairedRead: 80, pairedInput: 100, pairedRead: 30 },
        }] }],
      };
      const glm = { route: "glm", accountID: "glm-key", model: "preferred" };
      const priced = {
        ...old, title: "用量估算样本", turns: [{ id: "estimate", at: day(1), replies: [
          { target: glm, at: day(0), status: "done", modelUsed: "glm-5.4", inputTokens: 1000000, outputTokens: 100000,
            metrics: { requests: 1, cacheRead: 200000, pairedInput: 1000000, pairedRead: 200000 } },
          { target: glm, at: day(1), status: "done", modelUsed: "glm-5.4", inputTokens: 200000, outputTokens: 100000,
            metrics: { requests: 1, costUSD: 0.125 } },
        ] }],
      };
      const subscription = {
        ...old, title: "订阅折算", turns: [{ id: "subscription", at: day(0), replies: [
          { target: personal, status: "done", modelUsed: "gpt-6.3-astra", inputTokens: 1000, outputTokens: 100,
            metrics: { requests: 1, cacheRead: 0, cacheWrite: 0, cacheReadUnverified: true, cacheWriteUnverified: true } },
          { target: { ...personal, executor: "fewpeers" }, status: "done", modelUsed: "gpt-6.3-astra",
            inputTokens: 2000, outputTokens: 200,
            metrics: { requests: 1, cacheRead: 0, cacheWrite: 0, cacheReadUnverified: true, cacheWriteUnverified: true } },
        ] }],
      };
      const subtotal = {
        ...old, title: "多模型回执", turns: [{ id: "t", at: day(0), replies: [{
          target: { route: "grok", model: "draft" }, status: "done", inputTokens: 220, outputTokens: 12,
          metrics: { requests: 3, requestsKnown: true, requestsPartial: true, partial: true },
        }] }],
      };
      window.calls = [];
      window.queries = [];
      window.fewpeers = {postMessage({ id, method, params }) {
        window.queries.push({method, params});
        const {target} = params;
        const reply = result => window.fewpeersReceive({ id, result });
        if (!window.hold) {
          reply(target.route === "deepseek" ? {balances: [{amount:"0.00",currency:"CNY"}, {amount:"8.3000", currency:"USD"}]}
            : target.route === "glm" ? {notice:"请在智谱开放平台查看账户余额。"}
            : {email: (target.accountID || target.route) + "@example.invalid", plan:"Pro", credits: target.route === "codex" ? {amount:"36.5000"} : undefined, limits: [{ label:"每周",remainingPercent:34 }]});
          return;
        }
        window.calls.push(target);
        window.finish = reply;
        window.fail = error => window.fewpeersReceive({ id, error: error.message });
      }};
      window.show = function(mode = "sample") {
        projects[0].workspaces[0].folder = window.subfolder;
        const snap = {
          workspace: { projects,
            chats: mode === "priced" ? [priced] : mode === "subscription" ? [subscription] : mode === "subtotal" ? [subtotal] : mode === "partial" ? [partial] : mode === "empty" ? [] : mode === "zero" ? [reportedZero] : mode === "long" ? [long] : mode === "demo" ? [chat, old, ...more] : [chat, old],
            accounts: [{ target: personal, name: "个人账号" }, { target: team, name: "团队账号" },
              { target: { ...api, accountID: "live" }, name: "服务密钥" },
              { target: { route: "glm", accountID: "glm-key", model:"test" }, name: "测试密钥" },
              { target: { route: "antigravity", accountID: "disconnected", model: "basic" }, name: "备用账号" }] },
          connections: Object.fromEntries(ROUTES.map(id => [id, { available: ["codex", "grok", "cursor"].includes(id), remembered: false }])),
          accountStatus: { first: ready, second: ready, live: ready, "glm-key": ready },
        };
        if (mode.startsWith("settings")) {
          const target = mode === "settings-first" ? personal : mode === "settings-local" ? {route:"codex",model:""} : team;
          if (mode === "settings-offline") snap.accountStatus.second = {available:false,remembered:false};
          root.render(<ShellContext.Provider value={{snap,project:projects[0],workspaceID:"w",catalogEpoch:window.epoch}}>
            <AccountDetails target={target} />
          </ShellContext.Provider>);
          return;
        }
        root.render(<Usage key={mode} snap={snap} onChat={id => window.calls.push(id)}
          onAccounts={() => window.calls.push("settings")} projectID="p" workspaceID="w" />);
      };
      window.show();
    `,
  },
  outfile: "usage.js", platform: "browser", jsx: "automatic", bundle: true, write: false,
  define: { "process.env.NODE_ENV": '"production"' },
});

const browser = await chromium.launch({ channel: existsSync("/Applications/Google Chrome.app") ? "chrome" : undefined });
try {
  const page = await browser.newPage({ locale: "zh-CN", timezoneId: "Asia/Shanghai" });
  const errors = [];
  page.on("pageerror", error => errors.push(error));
  await page.route("**/*", route => route.abort());
  await page.clock.setFixedTime(new Date("2026-12-28T19:20:00+08:00"));
  await page.route("https://fewpeers.test/", route => route.fulfill({
    contentType: "text/html",
    body: '<div id="root" style="display:flex;flex-direction:column"></div>',
  }));
  await page.goto("https://fewpeers.test/");
  for (const file of bundle.outputFiles) {
    if (file.path.endsWith(".css")) await page.addStyleTag({ content: file.text });
    else await page.addScriptTag({ content: file.text });
  }
  const button = name => page.getByRole("button", { name, exact: true });
  const select = name => page.getByRole("combobox", { name, exact: true });
  const calls = () => page.evaluate(() => window.calls);
  const body = page.locator("body");
  const fits = async () => {
    const overflows = await page.evaluate(() =>
      document.querySelector(".usage").scrollWidth > document.querySelector(".usage").clientWidth);
    expect(overflows).toBe(false);
  };
  await expect(button("用量分析")).toBeVisible();
  for (const width of [1400, 940, 620]) {
    await page.setViewportSize({ width, height: 680 });
    await fits();
  }
  await expect(body).toContainText("1,768");
  await expect(body).toContainText("60%");
  await expect(page.locator(".usage-coverage")).toContainText("6 次执行");
  await expect(page.locator(".usage-coverage")).toContainText("4 次报告请求数");
  await expect(page.locator(".usage-coverage")).toContainText("1 次报告模型耗时");
  await expect(page.locator(".usage-coverage")).toContainText("1 次报告缓存读取");
  await expect(body).toContainText("0.013");
  await expect(body).not.toContainText("never rendered");
  expect(await calls()).toEqual([]);

  await button("筛选").click();
  await fits();
  await select("账号").selectOption({ label: "Codex · 团队账号" });
  await expect(page.locator(".usage-counts")).toContainText("193");
  await button("清空筛选").click();
  await select("项目").selectOption({ label: "工作室" });
  await select("工作区").selectOption({ label: "品牌组" });
  await select("平台").selectOption({ label: "Codex" });
  await select("模型").selectOption({ label: "actual" });
  await select("对话").selectOption({ label: "冬日市集的邀请函" });
  await expect(body).toContainText("1,500");
  await expect(body).not.toContainText("0.013");
  await expect(body).toContainText("60 Token/s");
  // The only matching answer was retried a day after the original question.
  await select("账号").selectOption({ label: "Codex · 个人账号" });
  await select("日期").selectOption({ label: "自定义" });
  await page.getByLabel("开始日期").fill("2026-12-27");
  await page.getByLabel("结束日期").fill("2026-12-27");
  const counts = page.locator(".usage-counts strong");
  await expect(counts).toHaveText(["—", "1", "1", "0 / 0", "—", "—"]);
  const question = page.locator("summary").filter({ hasText: "冬日市集的邀请函" });
  await expect(question.locator(":scope > span").nth(1)).toHaveText("1");
  await question.click();
  await expect(page.locator(".usage-chat-body")).toContainText("这段时间没有执行记录");
  await expect(page.locator(".usage-attempt")).toHaveCount(0);
  await button("用量趋势").click();
  await expect(body).toContainText("暂无可绘制的记录");
  await expect(page.locator(".usage-bars")).toHaveCount(0);
  await button("用量趋势").click();
  await button("账号概览").click();
  await expect(page.locator(".usage-account-totals")).toContainText("1 个对话");
  await expect(page.locator(".usage-account-totals")).toContainText("— 次请求");
  await button("用量分析").click();
  await select("日期").selectOption({ label: "今天" });
  await expect(counts).toHaveText(["1,500", "1", "0", "1 / 0", "2", "—"]);
  await question.click();
  await expect(page.locator(".usage-attempt")).toHaveCount(1);
  await question.click();
  await button("清空筛选").click();
  await select("日期").selectOption({ label: "今天" });
  await expect(body).toContainText("1,500");
  await select("日期").selectOption({ label: "自定义" });
  await page.getByLabel("开始日期").fill("2026-12-29");
  await expect(page.getByRole("alert")).toContainText("开始日期");
  await page.getByLabel("开始日期").fill("2026-12-27");
  await page.getByLabel("结束日期").fill("2026-12-27");
  await expect(body).toContainText("268");
  await select("日期").selectOption({ label: "最近 7 天" });

  await button("Token 构成").click();
  await expect(page.locator("summary").filter({ hasText: "冬日市集的邀请函" })).toContainText("720");
  await button("耗时与速度").click();
  await expect(page.locator("summary").filter({ hasText: "冬日市集的邀请函" })).toContainText("60");
  await fits();
  await button("概览").click();
  await button("用量趋势").click();
  await expect(page.getByRole("img", { name: /2026-12-28/ })).toBeVisible();
  await button("用量趋势").click();
  await page.locator("summary").filter({ hasText: "冬日市集的邀请函" }).click();
  await expect(body).toContainText("此前尝试");
  await expect(body).toContainText("失败");
  await expect(body).toContainText("actual");
  await expect(page.locator(".usage-attempt").first()).toContainText("模型耗时 4.2 s");
  await expect(page.locator(".usage-attempt").first()).toContainText("缓存读取 720");
  await fits();
  await button("打开对话").click();
  expect(await calls()).toEqual(["c"]);

  await button("账号概览").click();
  const accounts = page.getByRole("region", { name: "账号用量" });
  await expect(accounts).toContainText("Codex · 已移除");
  await expect(accounts).toContainText("DeepSeek · 已移除");
  await expect(accounts).toContainText("备用账号");
  await expect(accounts).toContainText("未连接");
  const refresh = page.getByRole("button", { name: /刷新额度/ });
  await expect(refresh).toHaveCount(4, { timeout: 900 });
  await expect(accounts).toContainText("Codex · 本机连接");
  await expect(accounts.getByRole("article").filter({hasText: "已移除"}).getByRole("button", {name: /刷新/})).toHaveCount(0);
  await expect(accounts).toContainText("first@example.invalid");
  await expect(accounts).toContainText("second@example.invalid");
  await expect(accounts).toContainText("0.00 CNY");
  await expect(accounts).toContainText("积分余额 36.5000");
  await expect(accounts).toContainText("请在智谱开放平台查看账户余额。");
  await expect(button("刷新余额")).toHaveCount(1);
  await expect(accounts).toContainText("8.3000 USD");
  await expect(accounts).toContainText("剩余 34%");
  if (process.env.FEWPEERS_USAGE_PREVIEW === "accounts") {
    console.log((await page.screenshot()).toString("base64"));
  }
  const queries = await page.evaluate(() => window.queries);
  expect(queries.every(q => q.method === "account.details" && q.params.projectID === "p" && q.params.workspaceID === "w")).toBe(true);
  expect(queries.some(q => q.params.target.accountID === "disconnected" || q.params.target.accountID === "gone")).toBe(false);
  expect(queries.find(q => q.params.target.route === "deepseek").params.target).toEqual({ route:"deepseek",accountID:"live" });
  await page.evaluate(() => window.hold = true);
  await refresh.first().click();
  await expect(refresh.first()).toBeDisabled();
  expect((await calls())[1]).toEqual({ route: "codex", accountID: "first" });
  await page.evaluate(() => window.finish({ models: [], plan: "Plus",
    limits: [{ label: "5 小时", remainingPercent: 0 }, { label: "每周", remainingPercent: 83, resetsAt: 1800000000000 },
      { label: "附加", remainingPercent: 0.01 }, { label: "其他" }] }));
  await expect(body).toContainText("剩余 0%");
  await expect(body).toContainText("剩余 83%");
  await expect(body).toContainText("重置");
  await expect(accounts).toContainText("剩余 < 0.1%");
  await expect(accounts).toContainText("剩余 —");
  await expect(accounts).toContainText("已更新");
  await fits();
  await refresh.nth(1).click();
  await page.evaluate(() => window.fail(new Error("private error")));
  await expect(body).toContainText("无法获取");
  await expect(body).not.toContainText("private error");
  await refresh.nth(1).click();
  await page.evaluate(() => window.finish({ models: [] }));
  await expect(body).toContainText("未提供额度");
  await accounts.getByRole("article").filter({ hasText: "Grok Build" }).getByRole("button", { name: "刷新额度" }).click();
  expect((await calls()).at(-1)).toEqual({ route: "grok" });
  await page.evaluate(() => window.finish({ models: [], limits: [{ label: "每周", remainingPercent: 71 }],
    billingNotice: "仅可使用订阅额度" }));
  await expect(accounts).toContainText("剩余 71%");
  await expect(accounts).toContainText("仅可使用订阅额度");
  await button("查看计费提示").click();
  expect((await calls()).at(-1)).toEqual({ route: "cursor" });
  await page.evaluate(() => window.finish({ models: [], billingNotice: "使用前请检查旧账号设置" }));
  await expect(accounts).toContainText("使用前请检查旧账号设置");
  await refresh.first().click();
  await button("管理账号").click();
  expect((await calls()).at(-1)).toEqual("settings");
  await page.evaluate(() => window.show("empty"));
  await expect(body).toContainText("暂无用量记录");
  await page.evaluate(() => { window.hold = false; window.finish({ models: [], plan: "stale" }); });
  await button("账号概览").click();
  await expect(body).not.toContainText("stale");

  await page.evaluate(() => window.show("long"));
  const summary = page.locator("summary").filter({ hasText: "连续提问" });
  await expect(summary).toContainText("3,720");
  await expect(page.locator(".usage-coverage")).toContainText("未报告缓存读取");
  await expect(page.locator(".usage-coverage")).toContainText("无法判断是否命中");
  await expect(page.locator(".usage-attempt")).toHaveCount(0);
  await summary.click();
  await expect(page.locator(".usage-attempt")).toHaveCount(20);
  await button("显示更多记录").click();
  await expect(page.locator(".usage-attempt")).toHaveCount(31);
  await summary.click();
  await expect(page.locator(".usage-attempt")).toHaveCount(0);
  await page.evaluate(() => window.show("zero"));
  const reported = page.locator(".usage-coverage");
  await expect(reported).toContainText("6 次报告请求数");
  await expect(reported).toContainText("未报告模型耗时");
  await expect(reported).toContainText("6 次报告缓存读取，均为 0");
  await expect(reported).not.toContainText("无法判断是否命中");
  await expect(page.locator(".usage-counts")).toContainText("模型请求8");
  await expect(page.locator(".usage-counts")).toContainText("已知模型请求8");
  await expect(page.locator(".usage-legend")).toContainText("缓存读取 0");
  await expect(page.locator(".usage-legend")).toContainText("缓存写入 0");
  await expect(page.locator(".usage-note summary")).toContainText("0 表示实测为零");
  await fits();
  await page.evaluate(() => window.show("partial"));
  await expect(page.locator(".usage-counts")).toContainText("125");
  await expect(page.locator(".usage-parts")).toContainText("30%");
  await expect(page.locator(".usage-legend")).toContainText("缓存读取 110");
  await expect(page.locator(".usage-legend")).toContainText("未拆分 20");
  await expect(reported).toContainText("部分记录不完整");
  await expect(reported).toContainText("未报告模型耗时");
  expect(await page.locator(".usage-bar i").evaluateAll(items => items.map(item => Number(item.style.flexGrow))))
    .toEqual([70, 30, 20, 5]);
  await fits();
  await page.evaluate(() => window.show("subtotal"));
  await expect(page.locator(".usage-counts")).toContainText("已知模型请求3");
  await expect(reported).toContainText("请求数仅为已知小计");
  await expect(reported).toContainText("未报告模型耗时");
  await expect(reported).not.toContainText("未报告请求数");
  const subtotal = page.locator("summary").filter({ hasText: "多模型回执" });
  await expect(subtotal.locator(":scope > span").nth(2)).toHaveText("已知 3");
  await subtotal.click();
  await expect(page.locator(".usage-attempt")).toContainText("已知请求 3");
  await fits();
  await button("账号概览").click();
  await expect(page.locator(".usage-account-totals").filter({ hasText: "232 Token" })).toContainText("已知 3 次请求");
  await fits();
  await page.evaluate(() => window.show("demo"));
  await expect(button("用量分析")).toBeVisible();
  for (const width of [620, 1000]) {
    await page.setViewportSize({ width, height: 790 });
    await fits();
    if (process.env.FEWPEERS_USAGE_PREVIEW === String(width)) {
      console.log((await page.screenshot()).toString("base64"));
    }
  }
  await page.evaluate(() => window.show("settings-first"));
  await expect(body).toContainText("first@example.invalid");
  await expect(body).toContainText("1,500 Token");
  await expect(body).toContainText("2 次请求");
  await page.evaluate(() => window.hold = true);
  await button("刷新额度").click();
  await page.evaluate(() => { window.stale = window.finish; window.hold = false; window.show("settings-second"); });
  await expect(body).toContainText("second@example.invalid");
  await expect(body).toContainText("193 Token");
  await expect(body).toContainText("已知 2 次请求");
  await page.evaluate(() => window.stale({email:"other@example.invalid",plan:"late"}));
  await expect(body).not.toContainText("other@example.invalid");
  await expect(body).not.toContainText("first@example.invalid");
  // Saving a new credential can leave its route and account ID unchanged.
  await page.evaluate(() => { window.hold = true; window.epoch = 1; window.show("settings-second"); });
  await expect(button("刷新额度")).toBeDisabled();
  await expect(body).not.toContainText("second@example.invalid");
  await page.evaluate(() => { window.stale = window.finish; window.epoch = 2; window.show("settings-second"); });
  await expect.poll(() => page.evaluate(() => window.finish !== window.stale)).toBe(true);
  await page.evaluate(() => {
    window.finish({email:"new@example.invalid",credits:{unlimited:true}});
    window.stale({email:"expired@example.invalid",credits:{amount:"888.88"}});
  });
  await expect(body).toContainText("new@example.invalid");
  await expect(body).toContainText("积分余额 不限额");
  await expect(body).not.toContainText("expired@example.invalid");
  await expect(body).not.toContainText("888.88");
  await button("刷新额度").click();
  await page.evaluate(() => window.fail(new Error("尚未确认订阅登录。private error")));
  await expect(body).toContainText("请在原应用登录订阅账号");
  await expect(body).not.toContainText("private error");
  await page.evaluate(() => window.show("settings-offline"));
  await expect(button("刷新额度")).toHaveCount(0);
  await expect(body).not.toContainText("new@example.invalid");
  await expect(body).toContainText("193 Token");
  await page.evaluate(() => { window.hold = false; window.show("settings-local"); });
  await expect(body).toContainText("codex@example.invalid");
  await expect(body).toContainText("本机连接近 7 天");
  await page.evaluate(() => { window.hold = true; window.subfolder = "another-folder"; window.show("settings-local"); });
  await expect(button("刷新额度")).toBeDisabled();
  await expect(body).not.toContainText("codex@example.invalid");
  await page.evaluate(() => window.finish({email:"another@example.invalid", loginID:"second"}));
  await expect(body).toContainText("another@example.invalid");
  await expect(body).toContainText("193 Token");
  await expect(body).not.toContainText("可能包含其他登录");
  await page.evaluate(() => window.show("priced"));
  const estimate = page.getByRole("region", { name: "Token 参考成本" });
  const queriesBeforePricing = await page.evaluate(() => window.queries.length);
  await expect(estimate).toContainText(/[￥¥]12\.40/);
  await expect(estimate).toContainText("完整 1 次");
  await expect(estimate).toContainText("当前公开价");
  await expect(estimate).toContainText("可见记录");
  await expect(page.locator(".usage-counts")).toContainText("服务实报小计");
  await expect(page.locator(".usage-counts")).toContainText("$0.125");
  await expect(page.locator(".usage-legend")).toContainText("缓存写入 未报告");
  await button("设置单价").click();
  await expect(select("计价模型")).toContainText("glm-5.4");
  await button("填入智谱参考价").click();
  await expect(page.getByRole("spinbutton", { name: "普通输入" })).toHaveValue("8");
  await expect(page.getByRole("spinbutton", { name: "缓存读取" })).toHaveValue("2");
  await expect(page.getByRole("spinbutton", { name: "缓存写入" })).toHaveValue("");
  await expect(page.getByRole("spinbutton", { name: "输出", exact: true })).toHaveValue("28");
  await fits();
  await page.getByRole("spinbutton", { name: "输出", exact: true }).fill("35");
  await expect(estimate).toContainText(/[￥¥]12\.40/);
  await button("保存单价").click();
  await expect(estimate).toContainText(/[￥¥]13\.80/);
  await expect(estimate).toContainText("可估 2 / 2 次");
  await expect(estimate).toContainText("完整 1 次");
  await expect(page.locator(".usage-counts")).toContainText("$0.125");
  await page.locator("summary").filter({ hasText: "用量估算样本" }).click();
  const lines = page.locator(".usage-attempt");
  await expect(lines.nth(0)).toContainText(/估算 [￥¥]10\.30/);
  await expect(lines.nth(1)).toContainText(/估算小计 [￥¥]3\.50/);
  await select("日期").selectOption("1");
  await expect(estimate).toContainText(/[￥¥]10\.30/);
  await expect(estimate).toContainText("可估 1 / 1 次");
  await expect(page.locator(".usage-counts")).not.toContainText("$0.125");
  await page.evaluate(() => window.show("sample"));
  await page.evaluate(() => window.show("priced"));
  await expect(estimate).toContainText(/[￥¥]13\.80/);
  await button("设置单价").click();
  await button("清除单价").click();
  await expect(estimate).toContainText(/[￥¥]12\.40/);
  await expect(estimate).toContainText("已恢复公开参考价");
  await expect(page.locator(".usage-counts")).toContainText("$0.125");
  await page.evaluate(() => window.show("subscription"));
  await expect(page.locator(".usage-legend")).toContainText("缓存读取 客户端报 0");
  await expect(page.locator(".usage-legend")).toContainText("缓存写入 客户端报 0");
  await expect(page.locator(".usage-parts")).not.toContainText("0%");
  await expect(page.locator(".usage-legend")).toContainText("未拆分 3,000");
  await expect(estimate).toContainText("$0.012");
  await expect(estimate).not.toContainText("$0.024");
  await expect(estimate).toContainText("可估 2 / 2 次 · 仅含已知部分");
  await page.locator("summary").filter({ hasText: "订阅折算" }).click();
  await expect(lines.nth(0)).toContainText("估算小计 $0.004");
  await expect(lines.nth(0)).not.toContainText("$0.008");
  if (process.env.FEWPEERS_EVIDENCE) await page.screenshot({ path: "build/pricing.png", animations: "disabled" });
  await button("设置单价").click();
  await expect(select("计价模型").locator("option")).toHaveCount(1);
  const tariff = select("官方参考档位");
  const ordinaryRate = page.getByRole("spinbutton", { name: "普通输入" });
  const writeRate = page.getByRole("spinbutton", { name: "缓存写入" });
  await expect(ordinaryRate).toHaveValue("");
  await tariff.selectOption({ label: "快速 · 长上下文 >272K · 写入 30 分钟" });
  await expect(ordinaryRate).toHaveValue("32");
  await expect(writeRate).toHaveValue("40");
  await expect(estimate).toContainText("$0.012");
  await expect(estimate).not.toContainText("$0.024");
  await tariff.selectOption({ label: "标准 · 短上下文 ≤272K · 写入 30 分钟" });
  await expect(ordinaryRate).toHaveValue("8");
  await expect(writeRate).toHaveValue("10");
  await button("保存单价").click();
  await expect(estimate).toContainText("$0.012");
  await expect(estimate).not.toContainText("$0.024");
  await ordinaryRate.fill("2");
  await writeRate.fill("");
  const readRate = page.getByRole("spinbutton", { name: "缓存读取" });
  await readRate.fill("0.2");
  await page.getByRole("spinbutton", { name: "输出", exact: true }).fill("8");
  await button("保存单价").click();
  await expect(estimate).toContainText("$0.0024");
  await expect(estimate).toContainText("可估 2 / 2 次 · 仅含已知部分");
  await readRate.fill("");
  await button("保存单价").click();
  await expect(estimate).toContainText("$0.0084");
  await expect(estimate).not.toContainText("仅含已知部分");
  await expect(page.locator(".usage-counts")).toContainText("服务实报—");
  await page.setViewportSize({ width: 620, height: 790 });
  await fits();
  expect(await page.evaluate(() => window.queries.length)).toEqual(queriesBeforePricing);
  expect(errors).toEqual([]);
  console.log("Usage view passed");
} finally {
  await browser.close();
}
