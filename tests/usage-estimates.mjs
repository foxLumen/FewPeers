import assert from "node:assert/strict";
import { test } from "node:test";
import { build } from "esbuild";

const { outputFiles } = await build({
  stdin: {
    resolveDir: process.cwd(),
    contents: 'export * from "./ui/usage-estimates"; export * from "./ui/usage-math"; export * from "./ui/usage-price-references";',
  },
  bundle: true, format: "esm", write: false,
});
const { usageRows, filterRows, daysEnding, summarize, pricingKey, estimateRows, estimateRow, readPriceBook, priceReferences } =
  await import("data:text/javascript;base64," + Buffer.from(outputFiles[0].contents).toString("base64"));

const target = { route: "glm", model: "selected-alias", accountID: "fixture" };
const at = new Date(2026, 11, 28, 12).getTime();
const rates = { currency: "CNY", input: 2, read: 1, write: 3, output: 4 };
const standard = {
  status: "done", target, modelUsed: "actual-model", inputTokens: 100, outputTokens: 20,
  metrics: { inputKnown: true, outputKnown: true, cacheRead: 30, cacheWrite: 10, pairedInput: 100, pairedRead: 30, requests: 1 },
};
function attempts(replies) {
  return usageRows([{ id: "c", projectID: "p", turns: [{ id: "question", at, replies }] }]);
}
function single(reply, price = rates) {
  const [row] = attempts([{ ...standard, ...reply }]);
  return estimateRow(row, new Map([[pricingKey(row), price]]));
}

const emptyPriceBook = new Map();
const codexTarget = { route: "codex", model: "gpt-6.3-astra" };
const codexReceipt = {
  ...standard, target: codexTarget, modelUsed: codexTarget.model, inputTokens: 2000, outputTokens: 300,
  metrics: { requests: 1, cacheRead: 0, cacheWrite: 0, cacheReadUnverified: true, cacheWriteUnverified: true },
};

function automatic(reply, now = at) {
  const [row] = attempts([reply]);
  return estimateRow(row, emptyPriceBook, now);
}

test("matching public rates cover known output without assigning unverified cached input a price", () => {
  assert.deepEqual(automatic(codexReceipt), {
    currency: "USD", amount: 0.012, complete: false,
  });
  assert.equal(automatic({ ...codexReceipt, outputTokens: undefined }), undefined);
  assert.equal(automatic({ ...codexReceipt, modelUsed: "gpt-6.3-astra-unlisted" }), undefined);
  assert.equal(automatic({ ...codexReceipt, metrics: { ...codexReceipt.metrics, mixedModel: true } }), undefined);
});

test("known speed and context narrow the public price bounds", () => {
  const fast = { ...codexReceipt, target: { ...codexTarget, serviceTier: "priority" } };
  assert.deepEqual(automatic(fast), { currency: "USD", amount: 0.024, complete: false });
  assert.deepEqual(automatic({ ...fast, inputTokens: 272000 }), {
    currency: "USD", amount: 0.024, complete: false,
  });
  assert.deepEqual(automatic({ ...fast, inputTokens: 272001 }), {
    currency: "USD", amount: 0.036, complete: false,
  });
  assert.deepEqual(automatic({ ...fast, inputTokens: 300000, metrics: { ...fast.metrics, requests: 2 } }), {
    currency: "USD", amount: 0.024, maxAmount: 0.036, complete: false,
  });
  assert.deepEqual(automatic({ ...fast, metrics: { ...fast.metrics, partial: true } }), {
    currency: "USD", amount: 0.024, maxAmount: 0.036, complete: false,
  });
});

test("public ranges retain explicit fresh input and never price unsplit residual input", () => {
  const estimate = automatic({ ...codexReceipt, metrics: { requests: 1, cacheRead: 200, uncached: 1000 } });
  assert.deepEqual(estimate, {
    currency: "USD", amount: 0.02008, complete: false,
  });
});

test("known cache counts from another request can be priced separately from paired input", () => {
  const target = { route: "glm", model: "glm-5.4" };
  const estimate = automatic({ ...standard, target, modelUsed: target.model,
    metrics: { requests: 2, partial: true, cacheRead: 60, unpairedRead: 30, pairedInput: 100, pairedRead: 30, uncached: 70 },
  });
  assert.deepEqual(estimate, { currency: "CNY", amount: (70 * 8 + 60 * 2 + 20 * 28) / 1e6, complete: false });
});

test("manual prices override public ranges and totals aggregate by currency", () => {
  const [codex, deepseek] = attempts([codexReceipt, {
    ...standard, target: { route: "deepseek", model: "deepseek-flash" }, modelUsed: "deepseek-flash",
    inputTokens: undefined, outputTokens: 100000, metrics: { costUSD: 0.25 },
  }]);
  const saved = new Map([[pricingKey(codex), { currency: "CNY", input: 3, output: 10 }]]);
  assert.deepEqual(estimateRow(codex, saved), { currency: "CNY", amount: 0.009, complete: true });
  const combined = estimateRows([codex, deepseek], saved);
  assert.deepEqual([...combined.amounts].map(([currency, { amount, maxAmount }]) =>
    [currency, amount.toFixed(3), maxAmount.toFixed(3)]), [["CNY", "0.409", "0.809"]]);
  assert.deepEqual([...estimateRows([codex, deepseek], emptyPriceBook).amounts], [
    ["USD", { amount: 0.012, maxAmount: 0.012 }], ["CNY", { amount: 0.4, maxAmount: 0.8 }],
  ]);
  assert.equal(summarize([codex, deepseek]).cost, 0.25);
  assert.equal(summarize([codex, deepseek]).costPartial, true);
  assert.equal(summarize([deepseek]).costPartial, false);
});

test("the current effective Gemini reference rate applies to historical records", () => {
  const reply = {
    ...standard, at, target: { route: "gemini", model: "gemini-4-neon" }, modelUsed: "gemini-4-neon",
  };
  assert.deepEqual(automatic(reply, Date.parse("2027-01-11T00:00:00Z")), {
    currency: "USD", amount: 0.0005145, complete: true,
  });
  assert.deepEqual(automatic(reply, Date.parse("2027-01-13T00:00:00Z")), {
    currency: "USD", amount: 0.000522, complete: true,
  });
});

test("billable input buckets are priced once and service-reported money remains independent", () => {
  const reply = { ...standard, metrics: { ...standard.metrics, costUSD: 0.02 } };
  const [row] = attempts([reply]);
  const amount = (60 * 2 + 30 + 10 * 3 + 20 * 4) / 1e6;
  assert.deepEqual(single(reply), { currency: "CNY", amount, complete: true });
  assert.equal(summarize([row]).cost, 0.02);
  assert.equal(summarize([row]).costPartial, false);
  const [preflight] = attempts([{ target, status: "failed", metrics: { requestsKnown: true } }]);
  assert.equal(summarize([row, preflight]).costPartial, false);
  assert.equal(summarize([row, preflight]).cost, 0.02);
});

test("a subtotal of provider charges does not downgrade a complete estimate", () => {
  const reply = { ...standard, modelUsed: "glm-5.4", outputTokens: 10,
    metrics: { ...standard.metrics, requests: 2, costUSD: 0.02, costPartial: true } };
  const result = summarize(attempts([reply]));
  assert.equal(result.costPartial, true);
  assert.equal(result.cost, 0.02);
  assert.equal(result.partial, false);
  assert.deepEqual(automatic(reply), { currency: "CNY", amount: 0.0009, complete: true });
});

test("a missing cache split can use a shared rate selected by the user", () => {
  const { cacheWrite, ...metrics } = standard.metrics;
  const result = single({ metrics }, { ...rates, write: undefined });
  const amount = (70 * 2 + 30 + 20 * 4) / 1e6;
  assert.deepEqual(result, { currency: "CNY", amount, complete: true });
  assert.deepEqual(single({ metrics }), {
    currency: "CNY", amount: (30 + 20 * 4) / 1e6, complete: false,
  });
});

test("unreported reads differ from explicit zero and unknown output", () => {
  const { cacheRead, pairedInput, pairedRead, ...metrics } = standard.metrics;
  assert.deepEqual(single({ metrics }), {
    currency: "CNY", amount: (10 * 3 + 20 * 4) / 1e6, complete: false,
  });
  assert.deepEqual(single({ metrics: { ...metrics, cacheRead: 0, pairedInput: 100 } }), {
    currency: "CNY", amount: (90 * 2 + 10 * 3 + 20 * 4) / 1e6, complete: true,
  });
  assert.deepEqual(single({ inputTokens: undefined, outputTokens: undefined,
    metrics: { inputKnown: true, outputKnown: true, requests: 1 } }), {
    currency: "CNY", amount: 0, complete: true,
  });
  assert.deepEqual(single({ outputTokens: undefined, metrics: { ...standard.metrics, outputKnown: false } }), {
    currency: "CNY", amount: (60 * 2 + 30 + 10 * 3) / 1e6, complete: false,
  });
});

test("partial aggregates use only measured parts and skip mixed model prices", () => {
  assert.deepEqual(single({ metrics: { ...standard.metrics, partial: true, requests: 2 } }), {
    currency: "CNY", amount: (30 + 10 * 3 + 20 * 4) / 1e6, complete: false,
  });
  assert.deepEqual(single({ inputTokens: 300,
    metrics: { ...standard.metrics, partial: true, pairedInput: 100, unsplitWithRead: 60 } }, { ...rates, write: undefined }), {
    currency: "CNY", amount: (70 * 2 + 30 + 20 * 4) / 1e6, complete: false,
  });
  assert.deepEqual(single({ metrics: { ...standard.metrics, partial: true, pairedInput: undefined, pairedRead: undefined, unpairedRead: 30 } }), {
    currency: "CNY", amount: (30 + 10 * 3 + 20 * 4) / 1e6, complete: false,
  });
  assert.equal(single({ metrics: { ...standard.metrics, mixedModel: true } }), undefined);
  assert.equal(single({ metrics: { ...standard.metrics, requests: 0, requestsKnown: true } }), undefined);
});

test("Codex client defaults retain the report without a cache discount or a hit rate", () => {
  const target = { route: "codex", model: "actual-model" };
  const reply = { ...standard, target, metrics: { requests: 1, cacheRead: 0, cacheWrite: 0, cacheReadUnverified: true, cacheWriteUnverified: true } };
  const [row] = attempts([reply]);
  const totals = summarize([row]);
  assert.deepEqual([row.read, row.write, totals.uncached, totals.unsplit, totals.hitRate],
    [undefined, undefined, undefined, 100, undefined]);
  assert.deepEqual([totals.readUnverified, totals.writeUnverified], [1, 1]);
  assert.deepEqual(single(reply), { currency: "CNY", amount: 20 * 4 / 1e6, complete: false });
  assert.deepEqual(single(reply, { currency: "CNY", input: 2, output: 4 }), {
    currency: "CNY", amount: (100 * 2 + 20 * 4) / 1e6, complete: true,
  });
});

test("estimation observes date, model, account, route and reports each currency separately", () => {
  const rows = attempts([
    standard, { ...standard, status: "stopped" },
    { ...standard, modelUsed: "other-model" },
    { ...standard, target: { ...target, accountID: "different" } },
    { ...standard, target: { ...target, executor: "codex" } },
    { ...standard, target: { route: "codex", executor: "fewpeers", model: "actual-model" } },
    { ...standard, target: { ...target, route: "deepseek" } },
    { ...standard, at: at - 86400000 },
  ]);
  const priceBook = new Map([[pricingKey(rows[0]), rates],
    [pricingKey(rows[5]), { currency: "USD", input: 3, output: 5 }],
    [pricingKey(rows[6]), { currency: "USD", input: 9, output: 15 }]]);
  const result = estimateRows(filterRows(rows, daysEnding(1, at)), priceBook);
  assert.deepEqual([...result.amounts].map(([currency, { amount }]) => [currency, amount.toFixed(5)]),
    [["CNY", "0.00078"], ["USD", "0.00160"]]);
  assert.deepEqual([result.eligible, result.covered, result.complete], [7, 5, 4]);
  assert.equal(pricingKey(rows[0]), pricingKey(rows[4]));
});

test("saved prices validate currency, rates and zero without coercion", () => {
  const [row] = attempts([standard]);
  const key = pricingKey(row);
  const saved = readPriceBook(JSON.stringify([
    [key, { ...rates, read: 0, write: undefined }],
    ["invalid currency", { ...rates, currency: "EUR" }],
    ["string value", { ...rates, input: "1" }],
    ["negative value", { ...rates, write: -4 }],
    ["missing value", { ...rates, output: null }],
  ]));
  assert.deepEqual([...saved], [[key, { currency: "CNY", input: 2, read: 0, output: 4 }]]);
  assert.equal(readPriceBook("{bad").size, 0);
});

function pricesFor(route, model) {
  return priceReferences({ target: { route }, model }).options.map(entry => entry.price);
}

test("public price options match a named provider and exact model", () => {
  const usd = (input, read, output, write) => ({ currency: "USD", input, read, output, write });
  const cny = (input, read, output) => ({ currency: "CNY", input, read, output, write: undefined });
  assert.deepEqual(pricesFor("codex", "gpt-6.3-astra"), [
    usd(8, 0.4, 40, 10), usd(16, 0.8, 60, 20), usd(16, 0.8, 80, 20), usd(32, 1.6, 120, 40),
  ]);
  assert.deepEqual(pricesFor("codex", "gpt-6.2-sol"), [
    usd(2, 0.1, 10, 2.5), usd(4, 0.2, 15, 5), usd(4, 0.2, 20, 5), usd(8, 0.4, 30, 10),
  ]);
  assert.deepEqual(pricesFor("antigravity", "gemini-4-neon"), [
    usd(3, 0.15, 15, undefined), usd(3, 0.15, 15, 3.75),
  ]);
  assert.deepEqual(pricesFor("deepseek", "deepseek-flash"), [cny(1, 0.02, 4), cny(2, 0.04, 8)]);
  assert.deepEqual(pricesFor("deepseek", "DeepSeek-V4-Pro-0813"), [cny(4.5, 0.15, 13.5), cny(9, 0.30, 27)]);
  assert.deepEqual(pricesFor("glm", "glm-5.4"), [cny(8, 2, 28)]);
  assert.deepEqual(pricesFor("pi", "openai-codex/gpt-6.2-sol"), pricesFor("codex", "gpt-6.2-sol"));
  for (const [route, model] of [["grok", "gpt-6.3-astra"], ["codex", "gpt-6.3-astra-unlisted"],
    ["gemini", "gemini-4-neon-image"], ["deepseek", "deepseek-v4-flash-old"], ["pi", "my-proxy/gpt-6.2-sol"], ["pi", "openai/gpt-6.2-sol/unknown"]]) {
    assert.deepEqual(pricesFor(route, model), []);
  }
});

test("Codex standard prices only the known read and output when cache writes are missing", async () => {
  const { readFile } = await import("node:fs/promises");
  const fixture = new URL("../internal/agents/testdata/codex-read-only.json", import.meta.url);
  const { expected } = JSON.parse(await readFile(fixture, "utf8"));
  const reply = { ...codexReceipt, ...expected };
  const [row] = attempts([reply]);
  assert.equal(row.unsplit, 70);
  assert.equal(summarize([row]).hitRate, 0.3);
  assert.deepEqual(automatic(reply), { currency: "USD", amount: 0.000412, complete: false });
  assert.deepEqual(automatic({ ...reply, target: { ...codexTarget, executor: "fewpeers" } }),
    { currency: "USD", amount: 0.000412, complete: false });
  assert.deepEqual(automatic({ ...reply, target: { ...codexTarget, serviceTier: "priority" } }),
    { currency: "USD", amount: 0.000824, complete: false });
  const pi = { target: {route:"pi", model:"openai/gpt-6.3-astra"}, modelUsed:"openai/gpt-6.3-astra",
    status:"done", outputTokens:10, metrics: {requests:1} };
  assert.deepEqual(automatic(pi), { currency:"USD", amount:0.0004, maxAmount:0.0012, complete:false });
  const sol = { ...pi, modelUsed:"openai/gpt-6.2-sol" };
  assert.deepEqual(automatic(sol), {currency:"USD", amount:0.0001, maxAmount:0.0003, complete:false});
  const mixed = { ...sol, metrics:{ requests:2, mixedModel:true } };
  const [mixedRow] = attempts([mixed]);
  assert.equal(mixedRow.model, "多种型号");
  assert.equal(pricingKey(mixedRow), undefined);
  assert.equal(estimateRows([mixedRow], emptyPriceBook).eligible, 1);
  assert.equal(automatic(mixed), undefined);
});

test("a write in one exchange cannot consume another exchange's residual input", () => {
  const target = {route:"glm",model:"glm-5.4"};
  const reply = { target, status:"done", inputTokens:200, outputTokens:20,
    metrics:{requests:2, partial:true, cacheRead:30, cacheWrite:50, pairedInput:100, pairedRead:30,
      unsplitWithRead:70, unsplitWithWrite:50} };
  assert.deepEqual(automatic(reply), { currency:"CNY", amount:0.00158, complete:false });
  assert.deepEqual(single(reply, { ...rates, read:2 }), {
    currency:"CNY", amount: (30 * 2 + 50 * 3 + 50 * 2 + 20 * 4) / 1e6, complete:false,
  });
});

test("Pi input subtotals retain their known value without a spurious denominator", () => {
  const target = {route:"pi",model:"openai/gpt-6.3-astra"};
  const reply = { target, status:"done", inputTokens:100, outputTokens:10,
    metrics:{requests:1, partial:true, cacheRead:30, uncached:70} };
  const [row] = attempts([reply]);
  assert.equal(summarize([row]).hitRate, undefined);
  assert.deepEqual(single(reply, { currency:"USD", input:8, read:0.4, write:10, output:40 }), {
    currency:"USD", amount:0.000972, complete:false,
  });
});

test("a client zero on another request preserves previous measured fresh input", () => {
  const target = {route:"pi",model:"openai/gpt-6.3-astra"};
  const metrics = {requests:2, partial:true, cacheRead:50, uncached:60, pairedInput:160, pairedRead:50,
    cacheWrite:0, cacheWriteUnverified:true, unsplitWithRead:50};
  const reply = { target, status:"done", inputTokens:160, outputTokens:12, metrics };
  const [row] = attempts([reply]);
  assert.deepEqual([row.read,row.uncached,row.unsplit,row.write], [50,60,50,undefined]);
  assert.deepEqual(single(reply, {currency:"USD",input:8,read:0.4,write:10,output:40}), {
    currency:"USD",amount:0.00098,complete:false,
  });
});
