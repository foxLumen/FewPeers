import type { Route, Target } from "./model";
import type { Currency, ModelPrice } from "./usage-estimates";
import type { UsageAttempt } from "./usage-math";

type Rates = [input: number, read: number, output: number, write?: number];
type Speed = "standard" | "fast";
type Context = "short" | "long";
type Reference = {
  label: string;
  price: ModelPrice;
  speed?: Speed;
  context?: Context;
  starts?: number;
  ends?: number;
};
type Provider = "openai" | "gemini" | "deepseek" | "glm";
type References = { url?: string; options: Reference[] };

const pricingURL: Record<Provider, string> = {
  openai: "https://developers.openai.com/api/docs/pricing",
  gemini: "https://aistudio.google.com/docs/pricing",
  deepseek: "https://api-docs.deepseek.com/zh-cn/quick_start/pricing/",
  glm: "https://docs.bigmodel.cn/cn/guide/start/pricing",
};

const providers: Partial<Record<Route, Provider>> = {
  codex: "openai", antigravity: "gemini", gemini: "gemini", deepseek: "deepseek", glm: "glm",
};
const piProviders = new Map<string, Provider>([
  ["openai", "openai"], ["openai-codex", "openai"], ["google", "gemini"],
]);

// Public API rate tables verified on 2026-12-29.
const openai = new Map<string, Rates[]>([
  ["gpt-6.3-astra", [[8, 0.4, 40, 10], [16, 0.8, 60, 20], [16, 0.8, 80, 20], [32, 1.6, 120, 40]]],
  ["gpt-6.2-sol", [[2, 0.1, 10, 2.5], [4, 0.2, 15, 5], [4, 0.2, 20, 5], [8, 0.4, 30, 10]]],
]);
const openaiTiers = [
  { speed: "standard", context: "short", label: "标准 · 短上下文 ≤272K · 写入 30 分钟" },
  { speed: "standard", context: "long", label: "标准 · 长上下文 >272K · 写入 30 分钟" },
  { speed: "fast", context: "short", label: "快速 · 短上下文 ≤272K · 写入 30 分钟" },
  { speed: "fast", context: "long", label: "快速 · 长上下文 >272K · 写入 30 分钟" },
] as const;
const openaiContextLimit = 272000;
const geminiWriteStarts = Date.UTC(2027, 0, 12);

const deepseekFlash: Rates[] = [[1, 0.02, 4], [2, 0.04, 8]];
const deepseekPro: Rates[] = [[4.5, 0.15, 13.5], [9, 0.30, 27]];
const deepseek = new Map<string, Rates[]>([
  ["deepseek-flash", deepseekFlash], ["deepseek-v4.1-flash-1214", deepseekFlash],
  ["deepseek-v4-pro", deepseekPro], ["deepseek-v4-pro-0813", deepseekPro],
]);
const deepseekLabels = ["空闲时段 · 人民币", "高峰时段 · 人民币"];

const glm = new Map<string, Rates>([
  ["glm-5.4", [8, 2, 28]],
  ["glm-5.3", [8, 2, 28]],
  ["glm-5.3-flash", [0.8, 0.23, 2.8]],
  ["glm-5.3-flashx", [2, 0.57, 7]],
  ["glm-5.2", [8, 2, 28]],
]);

function reference(label: string, currency: Currency, [input, read, output, write]: Rates): Reference {
  return { label, price: { currency, input, read, output, write } };
}

export function priceReferences(row: { target: Pick<Target, "route">; model: string }): References {
  const route = row.target.route;
  const model = row.model.toLowerCase();
  if (route === "pi") {
    const slash = model.indexOf("/");
    if (slash < 1) return { options: [] };
    return forModel(piProviders.get(model.slice(0, slash)), model.slice(slash + 1));
  }
  return forModel(providers[route], model);
}

function forModel(provider: Provider | undefined, model: string): References {
  if (!provider) return { options: [] };
  const url = pricingURL[provider];
  switch (provider) {
    case "openai":
      return { url, options: (openai.get(model) ?? []).map((rates, index) => {
        const { label, speed, context } = openaiTiers[index];
        return { ...reference(label, "USD", rates), speed, context };
      }) };
    case "gemini":
      return { url, options: model === "gemini-4-neon" ? [
        { ...reference("标准 · 2027-01-12 前", "USD", [3, 0.15, 15]), ends: geminiWriteStarts },
        { ...reference("标准 · 2027-01-12 起", "USD", [3, 0.15, 15, 3.75]), starts: geminiWriteStarts },
      ] : [] };
    case "deepseek":
      return { url, options: (deepseek.get(model) ?? []).map((rates, index) => reference(deepseekLabels[index], "CNY", rates)) };
    case "glm": {
      const rates = glm.get(model);
      return { url, options: rates ? [reference("智谱参考价", "CNY", rates)] : [] };
    }
  }
}

function knownContext(row: UsageAttempt): Context | undefined {
  const { requests, requestsPartial, partial, unpairedRead, unpairedWrite, unpairedUncached } = row.metrics;
  const input = row.measuredInput;
  if (input === undefined || partial || row.status !== "done" || unpairedRead || unpairedWrite || unpairedUncached) return;
  if (input > openaiContextLimit) {
    // A turn can contain several short requests and exceed the limit in total.
    return requests === 1 && !requestsPartial ? "long" : undefined;
  }
  // Codex's input count already includes cached tokens. Pi builds its
  // total from separate buckets, which must be verified to bound the input.
  if (row.target.route === "codex" || (row.read !== undefined && row.write !== undefined &&
    !row.readUnverified && !row.writeUnverified)) return "short";
}

export function automaticPrices(row: UsageAttempt, now: number): ModelPrice[] {
  const { options } = priceReferences(row);
  // Codex explicitly sends "default" on every turn without a fast choice.
  // An unspecified Pi tier does not carry the same guarantee.
  const tier = row.target.serviceTier || (row.target.route === "codex" ? "default" : undefined);
  const speed = tier === "fast" || tier === "priority" ? "fast"
    : tier === "standard" || tier === "default" ? "standard" : undefined;
  const context = options.some(option => option.context) ? knownContext(row) : undefined;
  return options.filter(option =>
    (option.starts === undefined || now >= option.starts) && (option.ends === undefined || now < option.ends) &&
    (!speed || !option.speed || speed === option.speed) && (!context || !option.context || context === option.context),
  ).map(option => option.price);
}
