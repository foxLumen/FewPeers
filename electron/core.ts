import { spawn, execFile, type ChildProcess, type ChildProcessWithoutNullStreams } from "node:child_process";
import { createInterface } from "node:readline";
import { join } from "node:path";
import { isObject, UserIssue, type Json } from "./policy";

// Keep model credentials and developer-only environment overrides out of
// the helpers. In particular do not bring API fallbacks into a subscription.
function helperEnvironment() {
  const env: NodeJS.ProcessEnv = {};
  for (const name of [
    "HOME",
    "LANG",
    "LOGNAME",
    "TMPDIR",
    "USER",
    "__CF_USER_TEXT_ENCODING",
    "CFFIXED_USER_HOME",
  ]) {
    if (process.env[name]) env[name] = process.env[name];
  }
  env.PATH = "/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin";
  return env;
}
const offline = () => new UserIssue("本地引擎连接已中断，请退出并重新打开 FewPeers。");

export class SystemHelpers {
  private readonly running = new Map<ChildProcess, Promise<void>>();
  private closing?: Promise<void>;

  constructor(private readonly binary: string) {}

  assertOpen() {
    if (this.closing) throw new UserIssue("窗口已关闭，操作已取消。");
  }

  async call(input: Json): Promise<Json> {
    this.assertOpen();
    const request = JSON.stringify(input) + "\n";
    const failed = new UserIssue("系统操作未完成，请检查文件权限或钥匙串。");
    const output = await new Promise<string>((resolve, reject) => {
      const child = execFile(
        this.binary,
        [],
        { env: helperEnvironment(), timeout: 90000, maxBuffer: 8 * 1024 * 1024 },
        (error, data) => (error ? reject(failed) : resolve(data)),
      );
      // The request can fail (e.g. a broken stdin) before the process exits.
      const exited = new Promise<void>((done) => {
        child.once("close", () => {
          this.running.delete(child);
          done();
        });
      });
      this.running.set(child, exited);
      child.stdin?.on("error", () => reject(offline()));
      child.stdin?.end(request);
    });

    let value: unknown;
    try {
      value = JSON.parse(output);
    } catch {
      // Never echo credentials or filenames from a helper.
      throw failed;
    }
    if (!isObject(value)) throw failed;
    if (typeof value.error === "string") throw new UserIssue(value.error);
    return value;
  }

  close() {
    if (!this.closing) {
      // Give already submitted writes a shared grace period. Only signal our
      // own live children and still wait for their close events after killing.
      const force = setTimeout(() => {
        for (const child of this.running.keys()) {
          if (child.pid && child.exitCode === null && child.signalCode === null) child.kill("SIGKILL");
        }
      }, 1500);
      this.closing = Promise.all(this.running.values()).then(() => clearTimeout(force));
    }
    return this.closing;
  }
}

type Waiter = { ok: (data: unknown) => void; fail: (error: Error) => void; timer: NodeJS.Timeout };
export class CorePipe {
  private child: ChildProcessWithoutNullStreams;
  private exited: Promise<void>;
  private closed = false;
  private waiting = new Map<string, Waiter>();
  private seq = 0;
  private notify: (event: Json) => void;
  constructor(dir: string, notify: (event: Json) => void) {
    this.notify = notify;
    this.child = spawn(join(dir, "FewPeersCore"), [], { cwd: dir, env: helperEnvironment(), stdio: "pipe" });
    this.child.stderr.resume();
    this.child.stdin.on("error", () => this.fail());
    this.child.on("error", () => this.fail());
    this.exited = new Promise((done) =>
      this.child.once("close", () => {
        this.fail();
        done();
      }),
    );
    createInterface({ input: this.child.stdout }).on("line", (line) => {
      let packet;
      try {
        packet = JSON.parse(line);
      } catch {
        this.fail();
        return;
      }
      if (packet?.event) {
        this.notify(packet.event);
        return;
      }
      const pending = this.waiting.get(packet?.id);
      if (!pending) return;
      this.waiting.delete(packet.id);
      clearTimeout(pending.timer);
      if (packet.error) pending.fail(new UserIssue(packet.error));
      else pending.ok(packet.result);
    });
  }
  private fail() {
    for (const pending of this.waiting.values()) {
      clearTimeout(pending.timer);
      pending.fail(offline());
    }
    this.waiting.clear();
    if (!this.closed) this.notify({ kind: "fatal", error: offline().message });
    this.closed = true;
  }
  async call(method: string, params: Json): Promise<unknown> {
    if (this.closed) throw offline();
    if (this.waiting.size > 120) throw new UserIssue("本地引擎正在处理请求，请稍后再试。");
    const id = "host-" + ++this.seq;
    const data = JSON.stringify({ id, method, params }) + "\n";
    if (Buffer.byteLength(data) >= (method === "chat.send" ? 14 : method === "pictures.validate" ? 6 : 4) * 1024 * 1024) throw new UserIssue("内容过长，请分成几次发送。");
    return new Promise((ok, fail) => {
      const timer = setTimeout(() => {
        // A timed out acknowledgement is not proof that a mutation failed.
        // Hold it until acceptance, rejection or the end of this core process.
        if (
          ![
            "snapshot",
            "models.list",
            "connection.probe",
            "account.validate",
            "account.details",
            "pictures.read",
            "pictures.validate",
            "files.list",
            "files.read",
            "files.reference",
            "history.list",
            "history.preview",
          ].includes(method)
        ) {
          this.notify({ kind: "error", error: "操作仍在处理中，收到结果前请不要重复提交。" });
          return;
        }
        this.waiting.delete(id);
        fail(new UserIssue("操作用时较长，请核对当前状态。没有自动重发。"));
      }, 50000);
      this.waiting.set(id, { ok, fail, timer });
      this.child.stdin.write(data, (error) => {
        if (error) this.fail();
      });
    });
  }
  async close() {
    this.closed = true;
    this.child.stdin.end();
    const force = setTimeout(() => this.child.kill("SIGKILL"), 5500);
    await this.exited;
    clearTimeout(force);
  }
}
