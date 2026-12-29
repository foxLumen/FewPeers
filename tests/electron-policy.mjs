import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdir, mkdtemp, writeFile, symlink, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { isPacket, trustedPage, validKeyChange, Grants, validLink, allowedAsset } from "../electron/policy.ts";

test("the bridge accepts only the bundled top-level page and explicit operations", () => {
  assert.ok(trustedPage("fewpeers://desktop/index.html"));
  for (const url of [
    "file:///index.html",
    "https://desktop/index.html",
    "fewpeers://desktop/index.html?x",
    "fewpeers://name@desktop/index.html",
    "fewpeers://desktop/sub/index.html",
  ])
    assert.equal(trustedPage(url), false);
  assert.equal(allowedAsset("fewpeers://desktop/app.js"), "app.js");
  for (const suffix of ["../secret", ".env", "%2e%2e/file", "index.html?secret", "NOTICES.txt", "app.js/.."])
    assert.equal(allowedAsset("fewpeers://desktop/" + suffix), null);
  const packet = { id: "view-1", method: "snapshot", params: {} };
  assert.ok(isPacket(packet));
  for (const bad of [
    { id: "restore-1" },
    { method: "__proto__" },
    { method: "native.run" },
    { params: null },
    { params: [] },
    { params: { prompt: "a".repeat(5 * 1024 * 1024) } },
  ])
    assert.equal(isPacket({ ...packet, ...bad }), false);
  for (const url of [
    "javascript:alert()",
    "file:///tmp/test",
    "https://secret:stuff@example.org",
    "data:text/html,body",
  ])
    assert.equal(validLink(url), false);
  assert.ok(validLink("https://example.org/page"));
});
test("manual reviews carry the completed reply IDs and a boolean self-review confirmation", () => {
  const packet = { id: "view-1", method: "chat.review" };
  const review = { chatID: "chat", turnID: "turn", target: { route: "codex", model: "review" } };
  assert.equal(isPacket({ ...packet, params: review }), false);
  for (const expectedReplies of [null, "answer", [], [1], [""], ["a", "b", "c", "d", "e"]]) {
    assert.equal(isPacket({ ...packet, params: { ...review, expectedReplies } }), false);
  }
  const checked = { ...review, expectedReplies: ["a", "b"] };
  assert.ok(isPacket({ ...packet, params: checked }));
  assert.ok(isPacket({ ...packet, params: { ...checked, selfConfirmed: true } }));
  assert.equal(isPacket({ ...packet, params: { ...checked, selfConfirmed: "true" } }), false);
  assert.equal(isPacket({ ...packet, params: { ...checked, expectedreplies: [] } }), false);
  assert.equal(isPacket({ ...packet, params: { ...checked, selfconfirmed: true } }), false);
});

test("key operations never confuse an empty named account and a different service", () => {
  const change = { route: "glm", key: "temporary-fixture", remembered: false };
  assert.ok(validKeyChange(change));
  assert.ok(validKeyChange({ ...change, accountID: "a".repeat(32) }));
  for (const patch of [
    { accountID: null },
    { accountID: "invalid" },
    { route: "codex" },
    { key: "\n" },
    { remembered: 1 },
    { extra: true },
  ])
    assert.equal(validKeyChange({ ...change, ...patch }), false);
});
test("only user chosen folders, file attachments and workspace text can be opened", async (t) => {
  const dir = await mkdtemp(join(tmpdir(), "fp-allowed-"));
  t.after(() => rm(dir, { force: true, recursive: true }));
  const project = join(dir, "support"),
    foreign = join(dir, "private.txt");
  await mkdir(project);
  await writeFile(foreign, "private");
  await writeFile(join(project, "ok.txt"), "ok");
  await writeFile(join(project, "start.command"), "x");
  await symlink(foreign, join(project, "link.txt"));
  const grants = new Grants();
  await assert.rejects(() => grants.resolve(project));
  const root = await grants.chooseDirectory(project);
  assert.equal(await grants.resolve(root), root);
  assert.equal(await grants.resolve(join(root, "ok.txt")), join(root, "ok.txt"));
  for (const bad of [
    foreign,
    join(root, "link.txt"),
    join(root, "start.command"),
    join(root, "..", "private.txt"),
  ])
    await assert.rejects(() => grants.resolve(bad));
  assert.equal(grants.canSaveProject({ folder: root, related: [foreign] }), false);
  assert.equal(grants.canSaveProject({ folder: root }), true);
});
test("the renderer cannot bypass authorization by spelling a field twice", () => {
  const packet = {
    id: "view-1",
    method: "chat.send",
    params: { permission: "smart", Permission: "full", FullConfirmed: true },
  };
  assert.equal(isPacket(packet), false);
});

test("workspace text references can be attached without enabling executable file launches", async (t) => {
  const dir = await mkdtemp(join(tmpdir(), "fp-reference-"));
  t.after(() => rm(dir, { force: true, recursive: true }));
  const grants = new Grants();
  const project = await grants.chooseDirectory(dir);
  for (const name of ["main.go", "view.ts", "README", "run.command"]) {
    const path = join(project, name);
    await writeFile(path, "plain fixture text");
    await assert.rejects(() => grants.resolve(path, "attach"));
    grants.noteReference({ path, name, text: "plain fixture text" });
    assert.equal(await grants.resolve(path, "attach"), path);
    assert.equal(await grants.resolve(path, "reveal"), path);
    await assert.rejects(() => grants.resolve(path));
    const reopened = new Grants();
    reopened.restore({
      projects: [{ folder: project }],
      chats: [{ turns: [{ files: [{ path, name, text: "plain fixture text" }] }] }],
    });
    assert.equal(await reopened.resolve(path, "reveal"), path);
    await assert.rejects(() => reopened.resolve(path));
    await rm(path);
    await assert.rejects(() => reopened.resolve(path, "reveal"));
  }
  await assert.rejects(() => grants.resolve(project, "attach"));
});
test("case-variant fields inside attachments never skip path checks", () => {
  const base = { id: "view-check", method: "chat.send" };
  for (const file of [
    { Path: "bad" },
    { pAth: "bad" },
    { path: "ok", PATH: "bad" },
    { name: "demo", text: "x", extra: true },
    ["bad"],
  ])
    assert.equal(isPacket({ ...base, params: { files: [file] } }), false);
  assert.equal(isPacket({ ...base, params: { files: [{ name: "text", path: "ok", text: "hello" }] } }), true);
});
