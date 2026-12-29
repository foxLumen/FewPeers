import { linkedAccounts } from "./agent-links";
export const ROUTES = ["codex", "antigravity", "grok", "cursor", "pi", "deepseek", "glm", "gemini"] as const;
export type Route = (typeof ROUTES)[number];
type Source = { name: string; account: string; billing: string; note: string; model: string; api?: boolean };
export const sources: Record<Route, Source> = {
  codex: {
    name: "Codex",
    account: "ChatGPT 订阅",
    billing: "订阅",
    note: "用本机 Codex 登录 ChatGPT。新对话可按所选权限处理文件，原会话只读。",
    model: "",
  },
  antigravity: {
    name: "Antigravity",
    account: "Google 账号",
    billing: "Google 登录",
    note: "使用本机 Antigravity 的 Google 登录。可用模型和额度由该账号决定。",
    model: "",
  },
  grok: {
    name: "Grok Build",
    account: "Grok 账号",
    billing: "账号",
    note: "使用本机 Grok Build 的账号和额度。请在原应用检查订阅及额外用量设置。",
    model: "",
  },
  cursor: {
    name: "Cursor",
    account: "Cursor 账号",
    billing: "账号",
    note: "使用本机 Cursor Agent 的登录。请在原应用核对订阅与额外用量设置。",
    model: "",
  },
  pi: {
    name: "Pi",
    account: "沿用 Pi 设置",
    billing: "按 Pi 设置",
    note: "使用 Pi 中已配置的模型，可能产生 API 费用。Pi 的内置工具、扩展和 MCP 保持关闭。",
    model: "",
  },
  deepseek: {
    name: "DeepSeek",
    account: "DeepSeek API",
    billing: "API 按量",
    note: "使用 DeepSeek 开放平台的 API 密钥。",
    api: true,
    model: "deepseek-flash",
  },
  glm: {
    name: "智谱 GLM",
    account: "智谱通用 API",
    billing: "API 按量",
    note: "使用智谱开放平台通用密钥。此连接不使用 Coding Plan。",
    api: true,
    model: "glm-5.4",
  },
  gemini: {
    name: "Gemini",
    account: "Gemini API",
    billing: "API 按量",
    note: "使用 Gemini API 密钥，费用与 Google 订阅分开计算。",
    api: true,
    model: "gemini-4-neon",
  },
};
export type Platform = "fewpeers" | "codex" | "antigravity" | "grok" | "cursor" | "pi";
export type Permission = "readonly" | "ask" | "smart" | "auto" | "full";
export type Target = {
  route: Route;
  model: string;
  accountID?: string;
  loginID?: string;
  executor?: "fewpeers" | "codex" | "antigravity";
  effort?: string;
  serviceTier?: string;
};
export const platforms: Platform[] = ["fewpeers", "codex", "antigravity", "grok", "pi", "cursor"];
export function platformFor(t: Target): Platform {
  return t.executor ?? (sources[t.route].api ? "fewpeers" : (t.route as Platform));
}
export function platformName(p: Platform): string {
  return p === "fewpeers" ? "FewPeers" : sources[p].name;
}
export function requestCount(metrics?: Metrics) {
  return metrics?.requests ?? (metrics?.requestsKnown ? 0 : undefined);
}
export type Metrics = {
  mixedModel?: boolean;
  cacheReadUnverified?: boolean;
  cacheWriteUnverified?: boolean;
  partial?: boolean;
  requests?: number;
  requestsKnown?: boolean;
  requestsPartial?: boolean;
  modelMSKnown?: boolean;
  cacheRead?: number;
  cacheWrite?: number;
  uncached?: number;
  pairedInput?: number;
  pairedRead?: number;
  unsplitWithRead?: number;
  unsplitWithWrite?: number;
  unpairedRead?: number;
  unpairedWrite?: number;
  unpairedUncached?: number;
  inputKnown?: boolean;
  outputKnown?: boolean;
  modelMS?: number;
  firstTokenMS?: number;
  durationMS?: number;
  costUSD?: number;
  costPartial?: boolean;
};
export type Attempt = {
  status?: "failed" | "stopped";
  target: Target;
  at: number;
  modelUsed?: string;
  inputTokens?: number;
  outputTokens?: number;
  metrics?: Metrics;
  review?: boolean;
};
export type ModelInfo = {
  id: string;
  name: string;
  default?: boolean;
  efforts?: string[];
  defaultEffort?: string;
  fastTier?: string;
  imageInput?: boolean;
  imageOutput?: boolean;
};
export type Limit = { label: string; remainingPercent?: number; resetsAt?: number };
export type Catalog = { loginID?: string; fromCache?: boolean; confirmBilling?: boolean; billingNotice?: string; models: ModelInfo[]; limits?: Limit[]; plan?: string };
export type ModelRule = { target: Target; projectID?: string; workspaceID?: string; visible?: string[] };
export type Preferences = {
  answerLimit?: number;
  reviewLimit?: number;
  historyDays?: number;
  permission?: Permission;
  discoveryDisabled?: boolean;
};
export type Extension = {
  id: string;
  kind: "skill" | "stdio" | "http";
  name: string;
  enabled: boolean;
  projectID?: string;
  workspaceID?: string;
  path?: string;
  args?: string[];
  url?: string;
};

export type Account = { target: Target & { accountID: string }; name: string };
type Connection = { available: boolean; remembered: boolean };
export type Material = {
  name: string;
  text: string;
  path?: string;
  kind?: "file" | "folder" | "image";
  stamp?: string;
  source?: { revoked?: boolean };
  image?: string;
  imageID?: string;
};
export type Subspace = { id: string; name: string; folder: string; archived?: boolean };
export type Project = {
  id: string;
  name: string;
  folder?: string;
  archived?: boolean;
  related?: string[];
  workspaces?: Subspace[];
};
export type Stage = "todo" | "doing" | "review" | "done";
export type Card = {
  hidden?: boolean;
  workspaceID?: string;
  id: string;
  projectID: string;
  title: string;
  detail: string;
  stage: Stage;
  chatID?: string;
  updated: number;
};
export type Reply = {
  displayOnly?: boolean;
  at?: number;
  metrics?: Metrics;
  id: string;
  target: Target;
  status: "running" | "done" | "failed" | "stopped" | "unsaved";
  text: string;
  error?: string;
  actions?: string[];
  modelUsed?: string;
  documents?: Material[];
  inputTokens?: number;
  outputTokens?: number;
};
export type Turn = {
  scopeRevoked?: boolean;
  locationRevoked?: boolean;
  permission?: Permission;
  extraJudges?: Reply[];
  extraRequested?: Target[];
  priorUsage?: Attempt[];
  id: string;
  prompt: string;
  at: number;
  context?: string;
  files?: Material[];
  replies: Reply[];
  judge?: Reply;
  requestedJudge?: Target;
  criteria?: string;
};
export type HistoryContent = {
  details?: { index: number; steps?: string[]; pictures?: Material[]; missing?: number }[];
  messages?: {role: "user" | "assistant"; content: string}[];
  truncated?: boolean;
};
export type Chat = {
  originLocationRevoked?: boolean;
  workspaceID?: string;
  archived?: boolean;
  id: string;
  projectID: string;
  title: string;
  pinned: boolean;
  updated: number;
  sourceID?: string;
  origin?: HistoryContent & { target: Target; title?: string; preview?: string };
  reference?: HistoryContent & { title: string; preview?: string; target: Target };
  turns: Turn[];
};
export type Workspace = {
  preferences?: Preferences;
  extensions?: Extension[];
  modelRules?: ModelRule[];
  agentLinks?: Partial<Record<Platform, string[]>>;
  activeProject?: string;
  revision: number;
  projects: Project[];
  chats: Chat[];
  cards: Card[];
  models?: Partial<Record<Route, string>>;
  accounts?: Account[];
  default?: Target;
};
export type Snapshot = {
  extensionKeys?: Record<string, boolean>;
  workspace: Workspace;
  connections: Record<Route, Connection>;
  accountStatus?: Record<string, Connection>;
};
export type PickLocation = { projectID: string; workspaceID: string; chatID?: string; roots: string[] };
export type Draft = {
  permissionLocation?: PickLocation;
  changedRecipients?: boolean;
  submitting?: boolean;
  prompt: string;
  files: Material[];
  targets: Target[];
  multi: boolean;
  review?: { target: Target; more?: Target[]; criteria: string };
  permission?: Permission;
  context?: string;
  sourceID?: string;
};
export type Live = {
  kind: "reply" | "changed" | "error" | "fatal" | "approval" | "approval.closed";
  title?: string;
  detail?: string;
  replyID?: string;
  approvalID?: string;
  purpose?: "clientBilling";
  chatID?: string;
  reply?: Reply;
  error?: string;
};

export function latest(chat?: Chat) {
  return chat?.turns.at(-1);
}
export function participants(chat?: Chat): Target[] {
  return latest(chat)?.replies.map((r) => r.target) ?? (chat?.origin ? [chat.origin.target] : []);
}
export function allReplies(turn: Turn) {
  return turn.judge ? [...turn.replies, turn.judge, ...(turn.extraJudges ?? [])] : turn.replies;
}
export function unsaved(chat?: Chat) {
  return Boolean(chat?.turns.some((t) => allReplies(t).some((r) => r.status === "unsaved")));
}
export function running(chat?: Chat) {
  return Boolean(chat?.turns.some((t) => allReplies(t).some((r) => r.status === "running")));
}
export function targetFor(snap: Snapshot, route: Route): Target {
  return { route, model: snap.workspace.models?.[route] ?? sources[route].model };
}
export function sameAccount(a: Target, b: Target) {
  return a.route === b.route && a.accountID === b.accountID;
}
export function sameTarget(a: Target, b: Target) {
  return (
    sameAccount(a, b) &&
    a.model === b.model &&
    a.executor === b.executor &&
    a.effort === b.effort &&
    a.serviceTier === b.serviceTier
  );
}
// These aliases apply to comparisons only. Keep the original slot and
// model for authorization, the saved conversation and the actual request.
export function selectionModel(route: Route, model: string) {
  return route === "cursor" && model === "auto" ? "default" : model;
}
function selection(t: Target): Target {
  const fast = t.route === "cursor" && t.serviceTier === "fast";
  return {
    route: t.route,
    accountID: t.accountID ?? t.loginID,
    model: selectionModel(t.route, t.model) + (fast ? "-fast" : ""),
    executor: t.executor === "fewpeers" ? undefined : t.executor,
    effort: t.effort,
    serviceTier: fast ? undefined : t.serviceTier,
  };
}
export function sameSelection(a: Target, b: Target) {
  return sameTarget(selection(a), selection(b));
}
export function selectionConflict(a: Target, b: Target, allowSelfReview = false) {
  if (a.route !== b.route) return false;
  const left = selection(a), right = selection(b);
  if (!sources[a.route].api) {
    if (left.accountID && right.accountID) {
      if (left.accountID !== right.accountID) return true;
    } else if (!sameAccount(a, b) && left.model === right.model) return true;
  }
  return !allowSelfReview && sameTarget(left, right);
}
export function accountFor(snap: Snapshot, target: Target) {
  return snap.workspace.accounts?.find((a) => sameAccount(a.target, target));
}
export function connectionFor(snap: Snapshot, target: Target): Connection {
  if (!target.accountID) return snap.connections[target.route];
  // A removed or expired account cannot borrow a different key from its provider.
  const status = accountFor(snap, target) && snap.accountStatus?.[target.accountID];
  return status ?? { available: false, remembered: false };
}
export function accountLabel(snap: Snapshot, target: Target) {
  if (target.accountID) return accountFor(snap, target)?.name ?? "已移除";
  if (target.loginID) {
    const bound = snap.workspace.accounts?.find(a => a.target.route === target.route && a.target.accountID === target.loginID);
    return bound?.name ?? "本机登录 " + target.loginID.slice(0, 6);
  }
  return sources[target.route].account;
}
function routesFor(p: Platform): Route[] {
  if (p === "fewpeers") return ["codex", "antigravity", "deepseek", "glm", "gemini"];
  if (p === "codex") return ["codex", "deepseek", "glm"];
  if (p === "antigravity") return ["antigravity", "gemini"];
  return [p];
}
export function accountsFor(snap: Snapshot, platform: Platform): Target[] {
  return linkedAccounts(snap, platform, unfilteredAccountsFor(snap, platform));
}
export function unfilteredAccountsFor(snap: Snapshot, platform: Platform): Target[] {
  const out: Target[] = [];
  const disconnected: Target[] = [];
  if (platform !== "fewpeers" && !snap.connections[platform]?.available) return out;
  for (const route of routesFor(platform)) {
    const named = (snap.workspace.accounts ?? []).filter((a) => a.target.route === route).map((a) => a.target);
    const rows: Target[] = [...named];
    if (snap.connections[route]?.available) rows.unshift(targetFor(snap, route));
    for (const { model, accountID } of rows) {
      const t: Target = { route, model, accountID };
      if (sources[route].api && (platform === "codex" || platform === "antigravity")) t.executor = platform;
      if (platform === "fewpeers" && (route === "codex" || route === "antigravity")) t.executor = platform;
      // Preserve route order among usable connections. Missing keys and
      // clients remain editable, without becoming the automatic first choice.
      if (accountID && !snap.accountStatus?.[accountID]?.available) disconnected.push(t);
      else out.push(t);
    }
  }
  return out.concat(disconnected);
}
export function enabled(snap: Snapshot) {
  const local = ROUTES.filter((r) => snap.connections[r].available).map((r) => targetFor(snap, r));
  const named = (snap.workspace.accounts ?? [])
    .map((a) => a.target)
    .filter((t) => connectionFor(snap, t).available);
  const primary = [...local, ...named].filter(t => linkedAccounts(snap, platformFor(t), [t]).length);
  if (primary.length) return primary;
  return platforms.flatMap(p => accountsFor(snap,p)).filter(t => connectionFor(snap,t).available);
}
export function preferred(snap: Snapshot) {
  const chosen = snap.workspace.default;
  if (chosen && linkedAccounts(snap, platformFor(chosen), [chosen]).length) return chosen;
  const list = enabled(snap);
  if (list.length) {
    const platform = platformFor(list[0]);
    if (platform === "fewpeers" || snap.workspace.agentLinks?.[platform])
      return accountsFor(snap,platform).find(t => connectionFor(snap,t).available) ?? list[0];
    return list[0];
  }
  return targetFor(snap,"codex");
}
export function newDraft(snap: Snapshot, chat?: Chat): Draft {
  const people = participants(chat);
  return {
    prompt: "",
    files: [],
    multi: people.length > 1,
    targets: people.length ? people : [preferred(snap)],
  };
}
export function formatTime(timestamp: number, long = false) {
  if (!timestamp) return "";
  const date = new Date(timestamp);
  const time = date.toLocaleTimeString("zh-CN", { hour: "2-digit", minute: "2-digit", hour12: false });
  if (!long && date.toDateString() === new Date().toDateString()) return time;
  const day = date.toLocaleDateString("zh-CN", { month: "numeric", day: "numeric" });
  return long ? day + " " + time : day;
}
export function fileList(files?: Material[]) {
  return (files ?? []).map((f) => {
    if (f.kind) return "〔" + ({ file: "文件", folder: "文件夹", image: "图片" })[f.kind] + " · " + f.name + "〕";
    return "《" + f.name + "》\n" + f.text;
  }).join("\n\n");
}
export function responseText(reply: Reply) {
  return [reply.text, fileList(reply.documents)].filter(Boolean).join("\n\n");
}
export function transferText(chat: Chat, turn: Turn, reply: Reply, whole: boolean) {
  const section = ["问题\n" + turn.prompt, "回答\n" + responseText(reply)].join("\n\n");
  if (!whole) return section;
  const lines = [chat.origin?.preview ?? chat.reference?.preview ?? ""];
  for (const item of chat.turns) {
    lines.push(item.context ? "交接资料\n" + item.context : "", "我\n" + item.prompt, fileList(item.files));
    for (const r of allReplies(item)) {
      if (r.status !== "done") continue;
      lines.push(
        (!item.replies.includes(r) ? "评审 · " : "") + sources[r.target.route].name + "\n" + responseText(r),
      );
    }
    if (item.id === turn.id) break;
  }
  return lines.filter(Boolean).join("\n\n");
}
// Search includes historical sources and reviewers. Neither of these
// should become an outgoing recipient when the user opens the result.
export function historyPlatforms(chat: Chat) {
  const found = new Set<Platform>();
  if (chat.origin) found.add(platformFor(chat.origin.target));
  if (chat.reference) found.add(platformFor(chat.reference.target));
  for (const turn of chat.turns)
    for (const r of allReplies(turn)) found.add(platformFor(r.target));
  return [...found];
}
export function matches(chat: Chat, query: string) {
  const needle = query.trim().toLocaleLowerCase();
  if (!needle) return true;
  const has = (s?: string) => s?.toLocaleLowerCase().includes(needle);
  return (
    has(chat.title) ||
    [chat.origin, chat.reference].some(source => source && (
      has(source.title) || has(source.preview) || has(source.target.model) ||
      has(platformName(platformFor(source.target))) || source.messages?.some(m => has(m.content))
    )) ||
    chat.turns.some(
      (t) =>
        has(t.prompt) ||
        has(t.context) ||
        has(t.criteria) ||
        t.files?.some((f) => has(f.text) || has(f.name)) ||
        allReplies(t).some(
          (r) =>
            has(r.text) ||
            has(r.target.model) ||
            has(r.modelUsed) ||
            has(platformName(platformFor(r.target))) ||
            has(sources[r.target.route].name) ||
            r.documents?.some((f) => has(f.name) || has(f.text)),
        ),
    )
  );
}
