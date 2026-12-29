// A private profile and real signed executable. Never type credentials or
// send a model request here. The independent core tests exercise inference.
import { _electron as electron, expect } from "@playwright/test";
import { mkdtemp, readdir, readFile, realpath, rm } from "node:fs/promises";
import { execFileSync } from "node:child_process";
import { dirname, join, resolve } from "node:path";
import { tmpdir } from "node:os";
import assert from "node:assert/strict";
import { seedSQLiteWorkspace } from "./sqlite-fixture.mjs";

async function expectBundleEntries(path, files, folders = []) {
  const entries = await readdir(path, { withFileTypes: true });
  assert.deepEqual(entries.filter((item) => item.isFile()).map((item) => item.name).sort(), [...files].sort(), path);
  assert.deepEqual(entries.filter((item) => item.isDirectory()).map((item) => item.name).sort(), [...folders].sort(), path);
  assert.equal(entries.length, files.length + folders.length, "Unexpected special file in " + path);
}

const executablePath = await realpath(resolve(process.argv[2] || "build/FewPeers.app/Contents/MacOS/FewPeers"));
const executables = dirname(executablePath);
const contents = dirname(executables);
const resources = join(contents, "Resources");
const appPayload = join(resources, "app");
const runtime = new URL("../node_modules/electron/dist/Electron.app/Contents/Resources/", import.meta.url);
const locales = (await readdir(runtime, { withFileTypes: true }))
  .filter((item) => item.isDirectory() && item.name.endsWith(".lproj"))
  .map((item) => item.name);
await expectBundleEntries(executables, ["FewPeers", "FewPeersCore", "FewPeersSystem"]);
await expectBundleEntries(resources,
  ["FewPeers.icns", "electron.icns", "LICENSE.electron.txt", "LICENSES.chromium.html"], ["app", ...locales]);
await expectBundleEntries(appPayload, ["main.cjs", "preload.cjs", "package.json"], ["ui"]);
await expectBundleEntries(join(appPayload, "ui"), ["index.html", "app.js", "app.css", "NOTICES.txt"]);
for (const locale of locales) await expectBundleEntries(join(resources, locale), []);
assert.equal(execFileSync("/usr/bin/plutil", ["-extract", "CFBundleIdentifier", "raw", join(contents, "Info.plist")],
  { encoding: "utf8" }).trim(), "app.fewpeers.desktop");

const home = await realpath(await mkdtemp(join(tmpdir(), "fp-launch-")));
const env = { ...process.env, HOME: home, CFFIXED_USER_HOME: home, TMPDIR: home };
delete env.ELECTRON_RUN_AS_NODE;
const errors = [];
try {
  const database = await seedSQLiteWorkspace(join(executables, "FewPeersCore"), home, {
    projects: [{ id: "fixture", name: "周末计划" }],
  });
  const original = await readFile(database);
  for (const round of [1, 2]) {
    const start = performance.now();
    const app = await electron.launch({ executablePath, env, timeout: 18000 });
    const child = app.process();
    try {
      const win = await app.firstWindow({ timeout: 12000 });
      win.on("pageerror", (err) => errors.push(err.message));
      const requests = [];
      win.on("request", (r) => {
        if (/^https?:/.test(r.url())) requests.push(r.url());
      });
      await expect(win.locator(".desktop")).toBeVisible({ timeout: 10000 });
      const ms = performance.now() - start;
      assert.equal(win.url(), "fewpeers://desktop/index.html");
      const running = await app.evaluate(({ app }) => ({
        packaged: app.isPackaged, executable: process.execPath,
        resources: app.getAppPath(), profile: app.getPath("userData"),
      }));
      assert.deepEqual({
        packaged: running.packaged,
        executable: await realpath(running.executable),
        resources: await realpath(running.resources),
        profile: await realpath(running.profile),
      }, {
        packaged: true, executable: executablePath, resources: appPayload,
        profile: join(home, "Library", "Application Support", "FewPeers", "Shell"),
      });
      assert.deepEqual(
        await win.evaluate(() => [
          typeof window.require,
          typeof window.process,
          typeof window.fewpeers?.postMessage,
        ]),
        ["undefined", "undefined", "function"],
      );
      await expect(win.locator("body")).toContainText("周末计划");
      const settings = await app.evaluate(({ BrowserWindow }) => {
        const prefs = BrowserWindow.getAllWindows()[0].webContents.getLastWebPreferences();
        return [prefs.sandbox, prefs.contextIsolation, prefs.nodeIntegration];
      });
      assert.deepEqual(settings, [true, true, false]);
      await win.keyboard.press("Meta+k");
      await expect(win.locator("dialog[open]")).toBeVisible();
      await win.keyboard.press("Escape");
      await expect(win.locator("dialog[open]")).toHaveCount(0);
      const shadow = await win.evaluate(async () => {
        const previous = window.fewpeersReceive;
        // Web contents must not be able to load an arbitrary resource or
        // gain direct network access when viewing local answers.
        return [
          typeof previous,
          await fetch("fewpeers://desktop/secret.txt").then(
            (r) => r.ok,
            () => false,
          ),
        ];
      });
      assert.deepEqual(shadow, ["function", false]);
      const metrics = await app.evaluate(({ app }) => app.getAppMetrics().map((m) => m.memory.workingSetSize));
      await win.screenshot({ path: "build/launch-" + round + ".png" });
      console.log(
        "Packaged launch",
        round,
        Math.round(ms),
        "ms to workspace;",
        metrics.length,
        "Electron processes,",
        Math.round(metrics.reduce((a, b) => a + b, 0) / 1024),
        "MiB summed working set",
      );
      assert.deepEqual(errors, []);
      assert.deepEqual(requests, []);
    } finally {
      await app.close();
      assert.equal(child.exitCode, 0, "Packaged Electron process did not quit cleanly");
      assert.equal(child.signalCode, null);
    }
  }
  assert.deepEqual(await readFile(database), original);
} finally {
  await rm(home, { recursive: true, force: true });
}
