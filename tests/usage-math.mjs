// Run with node tests/usage-math.mjs. Bundle in memory, without building the desktop app.
import assert from "node:assert/strict";
import { test } from "node:test";
import { build } from "esbuild";

const { outputFiles } = await build({ entryPoints: ["ui/usage-math.ts"], bundle: true, format: "esm", write: false });
const { usageRows, filterRows, summarize, trend, accountKey, workspaceKey, dayKey, daysEnding } =
  await import("data:text/javascript;base64," + Buffer.from(outputFiles[0].contents).toString("base64"));

const at = new Date(2026, 11, 28, 0, 1).getTime();
const yesterday = new Date(2026, 11, 27, 23, 59).getTime();
const personal = { route: "codex", model: "suggested", accountID: "a" };
const work = { route: "deepseek", model: "fast", accountID: "b", executor: "codex" };
const local = { route: "deepseek", model: "fast" };

const chats = [
  {
    id: "chat", projectID: "project", workspaceID: "secondary",
    turns: [{
      id: "first", at: yesterday,
      replies: [
        {
          status: "done", target: personal, at, modelUsed: "actual", inputTokens: 100, outputTokens: 30,
          metrics: { requests: 1, cacheRead: 80, cacheWrite: 5, uncached: 15, pairedInput: 100, pairedRead: 80, durationMS: 1500,
            firstTokenMS: 500, modelMS: 1150, costUSD: 0.01 },
        },
        { status: "failed", target: work, inputTokens: 60, metrics: { requests: 2, durationMS: 2400 } },
      ],
      judge: { status: "done", at, target: work, inputTokens: 300, outputTokens: 45,
        metrics: { requests: 1, cacheRead: 90, pairedInput: 300, pairedRead: 90, durationMS: 4500, firstTokenMS: 1500, costUSD: 0 } },
      extraJudges: [{ status: "stopped", at, target: local, metrics: { requests: 1, inputKnown: true, outputKnown: true } }],
      priorUsage: [
        { target: personal, at: yesterday, inputTokens: 10, outputTokens: 2, metrics: { requests: 2, costUSD: 0.015 } },
        { target: local, at, review: true, inputTokens: 20, metrics: { requests: 1, partial: true, cacheRead: 5 } },
      ],
    }],
  },
  { id: "old", projectID: "other", turns: [{
    id: "second", at, replies: [{ status: "done", target: local, outputTokens: 7 }],
    requestedJudge: personal, extraRequested: [work],
  }] },
];
const rows = usageRows(chats);

test("one user question per turn, successful replies and actual requests counted separately", () => {
  assert.equal(rows.length, 7);
  const totals = summarize(rows);
  assert.deepEqual([totals.chats, totals.questions, totals.answers, totals.reviews, totals.requests], [2, 2, 2, 1, 8]);
  assert.deepEqual([totals.input, totals.output, totals.tokens], [490, 84, 574]);
  assert.deepEqual([totals.read, totals.write, totals.uncached, totals.unsplit], [175, 5, 15, 295]);
  assert.equal(totals.cost, 0.025);
  assert.equal(totals.partial, true);
  assert.equal(totals.hitRate, 170 / 400); // paired samples only, weighted by input
  assert.deepEqual([totals.duration, totals.model, totals.control], [8400, 1150, 350]);
  assert.deepEqual([totals.avgDuration, totals.avgModel, totals.avgControl], [2800, 1150, 350]);
  assert.equal(totals.first, 1000);
  assert.equal(totals.speed, 75 / 4); // 75 tokens total across 1s and 3s after first content
});

test("inclusive local dates, later retries and exact ownership", () => {
  const range = daysEnding(1, at);
  assert.deepEqual(range, { from: "2026-12-28", to: "2026-12-28" });
  assert.equal(daysEnding(7, new Date(2027, 0, 2, 4).getTime()).from, "2026-12-27");
  const fresh = summarize(filterRows(rows, range), range);
  assert.deepEqual([fresh.chats, fresh.questions, fresh.answers, fresh.reviews, fresh.tokens], [2, 1, 2, 1, 502]);
  const older = summarize(filterRows(rows, { to: dayKey(yesterday) }));
  assert.deepEqual([older.chats, older.questions, older.requests, older.tokens], [1, 1, 4, 72]);
  const key = workspaceKey(chats[0]);
  assert.notEqual(workspaceKey(chats[1]), workspaceKey({ projectID: "project" }));
  const match = { project: "project", workspace: key, platform: "codex", account: accountKey(work),
    model: "fast", chat: "chat", ...range };
  assert.deepEqual(filterRows(rows, match).map(row => row.review), [true]);
  assert.equal(filterRows(rows, { ...match, workspace: workspaceKey(chats[1]) }).length, 0);
  assert.equal(filterRows(rows, { ...match, platform: "fewpeers" }).length, 0);
  assert.equal(filterRows(rows, { ...match, project: "other" }).length, 0);
  assert.equal(filterRows(rows, { ...match, account: accountKey(personal) }).length, 0);
  assert.equal(filterRows(rows, { ...match, chat: "old" }).length, 0);
  assert.equal(filterRows(rows, { model: "actual" }).length, 1);
  assert.equal(filterRows(rows, { model: "suggested" }).length, 1);
  assert.equal(filterRows(rows, { platform: "fewpeers" }).length, 3);
  assert.equal(summarize(filterRows(rows, { account: accountKey(local) })).tokens, 27);
});

test("an unmetered failure retried tomorrow keeps the question in today's filtered chat", () => {
  const chat = { id: "retry", projectID: "project", workspaceID: "secondary", turns: [{
    id: "original", at: yesterday, replies: [{
      target: work, at, status: "done", modelUsed: "actual", inputTokens: 80, outputTokens: 20,
      metrics: { requests: 2, cacheRead: 40, durationMS: 200, firstTokenMS: 50, modelMS: 180, costUSD: 0.05 },
    }],
  }] };
  const attempts = usageRows([chat]);
  const original = daysEnding(1, yesterday);
  const match = { ...original, project: chat.projectID, workspace: workspaceKey(chat), chat: chat.id,
    platform: "codex", account: accountKey(work), model: "actual" };
  const selected = filterRows(attempts, match);
  const question = summarize(selected, original);
  assert.deepEqual([question.chats, question.questions, question.answers, question.reviews], [1, 1, 0, 0]);
  assert.deepEqual(question, { ...summarize([]), chats: 1, questions: 1 });
  assert.deepEqual(summarize(selected), question);
  assert.equal(trend(selected, original).some(point => point.tokens !== undefined), false);
  assert.deepEqual(trend(selected, {}), []);
  for (const other of [{ project: "other" }, { workspace: "project:" }, { chat: "other" },
    { platform: "fewpeers" }, { account: accountKey(local) }, { model: "fast" }, daysEnding(1, at + 86400000)]) {
    assert.equal(filterRows(attempts, { ...match, ...other }).length, 0);
  }
  const retry = summarize(filterRows(attempts, daysEnding(1, at)));
  assert.deepEqual([retry.chats, retry.questions, retry.answers, retry.requests, retry.tokens, retry.cost],
    [1, 0, 1, 2, 100, 0.05]);
  const both = daysEnding(2, at);
  assert.deepEqual(summarize(filterRows(attempts, both)), { ...retry, questions: 1 });
  assert.deepEqual(trend(attempts, both).map(point => point.tokens), [undefined, 100]);
});

test("multiple retries and reviewers count one original question per matching group", () => {
  const first = new Date(2026, 11, 26, 8).getTime();
  const attempts = usageRows([{ id: "multi", projectID: "project", turns: [{
    id: "original", at: first, replies: [{ target: personal, at, status: "done", inputTokens: 100, metrics: { requests: 1 } }],
    priorUsage: [
      { target: personal, at: yesterday, inputTokens: 10, metrics: { requests: 1 } },
      { target: personal, at: yesterday, inputTokens: 5, metrics: { requests: 2 } },
      { target: work, at: yesterday, review: true, inputTokens: 40, metrics: { requests: 1 } },
    ],
    judge: { target: work, at, status: "done", inputTokens: 60, metrics: { requests: 1 } },
  }] }]);
  function counts(range, filters = {}) {
    const selected = filterRows(attempts, { ...range, ...filters });
    const totals = summarize(selected);
    assert.deepEqual(summarize(selected, range), totals);
    return [totals.chats, totals.questions, totals.answers, totals.reviews, totals.requests, totals.tokens];
  }
  for (const filters of [{}, { account: accountKey(personal) }, { account: accountKey(work) }]) {
    assert.deepEqual(counts(daysEnding(1, first), filters), [1, 1, 0, 0, undefined, undefined]);
  }
  assert.deepEqual(counts(daysEnding(1, yesterday)), [1, 0, 0, 0, 4, 55]);
  assert.deepEqual(counts(daysEnding(1, at)), [1, 0, 1, 1, 2, 160]);
  assert.deepEqual(counts(daysEnding(2, yesterday), { account: accountKey(personal) }), [1, 1, 0, 0, 3, 15]);
  assert.deepEqual(counts(daysEnding(2, at), { model: "fast" }), [1, 0, 0, 1, 2, 100]);
  assert.deepEqual(counts(daysEnding(3, at)), [1, 1, 1, 1, 6, 215]);
});

function one(reply) {
  return summarize(usageRows([{ projectID: "p", id: "c", turns: [{ id: "q", at, replies: [
    { target: local, status: "failed", ...reply },
  ] }] }]));
}

test("known zero, missing data and partial input remain distinct", () => {
  for (const totals of [one({}), one({ metrics: {} }), summarize([])]) {
    for (const field of ["tokens", "input", "output", "read", "write", "uncached", "cost", "hitRate",
      "duration", "first", "speed", "model", "control", "requests", "avgDuration", "avgModel", "avgControl"]) assert.equal(totals[field], undefined, field);
  }
  const zero = one({ metrics: { inputKnown: true, outputKnown: true, costUSD: 0, cacheRead: 0, cacheWrite: 0 } });
  assert.deepEqual([zero.tokens, zero.input, zero.output, zero.cost, zero.read, zero.write], [0, 0, 0, 0, 0, 0]);
  assert.equal(zero.hitRate, undefined);
  const cacheZero = one({ metrics: { cacheRead: 0 } });
  assert.deepEqual([cacheZero.read, cacheZero.input, cacheZero.tokens], [0, undefined, undefined]);
  const inputOnly = one({ inputTokens: 9 });
  assert.deepEqual([inputOnly.tokens, inputOnly.unsplit, inputOnly.output, inputOnly.read], [9, 9, undefined, undefined]);
  const partsOnly = one({ metrics: { cacheRead: 9, cacheWrite: 3, partial: true }, outputTokens: 4 });
  assert.deepEqual([partsOnly.input, partsOnly.tokens, partsOnly.hitRate], [12, 16, undefined]);
  const partial = one({ inputTokens: 80, outputTokens: 22, metrics: { cacheRead: 30, partial: true,
    durationMS: 600, firstTokenMS: 200, requests: 2 } });
  assert.deepEqual([partial.tokens, partial.read, partial.unsplit, partial.hitRate, partial.speed],
    [102, 30, 50, undefined, undefined]);
});

test("invalid breakdown and inconsistent timer cannot produce a rate", () => {
  const totals = one({ inputTokens: 50, outputTokens: 20, metrics: {
    cacheRead: 45, cacheWrite: 8, durationMS: 800, firstTokenMS: 800, modelMS: 810 } });
  assert.deepEqual([totals.input, totals.tokens, totals.unsplit], [50, 70, 50]);
  assert.deepEqual([totals.hitRate, totals.speed, totals.control], [undefined, undefined, undefined]);
  const older = one({ inputTokens: 50, outputTokens: 20, metrics: { cacheRead: 0, pairedInput: 50, durationMS: 800 } });
  assert.equal(older.hitRate, 0);
  assert.equal(older.speed, undefined);
});

test("partial totals cannot prove a match, even if the subtotals happen to agree", () => {
  for (const inputTokens of [80, 20]) {
    const totals = one({ inputTokens, metrics: { requests: 2, partial: true, cacheRead: 80 } });
    assert.deepEqual([totals.input, totals.read, totals.hitRate, totals.cost], [inputTokens, inputTokens < 80 ? undefined : 80, undefined, undefined]);
  }
  const complete = one({ inputTokens: 100, metrics: { requests: 2, cacheRead: 40, uncached: 60, pairedInput: 100, pairedRead: 40 } });
  assert.equal(complete.hitRate, 0.4);
  const single = one({ inputTokens: 100, metrics: { requests: 1, partial: true, cacheRead: 40, uncached: 60, pairedInput: 100, pairedRead: 40 } });
  assert.equal(single.hitRate, 0.4);
  const noPair = one({ inputTokens: 100, metrics: { requests: 1, cacheRead: 40, uncached: 60 } });
  assert.equal(noPair.hitRate, undefined);
  const invalid = one({ inputTokens: 20, metrics: { requests: 1, partial: true, cacheRead: 80 } });
  assert.deepEqual([invalid.input, invalid.read, invalid.hitRate], [20, undefined, undefined]);
});

test("only cache reads and input from the same requests contribute to the rate", () => {
  const partial = { requests: 2, partial: true, inputKnown: true, cacheRead: 80, unpairedRead: 80 };
  for (const inputTokens of [0, 20, 80, 100]) {
    const totals = one({ inputTokens, metrics: partial });
    assert.deepEqual([totals.input, totals.tokens, totals.read, totals.unsplit, totals.hitRate],
      [inputTokens, inputTokens, 80, inputTokens, undefined]);
  }
  const mixed = { target: local, at, inputTokens: 170, outputTokens: 30, metrics: {
    requests: 4, partial: true, inputKnown: true, cacheRead: 110, cacheWrite: 11, uncached: 125,
    pairedInput: 150, pairedRead: 30, unpairedRead: 80, unpairedWrite: 7, unpairedUncached: 9, durationMS: 1400, modelMS: 1100,
  } };
  const totals = one(mixed);
  assert.deepEqual([totals.input, totals.tokens, totals.read, totals.write, totals.uncached, totals.unsplit],
    [170, 200, 110, 11, 125, 20]);
  assert.deepEqual([totals.hitRate, totals.control, totals.cost], [30 / 150, 300, undefined]);
  const zero = { target: local, status: "done", inputTokens: 50,
    metrics: { cacheRead: 0, uncached: 50, pairedInput: 50, partial: true } };
  assert.equal(one(zero).hitRate, 0);
  const attempts = usageRows([{ id: "mixed", turns: [{ id: "q", at, replies: [zero], priorUsage: [mixed] }] }]);
  assert.equal(summarize(attempts).hitRate, 30 / 200);
  assert.equal(trend(attempts, daysEnding(1, at))[0].tokens, 250);
});

test("trend uses the same subtotals, including days with no measurements", () => {
  const daily = trend(rows, daysEnding(3, at));
  assert.deepEqual(daily.map(point => point.tokens), [undefined, 72, 502]);
  const range = daysEnding(1, at);
  const hourly = trend(filterRows(rows, range), range);
  assert.equal(hourly.length, 24);
  assert.equal(hourly[0].tokens, 502);
  assert.equal(trend(rows, {}).reduce((total, point) => total + (point.tokens ?? 0), 0), 574);
});

test("day boundaries include both endpoints and use local dates across clock changes", () => {
  const start = new Date(2026, 2, 7, 23, 59, 59, 999).getTime();
  const finish = new Date(2026, 2, 9, 0, 0).getTime();
  const range = daysEnding(3, finish);
  assert.deepEqual(range, { from: "2026-03-07", to: "2026-03-09" });
  const values = [start, start + 1, finish].map(at => ({ day: dayKey(at), at, tokens: 9 }));
  assert.deepEqual(trend(values, range).map(point => point.tokens), [9, 9, 9]);
  assert.deepEqual(trend(values, { from: "2026-02-01", to: "2026-04-30" })
    .reduce((sum, bucket) => sum + (bucket.tokens ?? 0), 0), 27);
  assert.equal(dayKey(Number.MAX_SAFE_INTEGER), "");
  assert.deepEqual(trend(values, { from: "2026-03-01", to: "275760-09-13" }), []);
});

test("restoring yesterday's text never assigns today's failed review to yesterday's account or actual model", () => {
  for (const next of [local, work]) {
    const saved = { target: work, modelUsed: "first", status: "failed", at, text: "上次结果", displayOnly: true };
    const earlier = { target: work, modelUsed: "first", status: "failed", review: true,
      at: yesterday, inputTokens: 17, metrics: { requests: 1 } };
    const later = { target: next, modelUsed: "second", status: "failed", review: true,
      at, inputTokens: 29, metrics: { requests: 1 } };
    const entries = usageRows([{ id: "retry", turns: [{ id: "q", at: yesterday,
      replies: [{ target: personal, at: yesterday, status: "failed" }],
      judge: saved, priorUsage: [earlier, later] }] }]);
    const today = daysEnding(1, at);
    assert.equal(entries.length, 3); // Includes the unmetered reply.
    assert.equal(summarize(filterRows(entries, { ...today, model: "first" })).chats, 0);
    if (next !== work) assert.equal(filterRows(entries, { ...today, account: accountKey(work) }).length, 0);
    const selected = filterRows(entries, today);
    assert.deepEqual(selected.map(row => [row.model, row.status, row.input]), [["second", "failed", 29]]);
    assert.equal(summarize(entries).tokens, 46);
    assert.equal(summarize(entries).requests, 2);
    assert.equal(summarize(entries).questions, 1);
  }
});

test("coverage counts executions with reported fields, preserving explicit zero through JSON", () => {
  const absent = one({ metrics: { durationMS: 700 } });
  const zero = one({ metrics: { durationMS: 700, requestsKnown: true, modelMSKnown: true, cacheRead: 0 } });
  assert.deepEqual([absent.requests, absent.model, absent.read, absent.control], [undefined, undefined, undefined, undefined]);
  assert.deepEqual([zero.requests, zero.model, zero.read, zero.control], [0, 0, 0, 700]);
  assert.deepEqual(zero.coverage, { attempts: 1, requests: 1, requestSubtotals: 0, model: 1, read: 1, write: 0 });
  assert.deepEqual(summarize(rows).coverage, { attempts: 7, requests: 6, requestSubtotals: 0, model: 1, read: 3, write: 1 });
  const question = filterRows([rows[0]], daysEnding(1, yesterday));
  assert.deepEqual(summarize(question).coverage, { attempts: 0, requests: 0, requestSubtotals: 0, model: 0, read: 0, write: 0 });
});

test("request subtotals survive filtering without disguising missing calls or partial token coverage", () => {
  const target = { route: "grok", model: "draft" };
  const reply = { status: "done", target, inputTokens: 220, outputTokens: 12 };
  const reported = { requestsKnown: true, partial: true, requests: 3 };
  assert.equal(one({ ...reply, metrics: reported }).requestsPartial, false);
  for (const metrics of [{ ...reported, requestsPartial: true }, { ...reported, requestsPartial: true, partial: false }]) {
    const totals = one({ ...reply, metrics });
    assert.deepEqual([totals.requests, totals.requestsPartial, totals.coverage.requests, totals.coverage.requestSubtotals],
      [3, true, 0, 1]);
  }
  const attempts = usageRows([{ id: "mixed", turns: [{ id: "q", at, replies: [
    { ...reply, metrics: { ...reported, requestsPartial: true } },
    { ...reply, at: yesterday, metrics: { ...reported, requests: 5, requestsPartial: false } },
    { ...reply, metrics: { partial: true } },
  ] }] }]);
  const all = summarize(attempts);
  assert.deepEqual([all.requests, all.requestsPartial, all.coverage.requests, all.coverage.requestSubtotals],
    [8, true, 1, 1]);
  const exact = summarize(filterRows(attempts, daysEnding(1, yesterday)));
  assert.deepEqual([exact.requests, exact.requestsPartial, exact.partial], [5, false, true]);
  assert.equal(one({ ...reply, metrics: { requestsKnown: true, partial: true } }).requestsPartial, false);
  assert.equal(one({ ...reply, metrics: { partial: true } }).requests, undefined);
  assert.equal(summarize(rows).requestsPartial, true);
});

test("local login groups join a named account only for that exact verified identity", () => {
 const a = {route:"codex",loginID:"a".repeat(32)};
 const b = {route:"codex",loginID:"b".repeat(32)};
 const named = {route:"codex", accountID:a.loginID};
 assert.equal(accountKey(a),accountKey(named));
 assert.notEqual(accountKey(a),accountKey(b));
 assert.notEqual(accountKey(a),accountKey({route:"codex"}));
 assert.notEqual(accountKey(a),accountKey({...named,route:"gemini"}));
});
