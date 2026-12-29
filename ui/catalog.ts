import {
  connectionFor,
  accountsFor,
  platformFor,
  sources,
  targetFor,
  type Platform,
  type Target,
  type Snapshot,
  type Route,
  type Catalog,
  type Material,
  type ModelRule,
  type ModelInfo,
} from "./model";
import { useEffect, useRef, useState } from "react";
import { reason, request } from "./transport";
import { linkedAccounts } from "./agent-links";

// A snapshot can populate a picker, never authorize a request. Only a live
// response in this process, for this exact credential and location, is fresh.
type Entry = { at: number; pending?: Promise<Catalog>; value?: Catalog };
const cache = new Map<string, Entry>();
const displayed = new WeakMap<Target, { key: string; choice: Target }>();
const prefix = "fewpeers.models.v1:";
const freshnessMS = 180000;
const maxSlots = 120;
const modelCode = /^[a-z0-9][a-z0-9_./:+@-]{0,143}$/i;
const optionCode = /^[a-z0-9][a-z0-9._-]{0,47}$/i;
const loginKey = /^[a-f0-9]{32}$/;
const changedLogin = "本机登录已变化。请切回原账号，或另开对话选择新的账号。";

function isLoginID(id: unknown): id is string {
  return typeof id === "string" && loginKey.test(id);
}

export function catalogKey(p: string, w: string, t: Target) {
  const slot = [p, w, platformFor(t), t.route, t.accountID ?? ""].join("|");
  return t.loginID === undefined ? slot : slot + "|" + (isLoginID(t.loginID) ? t.loginID : "!");
}

// Project/credential changes also detach in-flight replies. A late response
// must not repopulate either store after the user changes the connection.
export function invalidateCatalog(projectID?: string, route?: Route, accountID?: string) {
  clearCatalogs(key => {
    const [project, , , source, slot] = key.split("|");
    return (!projectID || project === projectID) && (!route || route === source)
      && (accountID === undefined || accountID === slot);
  });
}

export function invalidateWorkspaceCatalog(projectID: string, workspaceID: string) {
  clearCatalogs(key => {
    const [project, workspace] = key.split("|");
    return project === projectID && workspace === workspaceID;
  });
}

// Keep the concrete choice tied to the draft object after the picker closes.
// A later catalogue lookup must not replace what the picker showed.
export function rememberDisplayedChoice(project: string, workspace: string, target: Target, choice: Target) {
  displayed.set(target, { key: catalogKey(project, workspace, target), choice });
}

export function lastDisplayedChoice(project: string, workspace: string, target: Target) {
  const seen = displayed.get(target);
  return seen?.key === catalogKey(project, workspace, target) ? seen.choice : target;
}

function clearCatalogs(matches: (key: string) => boolean, keepInMemory?: string) {
  for (const key of cache.keys()) if (key !== keepInMemory && matches(key)) cache.delete(key);
  try {
    for (const name of Object.keys(localStorage))
      if (name.startsWith(prefix) && matches(name.slice(prefix.length))) localStorage.removeItem(name);
  } catch {
    // Private or storage-disabled windows can work with just the live cache.
  }
}

function snapshotModels(rows: ModelInfo[]) {
  if (!Array.isArray(rows) || rows.length === 0 || rows.length > 2000) return;
  const models: ModelInfo[] = [];
  const ids = new Set<string>();
  const validOption = (s: unknown) => typeof s === "string" && optionCode.test(s);
  for (const row of rows) {
    if (!row || typeof row.id !== "string" || !modelCode.test(row.id) || ids.has(row.id)) return;
    ids.add(row.id);
    const { id, name, defaultEffort, fastTier, efforts } = row;
    if (typeof name !== "string" || name.length > 256 || /[\x00-\x1f]/.test(name) ||
        (efforts !== undefined && (!Array.isArray(efforts) || efforts.length > 64 || !efforts.every(validOption))) ||
        (defaultEffort !== undefined && !validOption(defaultEffort)) ||
        (fastTier !== undefined && !validOption(fastTier))) return;
    // Allowlist fields instead of serializing a provider response. In
    // particular, never retain a balance, plan, login or billing decision.
    models.push({ id, name, default: row.default === true, efforts, defaultEffort, fastTier,
      ...(row.imageOutput === true ? { imageOutput: true } : {}),
      ...(typeof row.imageInput === "boolean" ? { imageInput: row.imageInput } : {}) });
  }
  return models;
}

function remember(key: string, models: ModelInfo[], loginID?: string) {
  try {
    const clean = snapshotModels(models);
    if (!clean) return;
    // The opaque ID binds the unnamed slot across restarts. It contains
    // no account address, login credentials, plan or billing decision.
    const saved = JSON.stringify(isLoginID(loginID) ? { models: clean, loginID } : clean);
    if (saved.length > 512 * 1024) return;
    const others = Object.keys(localStorage).filter(k => k.startsWith(prefix) && k !== prefix + key);
    while (others.length >= maxSlots) localStorage.removeItem(others.shift()!);
    localStorage.setItem(prefix + key, saved);
  } catch {
    // A full cache must never turn a successful live lookup into an error.
  }
}

function entryFor(key: string, expectedLogin?: string): Entry {
  const prior = cache.get(key);
  if (prior) {
    if (expectedLogin && prior.value && prior.value.loginID !== expectedLogin) {
      prior.value = undefined;
      prior.at = 0;
    }
    return prior;
  }
  for (const [slot, entry] of cache) {
    if (cache.size < maxSlots) break;
    if (!entry.pending) cache.delete(slot);
  }
  const entry: Entry = { at: 0 };
  cache.set(key, entry);
  try {
    const saved = localStorage.getItem(prefix + key);
    const parsed = saved && saved.length <= 512 * 1024 && JSON.parse(saved);
    const models = parsed && snapshotModels(Array.isArray(parsed) ? parsed : parsed.models);
    const loginID = parsed?.loginID;
    if (loginID !== undefined && !isLoginID(loginID)) return entry;
    if (models && (expectedLogin === undefined || expectedLogin === loginID)) entry.value = { models, loginID, fromCache: true };
  } catch {
    // Corrupt data is a cache miss. Never use it for routing.
  }
  return entry;
}

export function cachedCatalog(p: string, w: string, t: Target) {
  return entryFor(catalogKey(p, w, t), t.loginID).value;
}
export function pendingCatalog(p: string, w: string, t: Target) {
  return cache.get(catalogKey(p, w, t))?.pending;
}
export function loadCatalog(
  projectID: string,
  workspaceID: string,
  target: Target,
  force = false,
): Promise<Catalog> {
  if (target.loginID !== undefined && (!isLoginID(target.loginID) || target.accountID || sources[target.route].api))
    return Promise.reject(Error(changedLogin));
  const key = catalogKey(projectID, workspaceID, target);
  const entry = entryFor(key, target.loginID);
  if (entry.pending) return entry.pending;
  const age = Date.now() - entry.at;
  if (!force && entry.value && entry.at && age >= 0 && age < freshnessMS) return Promise.resolve(entry.value);
  entry.at = 0;
  entry.pending = request<Catalog>("models.list", {
    projectID,
    workspaceID,
    target: {
      route: target.route, model: "", accountID: target.accountID, executor: target.executor,
      ...(target.loginID ? { loginID: target.loginID } : {}),
    },
  }).then((catalog) => {
    if (cache.get(key) !== entry) throw Error("账号或工作目录已变化，请重新获取可用模型。");
    if (target.loginID && catalog.loginID !== target.loginID) throw Error(changedLogin);
    if (catalog.loginID !== undefined && (!isLoginID(catalog.loginID) || target.accountID || sources[target.route].api))
      throw Error("未能核实模型目录的登录身份，请重新检查账号。");
    if (!catalog.models?.length) throw Error("这个账号没有返回可用型号。");
    if (!target.loginID && entry.value?.loginID && entry.value.loginID !== catalog.loginID) {
      if (!force || !catalog.loginID)
        throw Error("本机登录已变化。请核对账号，再手动刷新模型列表。");
      // Keep the live request attached, but remove its old disk entry
      // before attempting a replacement. Storage may be full or the new
      // result may contain fields that cannot be persisted.
      clearCatalogs(slot => {
        const [project, workspace, , route] = slot.split("|");
        return project === projectID && workspace === workspaceID && route === target.route;
      }, key);
    }
    entry.value = catalog;
    entry.at = Date.now();
    remember(key, catalog.models, catalog.loginID);
    if (!target.loginID && catalog.loginID) {
      // A pinned reader can reuse a confirmed list, but never an in-flight
      // request made for whichever login happens to be active.
      const pinned = catalogKey(projectID, workspaceID, { ...target, loginID: catalog.loginID });
      const exact = entryFor(pinned, catalog.loginID);
      if (!exact.pending) {
        exact.at = entry.at;
        exact.value = catalog;
        remember(pinned, catalog.models, catalog.loginID);
      }
    }
    return catalog;
  }).finally(() => {
    entry.pending = undefined;
  });
  return entry.pending;
}

// Both pickers show the previous successful list synchronously. Explicit
// refresh keeps the old options available, including on failure. Submission
// still uses loadCatalog and must obtain a fresh, matching response.
export function useCatalog(project: string, workspace: string, target: Target, active = true, epoch = 0) {
  const key = catalogKey(project, workspace, target);
  const [result, setResult] = useState<{ key: string; error?: string; loading?: boolean }>();
  const manual = useRef("");
  const [revision, refresh] = useState(0);
  const stored = active ? cachedCatalog(project, workspace, target) : undefined;
  useEffect(() => {
    const force = manual.current === key;
    manual.current = "";
    if (!active) return;
    const prior = cachedCatalog(project, workspace, target);
    if (prior && !force) {
      setResult({ key });
      return;
    }
    let here = true;
    setResult({ key, loading: true });
    loadCatalog(project, workspace, target, force).then(
      () => { if (here) setResult({ key }); },
      error => { if (here) setResult({ key, error: reason(error) }); },
    );
    return () => { here = false; };
  }, [key, active, revision, epoch]);
  const view = active && result?.key === key ? result : undefined;
  return {
    catalog: stored, error: view?.error, loading: !!view?.loading,
    waiting: active && !stored && !view?.error,
    reload: () => { manual.current = key; refresh(n => n + 1); },
  };
}

// Only an open FewPeers menu needs the other linked accounts. Keep their
// lookups independent of the selected model, including on a partial failure.
export function useOtherCatalogs(project: string, workspace: string, accounts: Target[], epoch = 0) {
  const [revision, setRevision] = useState<number>();
  const [results, setResults] = useState<Record<string, string>>({});
  const keys = accounts.map(t => catalogKey(project, workspace, t));
  const scope = keys.join(",");
  useEffect(() => {
    if (revision === undefined || !accounts.length) return;
    let closed = false;
    let cursor = 0;
    setResults({});
    async function worker() {
      while (!closed && cursor < accounts.length) {
        const index = cursor++;
        let error = "";
        try {
          await loadCatalog(project, workspace, accounts[index], !!revision);
        } catch (cause) {
          error = reason(cause);
        }
        if (!closed) setResults(previous => ({ ...previous, [keys[index]]: error }));
      }
    }
    void worker();
    void worker();
    return () => { closed = true; };
  }, [scope, epoch, revision]);
  const rows = revision === undefined ? [] : accounts.map((target, index) => ({
    target,
    catalog: cachedCatalog(project, workspace, target),
    error: results[keys[index]],
  }));
  return {
    rows,
    loading: rows.some(row => row.error === undefined),
    setOpen: (open: boolean) => setRevision(open ? 0 : undefined),
    reload: () => setRevision(n => n === undefined ? n : n + 1),
  };
}

// Warm only installed, enabled native accounts. Never start a model turn,
// probe API keys, or launch a second discovery for a credential in flight.
export function warmCatalogs(snap: Snapshot, project: string, workspace: string, selected: Target) {
  const waiting = (["pi", "cursor", "antigravity", "codex", "grok"] as const)
    .flatMap(platform => accountsFor(snap, platform))
    .filter(t => t.route !== selected.route && !t.accountID && !t.executor && !sources[t.route].api);
  let stopped = false;
  async function worker() {
    while (!stopped && waiting.length) {
      const t = waiting.shift()!;
      if (cachedCatalog(project, workspace, t) || pendingCatalog(project, workspace, t)) continue;
      try { await loadCatalog(project, workspace, t); } catch { /* Report errors when the user selects it. */ }
    }
  }
  const timer = window.setTimeout(() => { void worker(); void worker(); }, 250);
  return () => { stopped = true; clearTimeout(timer); };
}

function displayName(model: ModelInfo) {
  const name = model.name || model.id;
  // Only restore a missing numeric version if the rest of the model ID
  // exactly matches the label. Do not rewrite previews or vendor aliases.
  const id = model.id.split("/").at(-1)!;
  const simple = /^([a-z][a-z0-9]*(?:-[a-z][a-z0-9]*)*)-(\d+(?:\.\d+)*)$/i.exec(id);
  if (simple && simple[1].replaceAll("-", " ").toLowerCase() === name.toLowerCase())
    return name + (name.toLowerCase() === "gpt" ? "-" : " ") + simple[2];
  const parts = /^([a-z][a-z0-9]*)-(\d+(?:\.\d+)*)-([a-z][a-z0-9-]*)$/i.exec(id);
  if (parts && name.toLowerCase() === (parts[1] + " " + parts[3].replaceAll("-", " ")).toLowerCase())
    return name.replace(" ", " " + parts[2] + " ");
  return name;
}

export function modelNames(models: ModelInfo[], route: Route) {
  const names = new Map(models.map(m => [m.id, displayName(m)]));
  if (route !== "pi") return names;
  const groups = new Map<string, Set<string>>();
  for (const [id, name] of names) {
    const group = name.trim().toLowerCase();
    if (!groups.has(group)) groups.set(group, new Set());
    groups.get(group)!.add(id.split("/")[0]);
  }
  for (const [id, name] of names) {
    if (groups.get(name.trim().toLowerCase())!.size > 1)
      names.set(id, name + "（" + id.split("/")[0] + "）");
  }
  return names;
}

export { accountsFor, unfilteredAccountsFor } from "./model";
export function resolveRule(
  snap: Snapshot,
  t: Target,
  projectID = "",
  workspaceID = "",
): ModelRule | undefined {
  const rules = snap.workspace.modelRules?.filter(
    (r) =>
      r.target.route === t.route &&
      r.target.accountID === t.accountID &&
      platformFor(r.target) === platformFor(t),
  );
  return (
    rules?.find((r) => (r.projectID ?? "") === projectID && (r.workspaceID ?? "") === workspaceID) ??
    rules?.find((r) => !r.projectID)
  );
}
export function defaultChoice(snap: Snapshot, t: Target, projectID: string, workspaceID: string) {
  return { ...(resolveRule(snap, t, projectID, workspaceID)?.target ?? t) };
}
// Resolve aliases against the complete catalog, before applying visibility.
// A hidden literal must never be reinterpreted as a visible base model.
export function catalogTarget(models: ModelInfo[], t: Target): Target {
  const suffix = "-fast";
  if (t.route !== "cursor" || (t.model !== "auto" && !t.model.endsWith(suffix)) ||
      models.some(m => m.id === t.model)) return t;
  if (t.model === "auto") return models.some(m => m.id === "default") ? { ...t, model: "default" } : t;
  const baseID = t.model.slice(0, -suffix.length);
  const base = models.find(m => m.id === baseID);
  if (t.serviceTier || base?.fastTier !== "fast" || (t.effort && !base.efforts?.includes(t.effort))) return t;
  return { ...t, model: base.id, serviceTier: base.fastTier };
}

export function catalogID(models: ModelInfo[], route: Route, model: string) {
  return catalogTarget(models, { route, model }).model;
}

export function listedModel(models: ModelInfo[], t: Target) {
  const selected = catalogTarget(models, t);
  return models.find(m => m.id === selected.model);
}

export function visibleIDs(models: ModelInfo[], rule?: ModelRule) {
  if (!rule?.visible) return [];
  if (rule.target.route !== "cursor") return rule.visible;
  return [...new Set(rule.visible.map(id => catalogID(models, "cursor", id)))];
}

export function availableModels(catalog: Catalog | undefined, rule?: ModelRule) {
  const models = catalog?.models ?? [];
  const visible = new Set(visibleIDs(models, rule));
  return visible.size ? models.filter(m => visible.has(m.id)) : models;
}
export function chooseModel(t: Target, m: ModelInfo): Target {
  return {
    route: t.route,
    accountID: t.accountID,
    loginID: t.loginID,
    executor: t.executor,
    model: m.id,
    effort: m.defaultEffort && m.efforts?.includes(m.defaultEffort) ? m.defaultEffort : undefined,
  };
}
export function defaultModel(list: ModelInfo[]) {
  return list.find((item) => item.default) ?? list[0];
}

// Keep the picker, its submitted value and an explicitly moved draft on the
// same concrete model. A missing/withdrawn choice must never pick a substitute.
export function pickerSelection(t: Target, catalog?: Catalog, rule?: ModelRule, locked = false) {
  if (t.loginID && catalog?.loginID !== t.loginID) return { models: [], model: undefined, target: t };
  const models = availableModels(catalog, rule);
  const selected = catalogTarget(catalog?.models ?? [], t);
  const model = t.model ? models.find(m => m.id === selected.model) : locked ? undefined : defaultModel(models);
  const effort = t.effort ?? (!locked || sources[t.route].api || t.executor === "fewpeers" ? model?.defaultEffort : undefined);
  const target = {
    ...selected,
    ...(catalog?.loginID && !t.loginID && !t.accountID ? { loginID: catalog.loginID } : {}),
    ...(model ? { model: model.id, effort } : {}),
  };
  return { models, model, target };
}

export function displayedChoice(snap: Snapshot, t: Target, project: string, workspace: string): Target {
  // Another participant can refresh this catalogue without repainting
  // the original button. Move the last visible choice with the draft.
  const shown = lastDisplayedChoice(project, workspace, t);
  if (shown !== t) return shown;
  if (!connectionFor(snap, t).available || !linkedAccounts(snap, platformFor(t), [t]).length) return t;
  const catalog = cachedCatalog(project, workspace, t);
  if (!catalog) return t;
  const { model, target } = pickerSelection(t, catalog, resolveRule(snap, t, project, workspace));
  return model ? target : t;
}

export function checkModelMedia(model: ModelInfo | undefined, files: Material[]) {
  if (!model || !files.length) return;
  if (model.imageInput === false && files.some(f => f.kind === "image"))
    throw Error(model.name + " 不支持图片输入，请更换模型或移除图片。");
  if (model.imageOutput && files.some(f => f.kind === "file" || f.kind === "folder"))
    throw Error(model.name + " 只能处理文字和图片，无法读取文件或文件夹。");
}

export async function withModel(
  snap: Snapshot,
  t: Target,
  project: string,
  workspace: string,
  files: Material[] = [],
): Promise<Target> {
  if (!connectionFor(snap, t).available) throw Error("请先连接这位助手的账号。");
  const catalog = await loadCatalog(project, workspace, t);
  if (t.loginID && t.loginID !== catalog.loginID) throw Error(changedLogin);
  if (catalog.billingNotice && !catalog.confirmBilling) throw Error(catalog.billingNotice);
  const rule = resolveRule(snap, t, project, workspace);
  const list = availableModels(catalog, rule);
  const selected = catalogTarget(catalog.models, t);
  const model = selected.model ? list.find(m => m.id === selected.model) : defaultModel(list);
  if (!model) throw Error("所选型号当前不可用，请在模型列表里重新选择。");
  checkModelMedia(model, files);
  if (t.effort && !model.efforts?.includes(t.effort)) throw Error("所选思考程度不可用，请重新选择。");
  if (selected.serviceTier && model.fastTier !== selected.serviceTier) throw Error("快速模式不可用，请关闭后重试。");
  // A stored model may predate reasoning options. Compare and dispatch
  // its concrete default exactly like an explicit selection.
  return { ...selected, ...(catalog.loginID && !t.loginID && !t.accountID ? { loginID: catalog.loginID } : {}),
    model: model.id, effort: t.effort ?? chooseModel(t, model).effort };
}

// The add action prefers a different available platform, then a distinct
// model on one of the already chosen accounts. It never submits the question.
export function addition(
  snap: Snapshot,
  used: Target[],
  project: string,
  workspace: string,
  allowSame = false,
) {
  const candidates: Target[] = [];
  const unique = new Set<string>();
  for (const t of [
    ...used,
    ...(["codex", "antigravity", "pi", "grok", "cursor", "fewpeers"] as Platform[]).flatMap((p) =>
      accountsFor(snap, p),
    ),
  ]) {
    if (!connectionFor(snap, t).available) continue;
    if (linkedAccounts(snap, platformFor(t), [t]).length === 0) continue;
    const key = catalogKey(project, workspace, t);
    if (unique.has(key)) continue;
    unique.add(key);
    const catalog = cachedCatalog(project, workspace, t);
    if (catalog?.billingNotice) continue;
    const options = availableModels(catalog, resolveRule(snap, t, project, workspace));
    if (!used.some((s) => platformFor(s) === platformFor(t))) {
      // Do not propose an API through someone else's local executor, or
      // the same subscription a second time under a different platform.
      if (t.executor && t.executor !== "fewpeers") continue;
      if (!sources[t.route].api && used.some(u => u.route === t.route)) continue;
      // accountsFor already applies the user's connection order. A later
      // automatic preference for subscriptions must not undo a manual order.
      if (platformFor(t) === "fewpeers" && candidates.some(c => platformFor(c) === "fewpeers")) continue;
      candidates.push(defaultChoice(snap, t, project, workspace));
    } else if (catalog && used.some((u) => catalogKey(project, workspace, u) === key)) {
      for (const m of options) {
        const id = defaultModel(options)?.id;
        if (used.some((u) => catalogKey(project, workspace, u) === key && (catalogID(catalog.models, u.route, u.model) || id) === m.id)) continue;
        candidates.push(chooseModel(t, m));
        break;
      }
    }
  }
  const fresh = candidates.find(
    (t) =>
      !used.some((u) => platformFor(u) === platformFor(t)) &&
      !sources[t.route].api &&
      t.route !== "grok" &&
      t.route !== "cursor",
  );
  const next = fresh ?? candidates[0] ?? (allowSame ? used[0] : undefined);
  return next && { ...next };
}
