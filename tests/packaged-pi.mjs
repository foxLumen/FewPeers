// Optional Mac integration check. Drive the signed executable without changing
// its bundle. The installed Pi reads ONLY a temporary profile. Inference goes
// to the loopback fixture. This is a user-interface check, not a network
// sandbox. The separate release_core.py check enforces OS loopback-only rules.
import { _electron as electron, expect } from "@playwright/test";
import { mkdtemp, mkdir, rm, writeFile, realpath, access } from "node:fs/promises";
import { dirname, join, resolve } from "node:path";
import { tmpdir } from "node:os";
import { createServer } from "node:http";
import { once } from "node:events";
import assert from "node:assert/strict";
import { seedSQLiteWorkspace } from "./sqlite-fixture.mjs";

const home = await realpath(await mkdtemp(join(tmpdir(), "fp-round-trip-")));
const profile = join(home, ".pi", "agent");
const executable = resolve(process.argv[2] || "build/FewPeers.app/Contents/MacOS/FewPeers");
const question = "请按原定预算筹备小组活动";
const response = "第一版建议先确认日期和人数";
const received = [];
const errors = [];
const key = "disposable-fixture-credential";
const models = ["answer", "judge", "next"];
const server = createServer(async (req, res) => {
  try {
    assert.equal(req.method, "POST");
    assert.equal(req.url, "/v1/chat/completions");
    assert.equal(req.headers.authorization === "Bearer " + key, true);
    let body = "";
    for await (const part of req) body += part;
    const { messages, model } = JSON.parse(body);
    assert.ok(models.includes(model));
    const text =
      model === "judge"
        ? "评审认为需要保留备用金"
        : model === "next"
          ? "已草拟邀请函"
          : received.length
            ? "已补充日期"
            : response;
    received.push({ model, body: JSON.stringify(messages) });
    res.writeHead(200, { "Content-Type": "text/event-stream" });
    for (const [delta, finish_reason] of [
      [{ role: "assistant", content: text }, null],
      [{}, "stop"],
    ]) {
      const chunk = {
        id: "isolated",
        object: "chat.completion.chunk",
        created: 1,
        model,
        choices: [{ index: 0, delta, finish_reason }],
      };
      res.write("data: " + JSON.stringify(chunk) + "\n\n");
    }
    res.end("data: [DONE]\n\n");
  } catch (e) {
    errors.push("Unexpected model request " + e.code);
    res.writeHead(400).end();
  }
});
let client, win;
const btn = (name) => win.getByRole("button", { name, exact: true });
async function launch() {
  client = await electron.launch({
    executablePath: executable,
    timeout: 24000,
    env: { HOME: home, CFFIXED_USER_HOME: home, TMPDIR: home, PATH: "/usr/bin:/bin", LANG: "en_US.UTF-8" },
  });
  win = await client.firstWindow({ timeout: 15000 });
  win.setDefaultTimeout(9000);
  win.on("pageerror", () => errors.push("renderer error"));
  win.on("request", (req) => {
    if (/^https?:/.test(req.url())) errors.push("renderer network request");
  });
  await expect(win.locator(".desktop")).toBeVisible({ timeout: 12000 });
  assert.equal(await client.evaluate(({ app }) => app.isPackaged), true);
  assert.equal(win.url(), "fewpeers://desktop/index.html");
}
async function selectPi(row, model) {
  const platform = row.locator(".platform-pick");
  if (!(await platform.textContent()).includes("Pi")) {
    await platform.click();
    await win.getByRole("option", { name: "Pi", exact: true }).click();
  }
  const choice = row.locator(".model-pick");
  await choice.click();
  await win.getByRole("option", { name: model, exact: true }).click();
  await expect(choice).toContainText(model);
  await expect(row.locator(".billing-pick")).toHaveText("按 Pi 设置");
}
try {
  await access(executable);
  server.listen(0, "127.0.0.1");
  await once(server, "listening");
  await mkdir(profile, { recursive: true, mode: 0o700 });
  const fixture = {
    baseUrl: "http://127.0.0.1:" + server.address().port + "/v1",
    api: "openai-completions",
    apiKey: key,
    models: models.map((id) => ({ id, name: id })),
  };
  await writeFile(join(profile, "models.json"), JSON.stringify({ providers: { fixture } }));
  await writeFile(
    join(profile, "settings.json"),
    JSON.stringify({ defaultProvider: "fixture", defaultModel: "answer", retry: { enabled: false } }),
  );
  await seedSQLiteWorkspace(join(dirname(executable), "FewPeersCore"), home, {
    projects: [{ id: "local", name: "测试筹备组" }],
    activeProject: "local",
    default: { route: "pi", model: "fixture/answer" },
  });

  await launch();
  const participants = win.locator(".participant");
  await expect(participants).toHaveCount(1);
  await expect(participants.locator(".platform-pick")).toContainText("Pi");
  await selectPi(participants.first(), "answer");
  await win.getByLabel("输入问题").fill(question);
  await btn("发送").click();
  await expect(win.locator(".answer .markdown")).toHaveText(response, { timeout: 15000 });
  await btn("邀请评审").click();
  await selectPi(win.locator("dialog .participant").first(), "judge");
  await win.getByLabel("评审要求").fill("只评审经费安排");
  await btn("开始评审").click();
  await expect(win.locator(".judge .markdown")).toHaveText("评审认为需要保留备用金", { timeout: 15000 });
  await client.close();
  client = undefined;
  await launch();
  await btn("对话").click();
  await win.locator(".open-chat", { hasText: question }).click();
  await expect(win.locator(".judge .markdown")).toHaveText("评审认为需要保留备用金");
  await win.getByLabel("输入问题").fill("周五的活动");
  await btn("发送").click();
  await expect(win.locator("article.answer:not(.judge) .markdown").last()).toHaveText("已补充日期", {
    timeout: 15000,
  });
  await win.locator("article.judge").getByRole("button", { name: "接着做", exact: true }).click();
  await selectPi(win.locator("dialog .participant").first(), "next");
  await win.getByLabel("下一步要求").fill("请按评审建议写一份邀请函");
  await btn("开始新对话").click();
  await expect(btn("查看来源对话")).toBeVisible();
  await expect(win.locator("article.answer .markdown")).toHaveText("已草拟邀请函", { timeout: 15000 });
  assert.deepEqual(
    received.map((r) => r.model),
    ["answer", "judge", "answer", "next"],
  );
  const [first, judge, follow, handoff] = received.map((r) => r.body);
  assert.ok(first.includes(question) && !first.includes("只评审经费安排"));
  assert.ok(judge.includes(response) && judge.includes("只评审经费安排"));
  assert.ok(
    follow.includes(response) &&
      follow.includes("周五的活动") &&
      !follow.includes("评审认为需要保留备用金") &&
      !follow.includes("只评审经费安排"),
  );
  assert.ok(
    handoff.includes("评审认为需要保留备用金") &&
      !handoff.includes(response) &&
      !handoff.includes("周五的活动"),
  );
  assert.deepEqual(errors, []);
  console.log(
    "PASS signed app, 2 launches, installed Pi with 4 loopback requests, review, native follow-up and selected handoff",
  );
} catch (err) {
  if (win && !win.isClosed()) {
    await win.screenshot({ path: "build/pi-failure.png", scale: "css" });
    console.log(
      "Requests before failure:",
      received.map((r) => r.model),
    );
  }
  throw err;
} finally {
  if (client) await client.close();
  server.closeAllConnections();
  server.close();
  await rm(home, { recursive: true, force: true });
}
