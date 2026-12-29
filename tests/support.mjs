import { expect } from "@playwright/test";
import { spawn } from "node:child_process";
import { pathToFileURL } from "node:url";
import { resolve } from "node:path";
import { createInterface } from "node:readline";
import { once } from "node:events";
import { mkdir } from "node:fs/promises";

export const index = pathToFileURL(resolve("build/ui/index.html")).href;

// Replace only WebKit's native envelope and the user-controlled file panels.
// The test transport, Go scheduler, store and agent loop are shared across runs.
export async function workbench(page, info, options = {}) {
  const dir = info.outputPath("workspace");
  await mkdir(dir, { recursive: true });
  let child;
  const errors = [],
    exports = [],
    calls = [],
    requests = [];
  async function start() {
    child = spawn(resolve("build/pipe-tests"), ["-test.run=^TestDesktopFixture$"], {
      env: { ...process.env, FEWPEERS_TEST_DIR: dir, FEWPEERS_TEST_EMPTY: options.empty ? "1" : "" },
      stdio: ["pipe", "pipe", "inherit"],
    });
    createInterface({ input: child.stdout }).on("line", (line) => {
      if (line.startsWith("{")) {
        const packet = JSON.parse(line);
        if (!page.isClosed()) page.evaluate((p) => window.fewpeersReceive?.(p), packet).catch(() => {});
      }
    });
  }
  async function stop() {
    if (child.exitCode !== null || child.signalCode) return;
    const ended = once(child, "exit");
    child.stdin.end();
    await ended;
  }
  await start();
  page.once("close", () => {
    void stop();
  });
  page.on("pageerror", (error) => errors.push(String(error)));
  page.on("request", (req) => {
    if (/^https?:/.test(req.url())) requests.push(req.url());
  });
  await page.route(/^https?:/, (route) => route.abort());
  await page.exposeFunction("desktopCall", ({ id, method, params }) => {
    calls.push({ id, method });
    const deliver = (result) => page.evaluate((p) => window.fewpeersReceive(p), { id, result });
    switch (method) {
      case "native.files":
        return deliver(options.files ?? [{ name: "安排.txt", text: "总预算三千元，容纳三十位参与者。" }]);
      case "native.folders":
        return deliver({
          folders: options.folders ?? (options.folder ? [options.folder] : []),
          folder: options.folders?.[0] ?? options.folder ?? "",
        });
      case "native.worktrees":
        return deliver({ items: [] });
      case "native.folder":
        return deliver({ folder: options.folder ?? "" });
      case "native.save":
        exports.push(params);
        return deliver({ saved: true });
      case "native.copy":
      case "native.drag":
      case "native.reveal":
      case "native.open":
      case "native.openData":
      case "native.login":
      case "native.cancelLogin":
      case "native.link":
        return deliver({ ok: true });
      default:
        child.stdin.write(JSON.stringify({ id, method, params }) + "\n");
    }
  });
  await page.addInitScript(() => {
    window.webkit = {
      messageHandlers: { fewpeers: { postMessage: (packet) => window.desktopCall(packet) } },
    };
  });
  const launch = async () => {
    await page.goto(index);
    await expect(page.locator(".desktop")).toBeVisible();
    await expect(page.getByRole("button", { name: "新对话", exact: true })).toBeVisible();
  };
  await launch();
  return {
    exports,
    requests,
    calls,
    errors,
    dir,
    restart: async () => {
      await stop();
      await start();
      await launch();
    },
  };
}

export async function ask(page, prompt) {
  await page.getByLabel("输入问题").fill(prompt);
  await page.getByRole("button", { name: "发送", exact: true }).click();
}
export async function chooseParallel(page) {
  await page.getByRole("button", { name: "加一位", exact: true }).click();
}

// Synthetic project homes sit under the test runner's output directory.
// Display just the portable home shorthand in documentation screenshots.
export async function guideShot(page, path) {
  const locations = page.locator(".place-path span");
  for (const node of await locations.all()) {
    await node.evaluate(el => {
      const marker = "/.fewpeers/projects/";
      const i = el.textContent.indexOf(marker);
      if (i >= 0) el.textContent = "~" + el.textContent.slice(i);
    });
  }
  if (/\/Users\/|\/private\/var\/|\/\.worktrees\/|\/build\/quickstart\//.test(await page.locator("body").innerText()))
    throw Error("Guide displays a development path");
  await page.screenshot({ path, animations: "disabled" });
}
