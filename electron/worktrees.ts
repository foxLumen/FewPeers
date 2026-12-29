import { execFile } from "node:child_process";
import { lstat, realpath } from "node:fs/promises";
import { dirname, isAbsolute, join } from "node:path";
import { promisify } from "node:util";

const run = promisify(execFile);
type Checkout = { path: string; branch: string };

// The list is a hint for the native picker. A repository-controlled path
// never becomes a file grant unless the user confirms a directory there.
export async function projectWorktrees(roots: Set<string>, folder: unknown): Promise<Checkout[]> {
  if (typeof folder !== "string" || !roots.has(folder)) return [];
  try {
    if ((await realpath(folder)) !== folder) return [];
    const marker = await lstat(join(folder, ".git"));
    if (!marker.isDirectory() && !marker.isFile()) return [];
    const { stdout } = await run(
      "/usr/bin/git",
      [
        "--no-optional-locks",
        "-c",
        "core.fsmonitor=false",
        "-c",
        "core.hooksPath=/dev/null",
        "-C",
        folder,
        "worktree",
        "list",
        "--porcelain",
        "-z",
      ],
      {
        env: {
          PATH: "/usr/bin:/bin",
          GIT_CONFIG_NOSYSTEM: "1",
          GIT_CONFIG_GLOBAL: "/dev/null",
          GIT_TERMINAL_PROMPT: "0",
          GIT_CEILING_DIRECTORIES: dirname(folder),
        },
        timeout: 3000,
        maxBuffer: 512 * 1024,
      },
    );
    const items = stdout.split("\0\0").flatMap((record) => {
      const [head, ...fields] = record.split("\0");
      if (!head.startsWith("worktree ") || fields.some((s) => s === "bare" || s.startsWith("prunable")))
        return [];
      const path = head.slice("worktree ".length);
      if (!isAbsolute(path) || /[\p{Cc}\p{Cf}]/u.test(path)) return [];
      const branch = fields.find((s) => s.startsWith("branch refs/heads/"))?.slice("branch refs/heads/".length);
      return [{ path, branch: branch || "分离 HEAD" }];
    });
    return items.some((item) => item.path === folder) ? items : [];
  } catch {
    // Non-Git directories and systems without Git remain usable.
    return [];
  }
}

export async function folderStart(roots: Set<string>, folder: unknown, worktree: unknown) {
  if (typeof folder !== "string" || !roots.has(folder)) return;
  if (typeof worktree === "string") {
    const items = await projectWorktrees(roots, folder);
    if (items.some((item) => item.path === worktree)) return worktree;
  }
  return folder;
}
