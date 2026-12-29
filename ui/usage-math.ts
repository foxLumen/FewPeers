import { platformFor, requestCount } from "./model";
import type { Attempt, Chat, Reply, Target } from "./model";

export type DateRange = { from?: string; to?: string };
export type Filters = DateRange & Partial<Record<"project" | "workspace" | "platform" | "account" | "model" | "chat", string>>;

export function accountKey(target: Target) {
  return target.route + ":" + (target.accountID ?? target.loginID ?? "");
}

export function workspaceKey(chat: Pick<Chat, "projectID" | "workspaceID">) {
  return chat.projectID + ":" + (chat.workspaceID ?? "");
}

// Use the calendar of the machine that displays the records. A local day
// need not start at midnight UTC or contain exactly 24 hours.
export function dayKey(timestamp: number) {
  const date = new Date(timestamp);
  if (!timestamp || !Number.isFinite(date.getTime()) || date.getFullYear() > 9999) return "";
  const pad = (value: number) => String(value).padStart(2, "0");
  return date.getFullYear() + "-" + pad(date.getMonth() + 1) + "-" + pad(date.getDate());
}

export function daysEnding(days: number, end = Date.now()) {
  const start = new Date(end);
  start.setDate(start.getDate() - days + 1);
  return { from: dayKey(start.getTime()), to: dayKey(end) };
}

function inRange(day: string, range: DateRange) {
  if (!day) return !range.from && !range.to;
  return (!range.from || range.from <= day) && (!range.to || day <= range.to);
}

function sum(...parts: (number | undefined)[]) {
  let total: number | undefined;
  for (const part of parts) {
    if (part !== undefined) total = (total ?? 0) + part;
  }
  return total;
}

function measures(reply: Reply | Attempt) {
  const reported = reply.metrics ?? {};
  const metrics = { ...reported,
    requests: requestCount(reported),
    requestsPartial: Boolean(reported.requestsPartial),
    modelMS: reported.modelMS ?? (reported.modelMSKnown ? 0 : undefined),
  };
  // The core omits zero-valued integer fields. Only a known flag or an
  // explicit counter lets us distinguish a measured zero from missing usage.
  const input = reply.inputTokens ?? (metrics.inputKnown ? 0 : undefined);
  const output = reply.outputTokens ?? (metrics.outputKnown ? 0 : undefined);
  // Codex, Antigravity and Pi payloads use zero for
  // an absent upstream cache count. Keep that report visible, but use
  // only verified counts in a split or hit-rate denominator.
  const wrapped = ["codex", "antigravity", "pi"].includes(reply.target.route) ||
    reply.target.executor === "codex" || reply.target.executor === "antigravity";
  const readUnverified = Boolean(metrics.cacheReadUnverified || wrapped && metrics.cacheRead === 0);
  const writeUnverified = Boolean(metrics.cacheWriteUnverified || wrapped && metrics.cacheWrite === 0);
  const cacheRead = readUnverified && metrics.cacheRead === 0 ? undefined : metrics.cacheRead;
  const cacheWrite = writeUnverified && metrics.cacheWrite === 0 ? undefined : metrics.cacheWrite;
  // The core verifies fresh input before aggregating requests. A zero
  // from one response must not erase a measured count from another.
  const uncached = metrics.uncached;
  const parts = sum(cacheRead, cacheWrite, uncached);
  // A single zero-valued cache bucket says nothing about the total input.
  const knownInput = input ?? (parts || undefined);
  // Counts without a matching input stay in the legend. If no request
  // reported an input total, the parts alone still give a known subtotal.
  const readInInput = (cacheRead ?? 0) - (metrics.unpairedRead ?? 0);
  const writeInInput = (cacheWrite ?? 0) - (metrics.unpairedWrite ?? 0);
  const uncachedInInput = (uncached ?? 0) - (metrics.unpairedUncached ?? 0);
  const split = readInInput + writeInInput + uncachedInInput;
  const overflow = input !== undefined && split > input;
  const unsplit = input === undefined ? undefined : overflow ? input : input - split;
  const stack = input === undefined ? { read: cacheRead, write: cacheWrite, uncached }
    : overflow ? { read: 0, write: 0, uncached: 0 }
    : { read: readInInput, write: writeInInput, uncached: uncachedInInput };
  // Only the core sees the individual receipts. Matching sums do not
  // prove that a read and an input came from the same request.
  const { pairedInput = 0, pairedRead = 0 } = metrics;
  const paired = !overflow && input !== undefined && cacheRead !== undefined &&
    pairedInput > 0 && pairedInput <= input && pairedRead <= pairedInput && pairedRead <= readInInput;
  return {
    metrics, input: knownInput, measuredInput: input, output, tokens: sum(knownInput, output),
    readUnverified, writeUnverified,
    read: overflow ? undefined : cacheRead,
    write: overflow ? undefined : cacheWrite,
    uncached: overflow ? undefined : uncached,
    unsplit, stack,
    pairedInput: paired ? pairedInput : 0,
    pairedRead: paired ? pairedRead : 0,
    partial: Boolean(metrics.partial || overflow || input === undefined || output === undefined),
  };
}

export function usageRows(chats: Chat[]) {
  return chats.flatMap(chat => chat.turns.flatMap(turn => {
    function row(reply: Reply | Attempt, review: boolean) {
      const at = reply.at || turn.at;
      return {
        chat, turnID: turn.id, questionDay: dayKey(turn.at), at, day: dayKey(at),
        review, status: reply.status ?? "prior" as const,
        target: reply.target, model: reply.metrics?.mixedModel ? "多种型号" : reply.modelUsed || reply.target.model || "未报告",
        selectedModel: !reply.metrics?.mixedModel && !reply.modelUsed && Boolean(reply.target.model),
        ...measures(reply),
      };
    }
    // A planned reviewer incurs no usage. Retried attempts have their own
    // account, actual model and date; never inherit the replacement's values.
    // Restored text can belong to a different author from the last attempt.
    // Only skip explicit copies. Unmetered executions remain visible.
    const executed = (reply: Reply) => !reply.displayOnly;
    return [
      ...turn.replies.filter(executed).map(reply => row(reply, false)),
      ...(turn.judge && executed(turn.judge) ? [row(turn.judge, true)] : []),
      ...(turn.extraJudges ?? []).filter(executed).map(reply => row(reply, true)),
      ...(turn.priorUsage ?? []).map(attempt => row(attempt, Boolean(attempt.review))),
    ];
  }));
}

type SourceRow = ReturnType<typeof usageRows>[number];
// A turn and its attempts can fall on different days. Keep just the matching
// events, even when rows are later regrouped without the original date filter.
export type UsageAttempt = Omit<SourceRow, "questionDay"> & { questionDay: string | null };
type QuestionRow = Pick<SourceRow, "chat" | "turnID" | "questionDay" | "target" | "model"> & { status: "question" };
export type UsageRow = UsageAttempt | QuestionRow;

export function filterRows(rows: SourceRow[], filters: Filters) {
  const selected: UsageRow[] = [];
  for (const row of rows) {
    const { chat, turnID, questionDay, target, model } = row;
    if ((filters.project && chat.projectID !== filters.project) ||
        (filters.workspace && workspaceKey(chat) !== filters.workspace) ||
        (filters.chat && chat.id !== filters.chat) ||
        (filters.platform && platformFor(target) !== filters.platform) ||
        (filters.account && accountKey(target) !== filters.account) ||
        (filters.model && model !== filters.model)) continue;
    const question = inRange(questionDay, filters);
    if (inRange(row.day, filters)) {
      selected.push(question ? row : { ...row, questionDay: null });
    } else if (question) {
      selected.push({ status: "question", chat, turnID, questionDay, target, model });
    }
  }
  return selected;
}

export function summarize(rows: UsageRow[], range: DateRange = {}) {
  const chats = new Set<string>();
  const questions = new Set<string>();
  let answers = 0, reviews = 0, partial = false;
  let requests, input, output, read, write, uncached, unsplit, cost;
  let costPartial = false;
  let duration, model, control;
  const coverage = { attempts: 0, requests: 0, requestSubtotals: 0, model: 0, read: 0, write: 0 };
  let durationCount = 0, controlCount = 0;
  let firstTotal = 0, firstCount = 0, outputTotal = 0, outputMS = 0;
  let cacheTotal = 0, pairedInput = 0, readUnverified = 0, writeUnverified = 0;
  const stack = { read: 0, write: 0, uncached: 0 };
  for (const row of rows) {
    if (row.questionDay !== null && inRange(row.questionDay, range)) {
      chats.add(row.chat.id);
      questions.add(row.turnID);
    }
    if (row.status === "question" || !inRange(row.day, range)) continue;
    chats.add(row.chat.id);
    if (row.status === "done") {
      if (row.review) reviews++;
      else answers++;
    }
    const metrics = row.metrics;
    partial ||= row.partial;
    coverage.attempts++;
    if (metrics.requestsPartial) coverage.requestSubtotals++;
    else if (metrics.requests !== undefined) coverage.requests++;
    if (row.read !== undefined) coverage.read++;
    if (row.write !== undefined) coverage.write++;
    if (row.readUnverified) readUnverified++;
    if (row.writeUnverified) writeUnverified++;
    input = sum(input, row.input);
    output = sum(output, row.output);
    read = sum(read, row.read);
    write = sum(write, row.write);
    uncached = sum(uncached, row.uncached);
    unsplit = sum(unsplit, row.unsplit);
    requests = sum(requests, metrics.requests);
    costPartial ||= Boolean(metrics.costPartial) || (metrics.costUSD === undefined && metrics.requests !== 0);
    cost = sum(cost, metrics.costUSD);

    stack.read += row.stack.read ?? 0;
    stack.write += row.stack.write ?? 0;
    stack.uncached += row.stack.uncached ?? 0;
    cacheTotal += row.pairedRead;
    pairedInput += row.pairedInput;
    const { durationMS, modelMS, firstTokenMS } = metrics;
    if (durationMS !== undefined) {
      duration = sum(duration, durationMS);
      durationCount++;
    }
    if (modelMS !== undefined) {
      model = sum(model, modelMS);
      coverage.model++;
    }
    if (durationMS !== undefined && modelMS !== undefined && durationMS >= modelMS) {
      control = sum(control, durationMS - modelMS);
      controlCount++;
    }
    if (firstTokenMS && (!durationMS || durationMS >= firstTokenMS)) {
      firstTotal += firstTokenMS;
      firstCount++;
      if (durationMS && durationMS > firstTokenMS && row.output && !metrics.partial) {
        outputTotal += row.output;
        outputMS += durationMS - firstTokenMS;
      }
    }
  }
  return {
    chats: chats.size, questions: questions.size, answers, reviews, requests, coverage,
    requestsPartial: requests !== undefined && coverage.requests < coverage.attempts,
    input, output, tokens: sum(input, output), read, write, uncached, unsplit, cost, partial,
    costPartial: cost !== undefined && costPartial,
    readUnverified, writeUnverified, stack, hitRate: pairedInput ? cacheTotal / pairedInput : undefined,
    duration, model, control,
    avgDuration: duration === undefined ? undefined : duration / durationCount,
    avgModel: model === undefined ? undefined : model / coverage.model,
    avgControl: control === undefined ? undefined : control / controlCount,
    first: firstCount ? firstTotal / firstCount : undefined,
    speed: outputMS ? outputTotal * 1000 / outputMS : undefined,
  };
}

export type Totals = ReturnType<typeof summarize>;

// Bucket by local calendar dates, not milliseconds since the first event.
// Long custom ranges still need to fit the narrow window.
export function trend(rows: UsageRow[], range: DateRange) {
  let first = range.from || "", last = range.to || "";
  for (const row of rows) {
    if (row.status === "question" || !row.day) continue;
    const { day } = row;
    if (!range.from && (!first || day < first)) first = day;
    if (!range.to && day > last) last = day;
  }
  if (!first || !last || first > last) return [];
  const dayMS = 86400000;
  const start = Date.parse(first);
  const count = (Date.parse(last) - start) / dayMS + 1;
  if (!Number.isSafeInteger(count) || count < 1) return [];
  const hourly = count === 1;
  const step = Math.ceil(count / 31);
  const dateAt = (day: number) => new Date(start + day * dayMS).toISOString().slice(0, 10);
  const points = Array.from({ length: hourly ? 24 : Math.ceil(count / step) }, (_, i) => {
    const from = hourly ? first : dateAt(i * step);
    const to = hourly ? first : dateAt(Math.min(count - 1, (i + 1) * step - 1));
    const label = hourly ? i + " 时" : from.slice(5).replace("-", "/");
    const title = hourly ? from + " " + label : from === to ? from : from + " 至 " + to;
    return { label, title, tokens: undefined as number | undefined };
  });
  for (const row of rows) {
    if (row.status === "question" || !row.day || row.day < first || row.day > last) continue;
    const index = hourly ? new Date(row.at).getHours() : Math.floor((Date.parse(row.day) - start) / dayMS / step);
    points[index].tokens = sum(points[index].tokens, row.tokens);
  }
  return points;
}

const decimals = new Intl.NumberFormat("zh-CN", { maximumFractionDigits: 1 });
export function rate(value?: number) {
  if (value === undefined) return "—";
  if (value > 0 && value < 0.001) return "< 0.1%";
  if (value > 0.999 && value < 1) return "> 99.9%";
  return decimals.format(100 * value) + "%";
}
