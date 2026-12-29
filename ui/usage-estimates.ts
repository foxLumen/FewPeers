import { accountKey } from "./usage-math";
import type { UsageAttempt, UsageRow } from "./usage-math";
import { automaticPrices } from "./usage-price-references";

export type Currency = "USD" | "CNY";
export type ModelPrice = {
  currency: Currency;
  input: number;
  output: number;
  read?: number;
  write?: number;
};
export type PriceBook = ReadonlyMap<string, ModelPrice>;
export const priceBookStorageKey = "fewpeers.usage.modelPrices";
export const maxRate = 1e6;

export function pricingKey(row: UsageAttempt) {
  if (row.metrics.mixedModel || row.model === "未报告" || row.status === "running" || row.metrics.requests === 0) return;
  return JSON.stringify([accountKey(row.target), row.model, row.target.serviceTier ?? ""]);
}

function isRate(value: unknown): value is number {
  return typeof value === "number" && value >= 0 && value <= maxRate;
}

export function isModelPrice(value: unknown): value is ModelPrice {
  if (!value || typeof value !== "object") return false;
  const price = value as Partial<ModelPrice>;
  return (price.currency === "USD" || price.currency === "CNY") &&
    isRate(price.input) && isRate(price.output) &&
    (price.read === undefined || isRate(price.read)) && (price.write === undefined || isRate(price.write));
}

export function readPriceBook(data: string | null): PriceBook {
  try {
    const entries: unknown = JSON.parse(data ?? "[]");
    if (Array.isArray(entries)) {
      return new Map(entries.filter(entry => Array.isArray(entry) && entry.length === 2 &&
        typeof entry[0] === "string" && isModelPrice(entry[1])));
    }
  } catch {
    // A malformed local preference has no usable rates.
  }
  return new Map();
}

type AmountRange = { amount: number; maxAmount?: number };
type Estimate = AmountRange & { currency: Currency; complete: boolean };

function estimateAtPrice(row: UsageAttempt, price: ModelPrice) {
  const { partial, unpairedRead, unpairedWrite, unpairedUncached } = row.metrics;
  const { measuredInput, output, read, write, uncached, pairedInput } = row;
  const readRate = price.read ?? price.input;
  const writeRate = price.write ?? price.input;
  const knownRead = read ?? 0;
  const knownWrite = write ?? 0;
  const knownUncached = uncached ?? 0;
  // Counts from requests that omitted their input total are still known
  // buckets. They do not reduce the input measured on other requests.
  const readInInput = Math.max(0, knownRead - (unpairedRead ?? 0));
  const writeInInput = Math.max(0, knownWrite - (unpairedWrite ?? 0));
  const uncachedInInput = Math.max(0, knownUncached - (unpairedUncached ?? 0));
  const remaining = measuredInput === undefined ? undefined : measuredInput - readInInput - writeInInput - uncachedInInput;
  if (remaining !== undefined && remaining < 0) {
    return output === undefined ? undefined : { amount: output * price.output / 1e6, complete: false };
  }

  // Residual input can be priced only when its possible classifications
  // share a rate, or when the cache breakdown covers the measured input.
  const readCovered = readRate === price.input ||
    (read !== undefined && !row.readUnverified && !partial && !unpairedRead) || pairedInput === measuredInput;
  const writeCovered = writeRate === price.input || (write !== undefined && !row.writeUnverified && !partial && !unpairedWrite);
  const inputCovered = remaining === 0 || (remaining !== undefined && readCovered && writeCovered);
  let extraNormalRateTokens: number | undefined;
  if (inputCovered) {
    extraNormalRateTokens = remaining;
  } else if (remaining !== undefined) {
    // Per-request residuals never subtract writes from a different call.
    const sameRate = (writeRate === price.input ? row.metrics.unsplitWithRead ?? 0 : 0) +
      (readRate === price.input ? row.metrics.unsplitWithWrite ?? 0 : 0);
    if (sameRate > 0 && sameRate <= remaining) extraNormalRateTokens = sameRate;
  }
  if (extraNormalRateTokens === undefined && !knownRead && !knownWrite && !knownUncached && output === undefined) return;

  const amount = (((extraNormalRateTokens ?? 0) + knownUncached) * price.input + knownRead * readRate +
    knownWrite * writeRate + (output ?? 0) * price.output) / 1e6;
  const complete = inputCovered && output !== undefined && row.status === "done" &&
    !partial && !unpairedRead && !unpairedWrite && !unpairedUncached;
  return { amount, complete };
}

export function estimateRow(row: UsageAttempt, prices: PriceBook, now = Date.now()): Estimate | undefined {
  const key = pricingKey(row);
  if (key === undefined) return;
  const manual = prices.get(key);
  const [price, ...otherPrices] = manual ? [manual] : automaticPrices(row, now);
  if (!price) return;
  const first = estimateAtPrice(row, price);
  if (!first) return;
  let { amount, complete } = first;
  let maxAmount = amount;
  for (const option of otherPrices) {
    const estimate = estimateAtPrice(row, option);
    if (!estimate) return;
    amount = Math.min(amount, estimate.amount);
    maxAmount = Math.max(maxAmount, estimate.amount);
    complete = complete && estimate.complete;
  }
  const result = { currency: price.currency, amount, complete };
  return amount === maxAmount ? result : { ...result, maxAmount };
}

export function estimateRows(rows: UsageRow[], prices: PriceBook, now = Date.now()) {
  const amounts = new Map<Currency, Required<AmountRange>>();
  let eligible = 0, covered = 0, complete = 0;
  for (const row of rows) {
    if (row.status === "question" || (!row.metrics.mixedModel && !pricingKey(row))) continue;
    eligible++;
    const estimate = estimateRow(row, prices, now);
    if (!estimate) continue;
    covered++;
    if (estimate.complete) complete++;
    const total = amounts.get(estimate.currency);
    amounts.set(estimate.currency, {
      amount: (total?.amount ?? 0) + estimate.amount,
      maxAmount: (total?.maxAmount ?? 0) + (estimate.maxAmount ?? estimate.amount),
    });
  }
  return { amounts, eligible, covered, complete };
}

const currencies = {
  USD: new Intl.NumberFormat("en-US", { style: "currency", currency: "USD", maximumFractionDigits: 6 }),
  CNY: new Intl.NumberFormat("zh-CN", { style: "currency", currency: "CNY", maximumFractionDigits: 6 }),
};

export function money(amount?: number, currency: Currency = "USD") {
  if (amount === undefined) return "—";
  if (amount > 0 && amount < 0.000001) return "< " + currencies[currency].format(0.000001);
  return currencies[currency].format(amount);
}

export function moneyRange({ amount, maxAmount }: AmountRange, currency: Currency) {
  const from = money(amount, currency);
  return maxAmount === undefined || maxAmount === amount ? from : from + "–" + money(maxAmount, currency);
}
