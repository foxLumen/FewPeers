import { test } from "node:test";
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { mkdir, mkdtemp, realpath, rm, symlink } from "node:fs/promises";
import { join } from "node:path";
import { tmpdir } from "node:os";
import { projectWorktrees, folderStart } from "../electron/worktrees.ts";

test("only inspect authorized project roots, without granting any additional directories", async (t) => {
  const dir = await realpath(await mkdtemp(join(tmpdir(), "fp-project-git-")));
  t.after(() => rm(dir, { recursive: true, force: true }));
  const repo = join(dir, "本地 项目"),
    other = join(dir, "other"),
    linked = join(dir, "工作区 2");
  await mkdir(repo);
  await mkdir(other);
  const git = (...args) =>
    execFileSync("/usr/bin/git", ["-c", "core.hooksPath=/dev/null", "-C", repo, ...args], {
      env: { PATH: "/usr/bin:/bin", GIT_CONFIG_NOSYSTEM: "1", GIT_CONFIG_GLOBAL: "/dev/null" },
    });
  git("init", "-q", "-b", "main");
  git(
    "-c",
    "user.name=Test",
    "-c",
    "user.email=test@example.invalid",
    "commit",
    "-q",
    "--allow-empty",
    "-m",
    "test",
  );
  git("worktree", "add", "-q", "-b", "feature/show", linked);
  const roots = new Set([repo, other]);
  assert.deepEqual(await projectWorktrees(roots, linked), []);
  assert.deepEqual(await projectWorktrees(roots, other), []);
  assert.deepEqual(await projectWorktrees(roots, repo), [
    { path: repo, branch: "main" },
    { path: linked, branch: "feature/show" },
  ]);
  assert.equal(await folderStart(roots, repo, other), repo);
  assert.equal(await folderStart(roots, repo, linked), linked);
  assert.equal(await folderStart(roots, linked, repo), undefined);
  assert.deepEqual([...roots], [repo, other]);
  const alias = join(dir, "link");
  await symlink(repo, alias);
  roots.add(alias);
  assert.deepEqual(await projectWorktrees(roots, alias), []);
});
