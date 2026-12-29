import { test } from "node:test";
import assert from "node:assert/strict";
import { execFile, spawn } from "node:child_process";
import { EventEmitter } from "node:events";
import { mkdtemp, realpath, rm, writeFile } from "node:fs/promises";
import { createRequire } from "node:module";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { setTimeout as delay } from "node:timers/promises";
import { runInNewContext } from "node:vm";
import { build } from "esbuild";

const bundle = await build({
  entryPoints: ["electron/main.ts"],
  platform: "node",
  format: "cjs",
  external: ["electron"],
  bundle: true,
  write: false,
});
const require = createRequire(import.meta.url);
const helper = `
  const fs = require("node:fs");
  setTimeout(() => process.exit(2), 10000).unref();
  let input = "";
  process.stdin.setEncoding("utf8").on("data", chunk => input += chunk).on("end", () => {
    const { method, text } = JSON.parse(input);
    if (method === "load" && process.argv[1] === "normal") return console.log('{"items":[]}');
    if (text === "broken") return console.log("private malformed output");
    process.on("SIGTERM", () => {});
    process.stderr.write(method);
    const timer = setInterval(() => {
      if (!fs.existsSync(method)) return;
      clearInterval(timer);
      console.log('{"ok":true,"saved":true,"files":[]}');
    }, 10);
  });
`;

async function waitFor(predicate) {
  for (let n = 0; n < 500; n++) {
    if (predicate()) return;
    await delay(10);
  }
  assert.fail("host did not reach expected state");
}

// Exercise the packaged host's real IPC and before-quit code. Replace Electron
// and both executable paths so no app, credential store or user file is used.
async function host(t, startup = "normal") {
  const dir = await mkdtemp(join(tmpdir(), "fp-helpers-"));
  const file = join(dir, "test.md");
  await writeFile(file, "fixture");
  const children = [];
  const trace = [];
  const messages = [];
  t.after(async () => {
    for (const child of children) if (!child.closed) child.kill("SIGKILL");
    await waitFor(() => children.every((child) => child.closed));
    await rm(dir, { force: true, recursive: true });
  });
  function track(child, name) {
    children.push(child);
    child.stderr?.on("data", (data) => {
      child.operation = (child.operation ?? "") + data;
    });
    child.once("close", () => {
      child.closed = true;
      trace.push(child.operation ?? name);
    });
    return child;
  }
  const processes = {
    spawn(binary, args, options) {
      assert.equal(binary, join(dir, "FewPeersCore"));
      return track(spawn(process.execPath, ["-e", "process.stdin.resume()"], options), "core");
    },
    execFile(binary, args, options, callback) {
      assert.equal(binary, join(dir, "FewPeersSystem"));
      const executable = startup === "missing" ? join(dir, "missing") : process.execPath;
      const child = execFile(executable, ["-e", helper, startup], { ...options, cwd: dir }, callback);
      return track(child, "system");
    },
  };
  const noop = () => {};
  const app = Object.assign(new EventEmitter(), {
    isPackaged: true,
    getPath: () => dir,
    setName: noop,
    setPath: noop,
    commandLine: { appendSwitch: noop },
    requestSingleInstanceLock: () => true,
    whenReady: async () => {},
    quit: () => trace.push("quit"),
  });
  const ipcMain = {
    on(name, fn) {
      this[name] = fn;
    },
    handle(name, fn) {
      this[name] = fn;
    },
  };
  const dialog = { showSaveDialog: async () => ({ filePath: file }), showErrorBox: assert.fail };
  const sender = {
    on: noop,
    setWindowOpenHandler: noop,
    mainFrame: { url: "fewpeers://desktop/index.html" },
    send: (_, packet) => messages.push(packet),
  };
  const electron = {
    app,
    ipcMain,
    dialog,
    BrowserWindow: class extends EventEmitter {
      webContents = sender;
      isDestroyed() {
        return false;
      }
      loadURL() {}
    },
    Menu: { setApplicationMenu: noop, buildFromTemplate: noop },
    protocol: { registerSchemesAsPrivileged: noop, handle: noop },
    session: { defaultSession: { setPermissionRequestHandler: noop, setPermissionCheckHandler: noop, on: noop } },
  };
  runInNewContext(bundle.outputFiles[0].text, {
    __dirname: dir,
    process: { env: { HOME: dir }, execPath: join(dir, "FewPeers") },
    Buffer,
    setTimeout,
    clearTimeout,
    require: (id) => (id === "electron" ? electron : id === "node:child_process" ? processes : require(id)),
  });
  const event = { sender, senderFrame: sender.mainFrame };
  await waitFor(() => ipcMain["fp:call"]);
  ipcMain["fp:ready"](event);
  let next = 0;
  return {
    dialog,
    children,
    file,
    messages,
    trace,
    call: (method, params) => ipcMain["fp:call"](event, { id: "view-" + ++next, method, params }),
    drop: () => ipcMain["fp:drop"](event, [file]),
    quit() {
      let blocked = false;
      app.emit("before-quit", { preventDefault: () => (blocked = true) });
      assert.ok(blocked, "host must prevent Electron from quitting during shutdown");
    },
    release: (method) => writeFile(join(dir, method), "done"),
    helper: (method) => children.find((child) => child.operation === method),
  };
}

const change = { route: "glm", remembered: true, key: "fixture" };
const save = { name: "test.md", text: "example" };

test("ordinary selections stay references and saves finish before shutdown", async (t) => {
  const h = await host(t);
  await h.release("write");
  await h.call("native.save", save);
  assert.equal(h.messages.at(-1).result.saved, true);
  const { files } = await h.drop();
  assert.equal(files.length, 1);
  assert.equal(files[0].path, await realpath(h.file));
  assert.equal(files[0].name, "test.md");
  assert.equal(files[0].kind, "file");
  assert.equal(files[0].text, "");
  assert.ok(files[0].stamp);
  h.quit();
  await waitFor(() => h.trace.includes("quit"));
  assert.equal(h.helper("read"), undefined, "selection never opens the text extractor");
  assert.equal(h.helper("write").exitCode, 0);
  assert.equal(h.trace.at(-1), "quit");
});

test("quit waits for both an active key change and a document write", async (t) => {
  const h = await host(t);
  const key = h.call("key.set", change);
  const write = h.call("native.save", save);
  await waitFor(() => h.helper("key") && h.helper("write"));
  h.quit();
  h.quit();
  await h.release("key");
  await key;
  await waitFor(() => h.trace.includes("core"));
  assert.ok(!h.trace.includes("quit"));
  await h.release("write");
  await write;
  await waitFor(() => h.trace.includes("quit"));
  assert.deepEqual(h.trace.slice(-2), ["write", "quit"]);
  assert.equal(h.helper("key").exitCode, 0);
  assert.equal(h.helper("write").exitCode, 0);
});

test("late file selections and new drops cannot start helpers after quit", async (t) => {
  const h = await host(t);
  const answer = Promise.withResolvers();
  let dialogs = 0;
  h.dialog.showSaveDialog = h.dialog.showOpenDialog = () => {
    dialogs++;
    return answer.promise;
  };
  const saveCall = h.call("native.save", save);
  const readCall = h.call("native.files", {});
  await waitFor(() => dialogs === 2);
  h.quit();
  answer.resolve({ filePath: h.file, filePaths: [h.file] });
  await h.release("write");
  await h.release("read");
  const drop = await h.drop();
  await Promise.all([saveCall, readCall, h.call("native.save", save)]);
  await waitFor(() => h.trace.includes("quit"));
  assert.equal(h.children.length, 2, "only core and initial key load may start");
  assert.ok(drop.error);
  assert.equal(dialogs, 2);
});

test("a blocked startup is reaped before quit, without executing a queued key change", async (t) => {
  const h = await host(t, "stuck");
  const key = h.call("key.set", change);
  await waitFor(() => h.helper("load"));
  h.quit();
  await waitFor(() => h.trace.includes("quit"));
  assert.equal(h.helper("load").signalCode, "SIGKILL");
  assert.equal(h.trace.at(-1), "quit");
  await key;
  assert.equal(h.children.length, 2);
});

test("response errors are sanitized and stdin failure does not release a live helper", async (t) => {
  const h = await host(t);
  await h.call("native.save", { ...save, text: "broken" });
  assert.match(h.messages.at(-1).error, /系统操作未完成/);
  assert.doesNotMatch(h.messages.at(-1).error, /private/);
  const write = h.call("native.save", save);
  await waitFor(() => h.helper("write"));
  h.helper("write").stdin.emit("error", Error("fixture"));
  await write;
  h.quit();
  await waitFor(() => h.trace.includes("quit"));
  assert.equal(h.helper("write").signalCode, "SIGKILL");
  assert.equal(h.trace.at(-1), "quit");
});

test("a missing executable fails safely and does not block shutdown", async (t) => {
  const h = await host(t, "missing");
  await h.call("native.save", save);
  assert.match(h.messages.at(-1).error, /系统操作未完成|本地引擎连接已中断/);
  h.quit();
  await waitFor(() => h.trace.includes("quit"));
  assert.ok(h.children.every((child) => child.closed));
});
