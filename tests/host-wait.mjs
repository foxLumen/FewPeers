import { test } from "node:test";
import assert from "node:assert/strict";
import { transform } from "esbuild";
import { readFile } from "node:fs/promises";
import { runInNewContext } from "node:vm";
const source = await transform(await readFile("ui/transport.ts", "utf8"), { loader: "ts", format: "cjs" });
function host() {
  let now = 0,
    id = 0;
  const pending = new Map();
  const sent = [];
  const window = {
    fewpeers: {
      receive: (cb) => {
        window.deliver = cb;
      },
      postMessage: (p) => sent.push(p),
    },
    setTimeout: (cb, ms) => {
      pending.set(++id, { at: now + ms, cb });
      return id;
    },
  };
  const module = { exports: {} };
  runInNewContext(source.code, { module, window, crypto, clearTimeout: (n) => pending.delete(n), Map, Set });
  return {
    request: module.exports.request,
    sent,
    advance: (ms) => {
      now += ms;
      for (const [n, { at, cb }] of pending) {
        if (at <= now) {
          pending.delete(n);
          cb();
        }
      }
    },
    deliver: window.deliver,
  };
}
for (const method of ["chat.send", "extension.probe", "key.set", "chat.retry", "chat.review", "native.login"]) {
  test(method + " keeps one pending action while waiting for the native host", async () => {
    const h = host();
    let value;
    const params = method === "chat.send" ? { permission: "full" } :
      method === "chat.review" ? { chatID: "chat", turnID: "turn", expectedReplies: ["answer"] } : {};
    const work = h.request(method, params).then(
      (r) => {
        value = r;
      },
      (e) => {
        value = e.message;
      },
    );
    h.advance(900000);
    await new Promise((resolve) => setImmediate(resolve));
    assert.equal(value, undefined);
    assert.equal(h.sent.length, 1);
    h.deliver({ id: h.sent[0].id, result: true });
    await work;
    h.deliver({ id: h.sent[0].id, error: "stale" });
    assert.equal(value, true);
  });
}
test("cancelling or losing the host always unlocks a pending action", async () => {
  const h = host();
  const cancelled = h.request("chat.send", { permission: "full" });
  h.deliver({ id: h.sent[0].id, error: "已取消，问题没有发送。" });
  await assert.rejects(cancelled, /已取消/);
  const pending = h.request("chat.send");
  h.deliver({ event: { kind: "fatal", error: "本地引擎已关闭" } });
  await assert.rejects(pending, /已关闭/);
  await assert.rejects(h.request("chat.send"), /已关闭/);
  assert.equal(h.sent.length, 2);
});
