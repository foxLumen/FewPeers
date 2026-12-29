import { test } from "node:test";
import { strict as assert } from "node:assert";
import { tmpdir } from "node:os";
import { setTimeout as delay } from "node:timers/promises";
import { join } from "node:path";
import { readFile, writeFile, mkdtemp, rm } from "node:fs/promises";
import { Login, loginPlan } from "../electron/login.ts";

test("only supported browser sign-ins can start and receive no API keys", async (t) => {
  for (const route of [null, "__proto__", "toString", "pi", "deepseek", "codex/../x", "codex --with-api-key"])
    assert.equal(loginPlan(route), undefined);
  assert.deepEqual(loginPlan("grok"), { bin: "grok", args: ["--no-auto-update", "login", "--oauth"] });
  assert.deepEqual(loginPlan("antigravity"), { bin: "agy", args: ["login"] });
  const dir = await mkdtemp(join(tmpdir(), "fp-sign-in-"));
  t.after(() => rm(dir, { force: true, recursive: true }));
  await writeFile(
    join(dir, "codex"),
    '#!/bin/sh\necho "$@" > invoked\ntest -z "$OPENAI_API_KEY$ANTHROPIC_API_KEY$GOOGLE_API_KEY"\n',
    { mode: 0o700 },
  );
  const session = new Login();
  await session.run("codex", dir, [dir]);
  assert.equal((await readFile(join(dir, "invoked"), "utf8")).trim(), "login");
  await assert.rejects(session.run("evil", dir, [dir]));
  await assert.rejects(session.run("grok", dir, [dir]));
});
test("sign-in in progress can be cancelled and will not run twice", async (t) => {
  const dir = await mkdtemp(join(tmpdir(), "fp-sign-in-"));
  t.after(() => rm(dir, { force: true, recursive: true }));
  await writeFile(join(dir, "agy"), "#!/bin/sh\nexec /bin/sleep 25\n", { mode: 0o700 });
  const session = new Login();
  const running = session.run("antigravity", dir, [dir]);
  await assert.rejects(session.run("antigravity", dir, [dir]));
  session.cancel();
  await assert.rejects(running);
});

function alive(pid) {
  try {
    process.kill(pid, 0);
    return true;
  } catch (err) {
    if (err.code === "ESRCH") return false;
    throw err;
  }
}

// A login helper may leave a worker behind even after the helper exits.
// Both run in a new process group. Never signal the test's own group.
async function loginTree(t, mode) {
  const dir = await mkdtemp(join(tmpdir(), "fp-login-tree-"));
  t.after(() => rm(dir, { force: true, recursive: true }));
  await writeFile(
    join(dir, "codex"),
    `#!/bin/sh
${mode === "resistant" ? "trap '' TERM" : ""}
( trap '' TERM HUP; echo ready > ready; exec /bin/sleep 12 ) &
echo "$$ $!" > pids
while [ ! -s ready ]; do /bin/sleep 0.01; done
echo go > started
${mode === "success" ? "exit 0" : "exec /bin/sleep 12"}
`,
    { mode: 0o700 },
  );
  const session = new Login();
  const run = () => session.run("codex", dir, [dir]);
  const result = run().then(
    () => "completed",
    () => "cancelled",
  );
  for (let n = 0; n < 500; n++) {
    if (await readFile(join(dir, "started"), "utf8").catch(() => "")) break;
    await delay(10);
  }
  assert.equal((await readFile(join(dir, "started"), "utf8")).trim(), "go");
  const [leader, worker] = (await readFile(join(dir, "pids"), "utf8")).trim().split(" ").map(Number);
  assert.ok(leader > 1 && worker > 1 && leader !== worker);
  t.after(() => {
    if (alive(-leader)) process.kill(-leader, "SIGKILL");
  });
  const gone = () => {
    assert.equal(alive(leader), false, "login helper still running");
    assert.equal(alive(worker), false, "login worker still running");
  };
  return { session, run, result, leader, gone };
}

test("normal login completion also retires the worker", async (t) => {
  const { result, gone } = await loginTree(t, "success");
  assert.equal(await result, "completed");
  gone();
});

test("cancelling cleans up a resistant worker after its parent exits", async (t) => {
  const { session, result, gone } = await loginTree(t, "cancel");
  session.cancel();
  session.cancel();
  assert.equal(await result, "cancelled");
  gone();
});

test("closing waits for resistant login helpers, is idempotent and disables new logins", async (t) => {
  const { session, run, result, gone } = await loginTree(t, "resistant");
  const started = Date.now();
  const closing = session.close();
  await assert.rejects(run(), /busy or invalid/);
  await Promise.all([closing, session.close()]);
  assert.ok(Date.now() - started < 3500, "login shutdown exceeded its deadline");
  gone();
  assert.equal(await result, "cancelled");
  await assert.rejects(run(), /busy or invalid/);
  await session.close();
});

test("a failed spawn releases the login slot and close works when idle", async (t) => {
  const dir = await mkdtemp(join(tmpdir(), "fp-login-start-"));
  t.after(() => rm(dir, { force: true, recursive: true }));
  const session = new Login();
  const run = () => session.run("codex", dir, [dir]);
  await writeFile(join(dir, "codex"), "#!/nonexistent-fewpeers-fixture\n", { mode: 0o700 });
  await assert.rejects(run());
  await writeFile(join(dir, "codex"), "#!/bin/sh\nexit 0\n");
  await run();
  await session.close();
  await assert.rejects(run(), /busy or invalid/);
});

test("a transient EPERM checking the group is not evidence of shutdown", async (t) => {
  const { session, result, leader, gone } = await loginTree(t, "cancel");
  const kill = process.kill.bind(process);
  let probes = 0;
  t.mock.method(process, "kill", (pid, signal) => {
    if (pid === -leader && signal === 0 && ++probes === 1) {
      throw Object.assign(new Error("group still exiting"), { code: "EPERM" });
    }
    return kill(pid, signal);
  });
  session.cancel();
  assert.equal(await result, "cancelled");
  assert.ok(probes >= 2);
  gone();
});
