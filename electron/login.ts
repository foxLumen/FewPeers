import { spawn, type ChildProcess } from "node:child_process";
import { join } from "node:path";
import { statSync } from "node:fs";
import { homedir } from "node:os";
import { setTimeout as delay } from "node:timers/promises";

// Only official login subcommands, never arguments or URLs supplied by a page.
export function loginPlan(route: unknown) {
  switch (route) {
    case "codex":
      return { bin: "codex", args: ["login"] };
    case "antigravity":
      return { bin: "agy", args: ["login"] };
    case "cursor":
      return { bin: "cursor-agent", args: ["login"] };
    case "grok":
      return { bin: "grok", args: ["--no-auto-update", "login", "--oauth"] };
  }
}
const lookup = (home: string) => [
  "/opt/homebrew/bin",
  "/usr/local/bin",
  "/usr/bin",
  "/bin",
  "/usr/sbin",
  "/sbin",
  ...[".local/bin", ".npm-global/bin", ".grok/bin", ".bun/bin", ".volta/bin", "Library/pnpm"].map((p) =>
    join(home, p),
  ),
];

// A detached Unix child leads a group. Its helpers may survive its exit, so
// signal the original group even when the child already has an exit status.
function signal(child: ChildProcess, action: "SIGTERM" | "SIGKILL" | 0) {
  if (!child.pid || child.pid <= 1) return false;
  try {
    if (process.platform !== "win32") return process.kill(-child.pid, action);
    return child.exitCode === null && child.signalCode === null && child.kill(action);
  } catch (error) {
    // Darwin can report EPERM while a signalled group is still exiting.
    // Only ESRCH confirms that no process remains.
    return action === 0 && (error as NodeJS.ErrnoException).code !== "ESRCH";
  }
}

export class Login {
  private active?: { cancel: () => void; done: Promise<boolean> };
  private closed = false;

  cancel() {
    this.active?.cancel();
  }

  async close(): Promise<void> {
    this.closed = true;
    this.cancel();
    await this.active?.done;
  }

  async run(route: unknown, home = homedir(), paths?: string[]) {
    const plan = loginPlan(route);
    if (!plan || this.closed || this.active) throw Error("busy or invalid");
    const dirs = paths ?? lookup(home);
    if (!paths && route === "codex") dirs.push("/Applications/Codex.app/Contents/Resources");
    const cmd = dirs
      .map((d) => join(d, plan.bin))
      .find((path) => {
        try {
          const f = statSync(path);
          return f.isFile() && (f.mode & 0o111) !== 0;
        } catch {
          return false;
        }
      });
    if (!cmd) throw Error("missing");
    const env: NodeJS.ProcessEnv = {
      HOME: home,
      PATH: dirs.join(":"),
      LANG: "en_US.UTF-8",
      TERM: "dumb",
      NO_COLOR: "1",
    };
    for (const k of ["TMPDIR", "USER", "LOGNAME", "__CF_USER_TEXT_ENCODING"])
      if (process.env[k]) env[k] = process.env[k];
    // The program opens its browser. OAuth messages and tokens are never
    // parsed, printed, copied or sent to the renderer by FewPeers.
    const child = spawn(cmd, plan.args, {
      env,
      cwd: home,
      stdio: "ignore",
      detached: true,
      shell: false,
    });
    let stopping = false;
    let timer: NodeJS.Timeout;
    let cancel!: () => void;
    const exited = new Promise<boolean>((resolve) => {
      child.once("error", () => resolve(false));
      child.once("close", (code) => resolve(code === 0 && !stopping));
      cancel = () => {
        if (stopping) return;
        stopping = true;
        clearTimeout(timer);
        signal(child, "SIGTERM");
        timer = setTimeout(() => resolve(false), 1000);
      };
      timer = setTimeout(cancel, 240000);
    });
    const done = exited.then(async (success) => {
      stopping = true;
      clearTimeout(timer);
      // Reap survivors now, never via a delayed kill after releasing this login.
      signal(child, "SIGKILL");
      // A group can disappear before Node reaps the leader. Wait for both
      // without keeping shutdown open indefinitely on an OS error.
      for (let i = 0; child.pid && i < 50; i++) {
        if ((child.exitCode !== null || child.signalCode !== null) && !signal(child, 0)) break;
        await delay(10);
      }
      child.unref();
      return success;
    });
    this.active = { cancel, done };
    try {
      if (!(await done)) throw Error("cancelled");
    } finally {
      this.active = undefined;
    }
  }
}
