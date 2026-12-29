// Exercise the actual settings, Electron bridge, Go harness, SQLite and
// filesystem. Only the user-controlled Mac panels and commercial endpoint
// are replaced. No override is compiled into the production application.
import { _electron as electron, expect } from "@playwright/test";
import { cp, mkdir, mkdtemp, rm, readFile, realpath, writeFile } from "node:fs/promises";
import { join, resolve } from "node:path";
import { createServer } from "node:http";
import { tmpdir } from "node:os";
import { once } from "node:events";
import { execFile } from "node:child_process";
import { promisify } from "node:util";
import assert from "node:assert/strict";
import { seedSQLiteWorkspace } from "./sqlite-fixture.mjs";
const home = await realpath(await mkdtemp(join(tmpdir(), "fp-native-check-")));
const data = join(home, "Library", "Application Support", "FewPeers");
const appDir = join(home, "electron");
const files = join(home, "社区活动"),
  extra = join(home, "宣传组");
const key = "temporary-api-for-integration-only",
  token = "mcp-integration-temp-credential";
const model = "deepseek-v4-flash",
  localTool = "count_guests",
  remoteTool = "lookup_room";
const skill = "活动经费规则-单人组",
  reminder = "请按参与人数核算";
const example = join(home, "SKILL.md");
const helper = join(home, "guest-counter.cjs");
const history = [],
  errors = [],
  remoteRequests = [];
let catalogues = 0,
  endpoint,
  win,
  client;
const execute = promisify(execFile);
const b = (name) => win.getByRole("button", { name, exact: true });
const option = (name) => win.getByRole("option", { name, exact: true });
const dialog = (name) => win.getByRole("dialog", { name, exact: true });
const expectText = (value) =>
  expect(win.locator(".answer .markdown").last()).toContainText(value, { timeout: 9000 });

function tool(name, args, n = 0) {
  return {
    index: n,
    id: "c" + history.length + "-" + n,
    type: "function",
    function: { name, arguments: JSON.stringify(args) },
  };
}
// Each unique task uses a new conversation. Verify the request that actually
// reached the model and use its tool aliases for the subsequent exchanges.
function respond(body) {
  assert.equal(body.model, model);
  assert.equal(body.stream, true);
  const text = JSON.stringify(body.messages);
  const all = JSON.stringify(body);
  for (const secret of [key, token, home, endpoint])
    assert.ok(!all.includes(secret), "private data reached the model");
  const q = body.messages.findLast((m) => m.role === "user").content;
  const results = body.messages.filter((m) => m.role === "tool").map((m) => m.content);
  const tools = body.tools.map((t) => t.function);
  const canWrite = tools.some((f) => f.name === "write_workspace_file");
  const extensions = tools.filter((f) => f.name.startsWith("mcp_"));
  assert.equal(text.includes(reminder), q !== "停用技能后只读检查");
  history.push(q);
  if (q === "查询来宾和活动场地") {
    assert.equal(extensions.length, 2);
    if (!results.length) {
      const named = (name) => extensions.find((f) => f.description.includes(name)).name;
      return {
        tool_calls: [tool(named(localTool), { day: "今天" }), tool(named(remoteTool), { day: "今天" }, 1)],
      };
    }
    assert.equal(results.length, 2);
    assert.match(results[0], /来宾二十位/);
    assert.match(results[1], /图书馆有空/);
    return { content: "二十位，图书馆可以接待。" };
  }
  assert.equal(extensions.length, 0);
  if (q === "停用技能后只读检查") {
    assert.equal(canWrite, false);
    return { content: "只读范围已核对。" };
  }
  assert.ok(canWrite);
  const path = "活动清单.md";
  if (q === "更新经费单")
    return { tool_calls: [tool("write_workspace_file", { root: 2, path, text: "不应覆盖旧文件" })] };
  assert.equal(q, "阅读人数，再把经费单写进宣传组目录");
  if (results.length === 0) return { tool_calls: [tool("read_workspace_file", { root: 1, path: "人数.txt" })] };
  assert.match(results[0], /人数为二十/);
  if (results.length === 1)
    return { tool_calls: [tool("write_workspace_file", { root: 2, path, text: "活动预算合计六百元" })] };
  assert.equal(results.length, 2);
  return { content: "已把清单写入宣传组目录。" };
}
function mcpReply(message, name, resultText) {
  const { method, id } = message;
  if (method === "notifications/initialized") return;
  let result;
  if (method === "initialize")
    result = {
      protocolVersion: message.params.protocolVersion,
      capabilities: { tools: {} },
      serverInfo: { name, version: "1" },
    };
  else if (method === "tools/list")
    result = {
      tools: [
        {
          name,
          description: "查询活动信息",
          inputSchema: { type: "object", properties: { day: { type: "string" } }, required: ["day"] },
        },
      ],
    };
  else if (method === "tools/call" && message.params.name === name && message.params.arguments.day === "今天")
    result = { content: [{ type: "text", text: resultText }] };
  else throw new Error("Unexpected MCP call");
  return { jsonrpc: "2.0", id, result };
}

const server = createServer(async (req, res) => {
  try {
    let raw = "";
    for await (const part of req) raw += part;
    if (req.url === "/mcp") {
      assert.ok(req.headers.authorization === "Bearer " + token);
      assert.ok(!raw.includes(key));
      const message = JSON.parse(raw);
      remoteRequests.push(message.method);
      const reply = mcpReply(message, remoteTool, "图书馆有空 " + token);
      if (!reply) return res.writeHead(202).end();
      return res.writeHead(200, { "content-type": "application/json" }).end(JSON.stringify(reply));
    }
    assert.ok(req.headers.authorization === "Bearer " + key);
    if (req.method === "GET" && req.url === "/v1/models") {
      catalogues++;
      return res
        .writeHead(200, { "content-type": "application/json" })
        .end(JSON.stringify({ data: [{ id: model, name: "费用助手" }] }));
    }
    assert.equal(req.url, "/v1/chat/completions");
    assert.equal(req.method, "POST");
    const delta = respond(JSON.parse(raw));
    const usage = { prompt_tokens: 100, completion_tokens: 9, prompt_cache_hit_tokens: 65 };
    res.writeHead(200, { "content-type": "text/event-stream" });
    for (const [part, finish_reason] of [
      [delta, null],
      [{}, delta.tool_calls ? "tool_calls" : "stop"],
    ]) {
      const chunk = {
        model,
        choices: [{ index: 0, delta: part, finish_reason }],
        ...(finish_reason ? { usage } : {}),
      };
      res.write("data: " + JSON.stringify(chunk) + "\n\n");
    }
    res.end("data: [DONE]\n\n");
  } catch (e) {
    errors.push(e.stack);
    res.writeHead(400).end();
  }
});
async function prepare() {
  server.listen(0, "127.0.0.1");
  await once(server, "listening");
  endpoint = "http://127.0.0.1:" + server.address().port;
  for (const dir of [data, files, extra]) await mkdir(dir, { recursive: true, mode: 0o700 });
  await writeFile(example, "# 核对活动预算\n" + reminder + "，每人 30 元。");
  await writeFile(join(files, "人数.txt"), "人数为二十");
  const program = [
    "#!" + process.execPath,
    mcpReply.toString(),
    'const fs=require("node:fs");',
    'if(process.env.HOME || !fs.existsSync("人数.txt")) process.exit(2);',
    'require("node:readline").createInterface({input:process.stdin}).on("line",line=>{',
    'const reply=mcpReply(JSON.parse(line),"count_guests","来宾二十位");',
    "if(reply)console.log(JSON.stringify(reply));});",
  ].join("\n");
  await writeFile(helper, program, { mode: 0o700 });
  await cp("build/electron", appDir, { recursive: true });
  await cp("build/ui", join(home, "ui"), { recursive: true });
  const original = resolve("internal/agent/engine.go"),
    patched = join(home, "loopback.go");
  const source = await readFile(original, "utf8"),
    base = "https://api.deepseek.com/chat/completions";
  assert.equal(source.split(base).length, 2);
  await writeFile(patched, source.replace(base, endpoint + "/v1/chat/completions"));
  const overlay = join(home, "overlay.json");
  await writeFile(overlay, JSON.stringify({ Replace: { [original]: patched } }));
  const core = join(home, "core");
  await execute("go", ["build", "-overlay", overlay, "-o", core, "./cmd/fewpeers"], {
    env: { ...process.env, GOPROXY: "off" },
  });
  await seedSQLiteWorkspace(core, home, {
    projects: [{ id: "local", name: "活动策划" }],
    activeProject: "local",
    preferences: { discoveryDisabled: true },
    default: { route: "deepseek", model },
  });
  const policy =
    '(version 1)(allow default)(deny network-outbound)(allow network-outbound (remote ip "localhost:*"))';
  await writeFile(
    join(home, "FewPeersCore"),
    "#!/bin/sh\nexec /usr/bin/sandbox-exec -p '" + policy + '\' "$HOME/core"\n',
    { mode: 0o700 },
  );
}

async function launch() {
  client = await electron.launch({
    args: [appDir],
    timeout: 20000,
    env: { HOME: home, CFFIXED_USER_HOME: home, TMPDIR: home, LANG: "en_US.UTF-8", PATH: "/usr/bin:/bin" },
  });
  win = await client.firstWindow();
  win.setDefaultTimeout(6600);
  win.on("pageerror", (err) => errors.push(err.stack));
  win.on("request", (r) => {
    if (/^https?:/.test(r.url())) errors.push("renderer made an external request");
  });
  await expect(win.locator(".desktop")).toBeVisible({ timeout: 12000 });
  assert.equal(win.url(), "fewpeers://desktop/index.html");
  await client.evaluate(
    ({ app, dialog }, { files, extra, helper, example }) => {
      if (app.isPackaged) throw new Error("Do not open the real Keychain");
      globalThis.confirmations = [];
      dialog.showOpenDialog = async (_window, { title }) => {
        const filePaths = title.includes("SKILL")
          ? [example]
          : title === "选择本地工具程序"
            ? [helper]
            : title === "选择项目文件夹"
              ? [files, extra]
              : [];
        return { canceled: !filePaths.length, filePaths };
      };
      dialog.showMessageBox = async (_window, { message }) => {
        globalThis.confirmations.push(message);
        return { response: 1 };
      };
    },
    { files, extra, helper, example },
  );
}
async function setUpAccount() {
  await b("关联本地文件夹").click();
  await b("选择文件夹").click();
  await b("保存更改").click();
  await expect(b("在访达中打开工作区")).toBeVisible();
  await b("设置").click();
  await b("账号").click();
  await b("添加账号").click();
  await dialog("添加账号").getByRole("button", { name: "DeepSeek", exact: true }).click();
  await win.getByLabel("账号名称").fill("临时活动组");
  await win.getByLabel("API 密钥", { exact: true }).fill(key);
  await b("保存账号").click();
  await b("查看 临时活动组 的模型").click();
  await win.getByLabel("设为新对话的默认连接").check();
  await b("保存设置").click();
  await expect(win.getByText("新对话默认使用这个平台和账号。")).toBeVisible();
  assert.ok(catalogues >= 2);
  assert.equal(history.length, 0);
}
const toggle = (name) => win.getByRole("switch", { name: "启用 " + name, exact: true });
async function addExtension(name, kind) {
  await b(kind === "skill" ? "添加技能" : "添加工具").click();
  if (kind === "local") await b("本机程序").click();
  await win.getByLabel(kind === "skill" ? "技能名称" : "工具名称").fill(name);
  if (kind === "remote") {
    await win.getByLabel("服务地址").fill(endpoint + "/mcp");
    await win.getByLabel("临时访问令牌").fill(token);
  } else await b(kind === "skill" ? "选择技能" : "选择程序").click();
  await b("添加").click();
  await expect(toggle(name)).not.toBeChecked();
  await toggle(name).click();
  await expect(toggle(name)).toBeChecked();
  const row = win.locator(".ext-block").filter({ has: toggle(name) });
  await row.getByRole("button", { name: kind === "skill" ? "检查技能" : "检查连接" }).click();
  await expect(row.locator(".ext-result")).toContainText(
    kind === "skill" ? "技能文件可用" : kind === "local" ? localTool : remoteTool,
  );
}
async function send(question, permission) {
  await b("新对话").click();
  await expect(b("选择账号 1")).toContainText("临时活动组");
  await expect(b("选择模型 1")).toHaveText("费用助手");
  if (permission) {
    await b("对话权限").click();
    await option(permission).click();
  }
  const notice = win.locator(".composer-wrap .skill-notice");
  if (question === "停用技能后只读检查") {
    await expect(notice).toHaveCount(0);
  } else {
    await expect(notice).toContainText("1 项技能");
    await expect(notice).toContainText(skill);
    await expect(notice).toContainText("临时活动组");
  }
  await win.getByLabel("输入问题").fill(question);
  await b("发送").click();
}
async function approveEach(title, checks) {
  const seen = new Set();
  for (let i = 0; i < checks.length; i++) {
    const request = dialog(title);
    await expect(request).toBeVisible();
    const detail = await request.locator("pre").innerText();
    const current = checks.find((c) => detail.includes(c));
    assert.ok(current && !seen.has(current));
    seen.add(current);
    await b("仅允许这一次").click();
    await expect.poll(() => request.locator("pre").allInnerTexts()).not.toContain(detail);
  }
  assert.equal(seen.size, checks.length);
}
try {
  await prepare();
  await launch();
  await setUpAccount();
  await b("技能与工具").click();
  await addExtension(skill, "skill");
  await addExtension("来宾登记", "local");
  await addExtension("场地检查", "remote");
  assert.deepEqual(remoteRequests, ["initialize", "notifications/initialized", "tools/list"]);
  await send("阅读人数，再把经费单写进宣传组目录");
  await expectText("已把清单写入宣传组目录");
  const path = join(extra, "活动清单.md");
  assert.equal(await readFile(path, "utf8"), "活动预算合计六百元");
  assert.equal(remoteRequests.length, 3);
  await send("更新经费单", "工作区读写 · 逐次询问");
  await expect(dialog("允许覆盖文件？")).toContainText("不应覆盖旧文件");
  await b("拒绝").click();
  await expect(win.locator(".reply-error")).toContainText("未获本次操作授权");
  await expect(win.locator(".reply-error")).toContainText("已生效的改动不会自动撤销");
  assert.equal(await readFile(path, "utf8"), "活动预算合计六百元");
  await send("查询来宾和活动场地", "完全访问");
  await approveEach("允许本轮连接 MCP？", ["来宾登记", "场地检查"]);
  await approveEach("允许本次 MCP 工具调用？", [localTool, remoteTool]);
  await expectText("二十位，图书馆可以接待。");
  await expect(b("对话权限")).not.toHaveText("完全访问");
  assert.deepEqual(await client.evaluate(() => globalThis.confirmations), [
    "启动这个程序并检查工具？",
    "连接远程工具？",
    "仅为这次任务打开完全访问？",
  ]);
  await b("设置").click();
  await b("技能与工具").click();
  await toggle(skill).click();
  await expect(toggle(skill)).not.toBeChecked();
  await send("停用技能后只读检查", "只读");
  await expectText("只读范围已核对。");
  assert.equal(history.length, 7);
  assert.deepEqual(remoteRequests.slice(3), [
    "initialize",
    "notifications/initialized",
    "tools/list",
    "tools/call",
  ]);
  await client.close();
  client = undefined;
  const db = await readFile(join(data, "workspace.sqlite"));
  assert.ok(db.includes(Buffer.from("SQLite format 3")));
  for (const secret of [key, token]) assert.ok(!db.includes(Buffer.from(secret)));
  await launch();
  await b("设置").click();
  await b("账号").click();
  await expect(win.locator(".fp-account-row", { hasText: "临时活动组" })).toContainText("缺少密钥");
  await b("技能与工具").click();
  await expect(toggle(skill)).not.toBeChecked();
  await expect(toggle("场地检查")).toBeChecked();
  await expect(win.locator(".ext-block", { hasText: "场地检查" })).not.toContainText("临时令牌");
  await client.close();
  client = undefined;
  assert.equal(history.length, 7);
  assert.deepEqual(errors, []);
  console.log(
    "PASS native desktop: two launches, API validation, 7 inference requests, skill scope, related file write, denied overwrite, stdio and HTTP MCP, temporary credentials",
  );
} catch (e) {
  if (win && !win.isClosed())
    await win.screenshot({ path: "build/harness-failure.png", scale: "css" }).catch(() => {});
  if (errors.length) console.error(errors);
  throw e;
} finally {
  await client?.close().catch(() => {});
  server.close();
  server.closeAllConnections();
  await rm(home, { recursive: true, force: true });
}
