import { useEffect, useMemo, useRef, useState } from "react";
import { Check, ExternalLink, LockKeyhole, Pencil, Plus, RefreshCw, Search } from "lucide-react";
import {
  ROUTES, accountFor, accountLabel, connectionFor, platformFor, platformName, platforms,
  sameAccount, sources, targetFor,
  type Catalog, type Platform, type Route, type Snapshot, type Target,
} from "./model";
import {
  accountsFor, catalogTarget, visibleIDs, catalogKey, chooseModel, defaultModel, invalidateCatalog, modelNames, resolveRule, useCatalog,
} from "./catalog";
import { Avatar, Dialog, IconButton, Spinner, Warning, useOperation } from "./kit";
import { useShell, type Panel } from "./shell";
import { reason, request } from "./transport";
import { AccountDetails } from "./account-details";
import { AgentSettings } from "./agent-settings";
import "./account-settings.css";

const assistants = ROUTES.filter(route => !sources[route].api);
const providers = ROUTES.filter(route => sources[route].api);
const logins = assistants.filter(route => route !== "pi");
const groups: { title: string; routes: Route[] }[] = [
  { title: "OpenAI", routes: ["codex"] },
  { title: "Google", routes: ["antigravity", "gemini"] },
  { title: "xAI", routes: ["grok"] },
  { title: "Cursor", routes: ["cursor"] },
  { title: "DeepSeek", routes: ["deepseek"] },
  { title: "智谱", routes: ["glm"] },
];

type Editor = { route: Route; current?: Target };
type AccountProps = { initial?: Route; accountID?: string; onModels: (target: Target) => void };

function initialEditor(snap: Snapshot, route?: Route, accountID?: string): Editor | undefined {
  if (accountID) {
    const item = snap.workspace.accounts?.find(a => a.target.accountID === accountID && (!route || a.target.route === route));
    if (item) return { route: item.target.route, current: item.target };
  } else if (route && route !== "pi") {
    const existing = sources[route].api && (snap.connections[route].available || snap.workspace.models?.[route]);
    return { route, current: existing ? targetFor(snap, route) : undefined };
  }
}

// Keep the collaboration editor mounted. A quick account edit opens directly,
// without an intermediate settings screen or nested form.
export function RecipientSettings({ initial, close }: {
  initial: Extract<Panel, { type: "settings" }>; close: () => void;
}) {
  const { snap, toast } = useShell();
  const [editor, edit] = useState(() => initialEditor(snap, initial.route, initial.accountID));
  const [target, setTarget] = useState(initial.target);
  const [agents, setAgents] = useState(initial.tab === "agents");
  function accounts() { setAgents(false); setTarget(undefined); }
  if (editor) return (
    <AccountDialog key={editor.route} {...editor} choose={route => edit({ route })}
      close={close} done={message => { close(); if (message) toast(message); }} />
  );
  return (
    <Dialog title="账号与模型" size="wide" close={close} subtitle="关闭后继续编辑，已填内容会保留。">
      {agents
        ? <AgentSettings initial={target} onAccounts={accounts} onModels={t => {setAgents(false); setTarget(t)}} />
        : target ? <ModelSettings initial={target} onAccounts={accounts}
            onAgents={t => {setAgents(true); setTarget(t)}} />
        : <AccountSettings onModels={setTarget} />}
    </Dialog>
  );
}

export function AccountSettings({ initial, accountID, onModels }: AccountProps) {
  const { snap } = useShell();
  const named = snap.workspace.accounts ?? [];
  const available = ROUTES.filter(route => route !== "pi" && snap.connections[route].available);
  const [editor, edit] = useState<Editor | undefined>(() => initialEditor(snap, initial, accountID));
  const [warning, warn] = useState(accountID && !editor ? "这个账号已移除。原对话仍保留在本机。" : "");
  const first = logins.find(route => snap.connections[route].available) ?? providers[0];

  function modelLink(target: Target, label: string) {
    return <button type="button" className="text-button" aria-label={"查看 " + label + " 的模型"}
      onClick={() => onModels(target)}>可用模型</button>;
  }
  function account(current: Target) {
    const { route, accountID } = current;
    const meta = sources[route];
    const live = !accountID && !meta.api;
    const name = accountID ? accountLabel(snap, current) : live ? meta.name : meta.name + " 原有密钥";
    const sameName = named.some(item => item.name === name && item.target.accountID !== accountID);
    const label = sameName ? meta.name + " · " + name : name;
    const { available, remembered } = connectionFor(snap, current);
    const status = meta.api
      ? !available ? "缺少密钥" : remembered ? "Mac 钥匙串" : "临时密钥"
      : available ? (live ? "当前登录" : "发送前核对身份") + " · 经 " + meta.name : "未安装 " + meta.name;
    const forModel = platforms.flatMap(platform => accountsFor(snap, platform)).find(t =>
      sameAccount(t,current) && platformFor(t) === platformFor(current)) ??
      platforms.flatMap(platform => accountsFor(snap, platform)).find(t => sameAccount(t,current));
    return (
      <div key={accountID || route} className="fp-account-row">
        <Avatar route={route} />
        <div className="grow">
          <strong>{meta.account}{!live && " · " + (accountID ? name : "原有密钥")}</strong>
          <small className="account-status">{meta.api && meta.billing + " · "}{status}</small>
          {!editor && <AccountDetails target={current} />}
        </div>
        <div className="fp-account-actions">
          {available && forModel && modelLink(forModel, label)}
          {meta.api && !available && (
            <button type="button" className="text-button" onClick={() => edit({ route, current })}>补充密钥</button>
          )}
          {live ? (
            <button className="flat-action" type="button" aria-label={"绑定 " + meta.name + " 账号"}
              onClick={() => edit({ route })}>绑定账号</button>
          ) : (
            <IconButton label={"管理 " + label} onClick={() => edit({ route, current })}><Pencil /></IconButton>
          )}
        </div>
      </div>
    );
  }

  return (
    <div className="fp-accounts">
      <div className="fp-settings-line">
        <h3>服务商与账号</h3>
        <button type="button" className="text-button" onClick={() => edit({ route: first })}>
          <Plus size={15} />添加账号
        </button>
      </div>
      <p className="help">订阅和 API 分开计费。切换本机登录后，可绑定新账号并在 Agent 中选择。</p>
      <Warning value={warning} />
      {!named.length && !available.length && (
        <p className="fp-empty-accounts help">可以绑定本机登录，或添加 DeepSeek、智谱 GLM、Gemini 的 API 密钥。</p>
      )}
      {groups.map(group => {
        const rows = group.routes.flatMap(route => [
          ...named.filter(item => item.target.route === route).map(item => item.target),
          ...(available.includes(route) ? [targetFor(snap,route)] : []),
        ]);
        if (!rows.length) return null;
        return (
          <section key={group.title} className="fp-provider">
            <header className="row">
              <h4 className="grow">{group.title}</h4>
              {group.routes.includes("gemini") && (
                <button type="button" className="text-button" onClick={() => edit({route:"gemini"})}>
                  <Plus size={13}/>添加 Gemini API
                </button>
              )}
            </header>
            {rows.map(account)}
          </section>
        );
      })}
      {editor && (
        <AccountDialog key={editor.route} {...editor} choose={route => edit({ route })}
          close={() => edit(undefined)} done={message => { edit(undefined); warn(message) }} />
      )}
    </div>
  );
}

type Probe = { accountID?: string; identity?: string; probeID?: string };
function setKey(target: Target, key: string, remembered: boolean) {
  return request("key.set", { route: target.route, accountID: target.accountID, key, remembered });
}

type DialogProps = Editor & { choose: (route: Route) => void; close: () => void; done: (message: string) => void };
function AccountDialog({ route, current, choose, close, done }: DialogProps) {
  const { snap, project, workspaceID, refresh, toast } = useShell();
  const meta = sources[route];
  const stored = current && connectionFor(snap, current);
  const previousName = current && accountFor(snap, current)?.name;
  const named = !current || !!current.accountID;
  const [name, setName] = useState(previousName || "");
  const [secret, setSecret] = useState("");
  const [remembered, remember] = useState(stored?.remembered ?? false);
  const [checking, setChecking] = useState(false);
  const [unverified, setUnverified] = useState(false);
  const [login, setLogin] = useState<"start" | "confirm" | "waiting">("start");
  const [verified, verify] = useState<Probe>();
  const [deleting, setDeleting] = useState(false);
  const form = useRef<HTMLFormElement>(null);
  const pendingLogin = useRef(false);
  const op = useOperation();

  useEffect(() => () => {
    if (pendingLogin.current) {
      pendingLogin.current = false;
      void request("native.cancelLogin").catch(() => toast("请在原应用确认是否已取消登录。"));
    }
  }, []);

  async function check() {
    verify(undefined);
    invalidateCatalog(undefined, route);
    setChecking(true);
    const probe = await request<Probe>("connection.probe", { route, projectID: project.id, workspaceID })
      .finally(() => setChecking(false));
    if (!probe.accountID || !probe.probeID) throw Error("无法确认登录身份，请先在原应用登录后再检查。");
    if (current && probe.accountID !== current.accountID)
      throw Error("本机登录与这个账号不一致，请在原应用切回后再检查。");
    if (!current && snap.workspace.accounts?.some(a => a.target.accountID === probe.accountID))
      throw Error("这个账号已添加。要绑定其他账号，请先切换登录。");
    verify(probe);
  }

  async function signIn() {
    verify(undefined);
    invalidateCatalog(undefined, route);
    setLogin("waiting");
    pendingLogin.current = true;
    try {
      await request("native.login", { route });
      if (!pendingLogin.current || !form.current) return;
    } catch (error) {
      if (pendingLogin.current) throw error;
      return;
    } finally {
      pendingLogin.current = false;
      setLogin("start");
    }
    await check();
  }

  function cancelLogin() {
    if (!pendingLogin.current) return;
    pendingLogin.current = false;
    void request("native.cancelLogin").catch(() => op.setError("未能确认取消，请检查原应用。"));
  }

  async function finish(success: string, warning = "") {
    if (!meta.api) invalidateCatalog(undefined, route);
    try {
      await refresh();
    } catch {
      warning += "操作已完成，列表未刷新。请重新打开设置，不必重复保存。";
    }
    if (form.current) {
      done(warning);
      if (!warning) toast(success);
    } else if (warning) {
      toast(warning);
    }
  }

  async function save(skipValidation = false) {
    const label = name.trim();
    if (named && !label) throw Error("请填写账号名称");
    if (named && snap.workspace.accounts?.some(a =>
      a.target.accountID !== current?.accountID && a.name === label && a.target.route === route))
      throw Error("这个名称已在使用，请更换名称。");
    if (!meta.api && !current && !verified?.accountID) throw Error("请先检查本机登录。");

    const key = secret.trim();
    let warning = "";
    let model = "";
    if (meta.api && !current && !key) throw Error("请填写 API 密钥");
    if (key) {
      if (skipValidation && unverified) {
        model = meta.model;
        warning = "密钥已保存，模型待检查。请在「可用模型」中刷新并确认。";
      } else {
        setUnverified(false);
        setChecking(true);
        try {
          const catalog = await request<Catalog>("account.validate", { route, key });
          model = defaultModel(catalog.models)?.id;
          if (!model) throw Error("服务没有返回可用型号");
          warning = catalog.billingNotice || "";
        } catch (error) {
          setUnverified(true);
          throw Error("未能确认可用模型。请检查密钥或稍后重试。" + reason(error).replaceAll(key, "…"));
        } finally {
          setChecking(false);
        }
        if (!form.current) return;
      }
    }

    // Only newly added API accounts get a fresh, independent credential slot.
    const target = current ?? { route, model, accountID: meta.api
      ? Array.from(crypto.getRandomValues(new Uint8Array(16)), byte => byte.toString(16).padStart(2, "0")).join("")
      : verified?.accountID };
    if (key) {
      await setKey(target, key, !!current && remembered);
      invalidateCatalog(undefined, route, target.accountID ?? "");
      setSecret("");
      setUnverified(false);
    }
    try {
      if (named && (!current || label !== previousName))
        await request("target.save", {
          target, name: label, makeDefault: false,
          ...(!meta.api && !current ? { projectID: project.id, workspaceID, probeID: verified?.probeID } : {}),
        });
    } catch (error) {
      if (key && !current) {
        try {
          await setKey(target, "", false);
        } catch {
          throw Error("账号保存失败，未能确认已清除新密钥。请在钥匙串中检查 FewPeers。");
        }
      } else if (key) {
        await refresh();
        throw Error("已更新密钥，但账号名称未保存，请核对后再试。");
      }
      throw error;
    }
    // A durable credential must always have a corresponding saved account.
    if (!current && key && remembered) {
      try {
        await setKey(target, key, true);
      } catch {
        warning += "账号已添加，但未能确认密钥已存入钥匙串。本次可用，请重新输入密钥后保存。";
      }
    }
    await finish(current ? "账号设置已保存。" : "账号已添加。", warning);
  }

  async function remove() {
    if (!current) return;
    if (meta.api) {
      await setKey(current, "", false);
      invalidateCatalog(undefined, route, current.accountID ?? "");
    }
    if (current.accountID) {
      try {
        await request("account.remove", { target: current });
      } catch (error) {
        if (meta.api) await refresh();
        throw error;
      }
    }
    await finish("已移除，对话历史已保留。");
  }

  const canCancel = !op.busy || checking || login === "waiting";
  function dismiss() {
    if (!canCancel) return;
    cancelLogin();
    close();
  }
  const disabled = !current ? (meta.api ? !secret.trim() : !verified?.accountID)
    : !secret.trim() && (!named || name.trim() === previousName);
  const installed = snap.connections[route].available;
  return (
    <Dialog title={!current ? "添加账号" : named ? "管理账号" : "管理密钥"} close={dismiss}
      subtitle={current ? meta.name + " · " + meta.account : undefined}>
      <form className="form fp-account-form" ref={form} onSubmit={op.submit(() => deleting ? remove() : save())}>
        {!current && [logins, providers].map((group, index) => (
          <div key={index} className="fp-source-options" role="group" aria-label={index ? "API 服务" : "本机登录"}>
            <span>{index ? "API 密钥" : "本机登录"}</span>
            {group.map(item => (
              <button key={item} type="button" disabled={op.busy} aria-pressed={route === item}
                onClick={() => choose(item)}><Avatar route={item} size={17} />{sources[item].name}</button>
            ))}
          </div>
        ))}
        {named && (
          <label>账号名称
            <input data-focus autoComplete="off" value={name} maxLength={32} placeholder="例如，个人或工作"
              disabled={op.busy || deleting} onChange={event => setName(event.target.value)} />
          </label>
        )}
        {!deleting && (meta.api ? (
          <>
            <label>API 密钥
              <input type="password" autoComplete="off" autoCapitalize="none" spellCheck={false}
                disabled={op.busy} value={secret} onChange={event => {
                  setSecret(event.target.value); setUnverified(false); op.setError("");
                }} placeholder={stored?.available ? "已配置，输入新密钥可替换" : "粘贴你的 API 密钥"} />
            </label>
            <p className="micro">{meta.note} 按量计费。保存时仅查询型号，不发送问题。</p>
            <label className="check">
              <input type="checkbox" checked={remembered} disabled={op.busy || (!!stored?.available && !secret)}
                onChange={event => remember(event.target.checked)} />
              <LockKeyhole size={14} />保存在这台 Mac 的钥匙串
            </label>
            <p className="micro">未勾选时仅本次使用。{current ? "更换账号请用「添加账号」。" : ""}</p>
          </>
        ) : (
          <>
            <p className="help">{installed ? meta.note : "未安装 " + meta.name + "。请安装后重新打开 FewPeers。"}</p>
            {installed && (login === "confirm" ? (
              <div className="fp-login-confirm">
                <p>继续会打开浏览器，可能改变 {meta.name} 的本机登录，影响其他使用它的应用。</p>
                <div className="actions">
                  <button className="button secondary" type="button" onClick={() => setLogin("start")}>返回</button>
                  <button className="button primary" type="button" onClick={() => void op.run(signIn)}>继续登录</button>
                </div>
              </div>
            ) : login === "waiting" ? (
              <div className="row"><Spinner /><span className="grow">请在浏览器完成登录</span>
                <button type="button" className="text-button" onClick={cancelLogin}>取消登录</button>
              </div>
            ) : (
              <div className="row">
                <button className="button secondary" type="button" disabled={op.busy}
                  onClick={() => void op.run(check)}>检查本机登录</button>
                <button className="flat-action" type="button" disabled={op.busy} onClick={() => {
                  op.setError(""); verify(undefined); setLogin("confirm");
                }}><ExternalLink size={14} />浏览器登录</button>
              </div>
            ))}
            {verified && <p className="success"><Check size={15} />已确认身份{verified.identity && " · " + verified.identity}</p>}
          </>
        ))}
        {deleting && <p className="help">{meta.api ? "将清除此账号的密钥。" : "不会退出原应用的登录。"}
          对话历史会保留，原对话无法再使用这个账号。</p>}
        <Warning value={op.error} />
        <div className="actions">
          {current && !deleting && (
            <button type="button" className="text-button danger-text" disabled={op.busy}
              onClick={() => { setDeleting(true); op.setError("") }}>{named ? "移除账号" : "移除密钥"}</button>
          )}
          {unverified && !deleting && (
            <button type="button" className="text-button" disabled={op.busy}
              onClick={() => void op.run(() => save(true))}>仅保存，稍后检查</button>
          )}
          <div className="grow" />
          <button type="button" className="button secondary" disabled={!canCancel} onClick={() => {
            if (deleting) setDeleting(false);
            else dismiss();
          }}>取消</button>
          <button type="submit" className={"button " + (deleting ? "danger" : "primary")}
            disabled={op.busy || (!deleting && (disabled || login !== "start"))}>
            {op.busy && <Spinner />}{deleting ? "确认移除" : current ? "保存更改" : "保存账号"}
          </button>
        </div>
      </form>
    </Dialog>
  );
}

type ModelProps = { initial?: Target; onAccounts: () => void; onAgents?: (t: Target) => void };

export function ModelSettings({ initial, onAccounts, onAgents }: ModelProps) {
  const { snap, project, workspaceID = "" } = useShell();
  const [scope, setScope] = useState("global");
  const [selection, select] = useState(() => {
    const target = initial ?? snap.workspace.default ?? platforms.flatMap(p => accountsFor(snap, p))
      .find(t => connectionFor(snap, t).available);
    return { platform: target ? platformFor(target) : platforms[0], target };
  });
  const { platform } = selection;
  const accounts = accountsFor(snap, platform);
  const selected = accounts.find(t => selection.target && sameAccount(t, selection.target));
  const workspaceName = project.workspaces?.find(item => item.id === workspaceID)?.name ?? "主工作区";
  const available = selected && connectionFor(snap, selected).available;
  function changePlatform(next: Platform) {
    const options = accountsFor(snap, next);
    const target = options.find(t => selected && sameAccount(t, selected)) ??
      options.find(t => connectionFor(snap, t).available) ?? options[0];
    select({ platform: next, target });
  }
  function label(target: Target) {
    const meta = sources[target.route];
    const name = target.accountID ? accountLabel(snap, target) : meta.api ? "原有密钥" : "当前登录";
    if (target.executor === "fewpeers") return meta.name + " 订阅 · " + name;
    if (target.route === "pi") return meta.account;
    if (!meta.api) return meta.account + " · " + name;
    return [meta.name, meta.billing, name, !connectionFor(snap, target).available && "缺少密钥"]
      .filter(Boolean).join(" · ");
  }

  return (
    <div className="fp-models">
      <div className="fp-model-filters">
        <label>范围
          <select value={scope} aria-label="作用范围" onChange={event => setScope(event.target.value)}>
            <option value="global">全局</option>
            <option value="workspace">当前工作区 · {project.name} / {workspaceName}</option>
          </select>
        </label>
        <label>Agent
          <select value={platform} aria-label="平台" onChange={event => changePlatform(event.target.value as Platform)}>
            {platforms.map(item => <option value={item} key={item}>{platformName(item)}</option>)}
          </select>
        </label>
        <label>账号
          <select value={selected ? catalogKey("", "", selected) : ""} aria-label="账号" disabled={!accounts.length}
            onChange={event => select({ platform, target: accounts.find(t => catalogKey("", "", t) === event.target.value) })}>
            {!selected && <option value="" disabled>{accounts.length ? "请选择账号" : "暂无账号"}</option>}
            {accounts.map(target => {
              const id = catalogKey("", "", target);
              return <option key={id} value={id}>{label(target)}</option>;
            })}
          </select>
        </label>
      </div>
      {!selected || !available ? (
        <div className="fp-empty-accounts row">
          <p className="grow help">{platform !== "fewpeers" && !snap.connections[platform].available
            ? "未安装 " + platformName(platform) + "。请先安装并登录。"
            : selected ? "这个账号缺少密钥，请先补充。" : accounts.length ? "请选择要查看的账号。" : "请先为这个 Agent 选择账号。"}</p>
          {onAgents && !accounts.length ?
            <button type="button" className="text-button" onClick={() => onAgents(platform==="fewpeers"
              ? { route:"codex", executor:"fewpeers", model:"" } : targetFor(snap,platform))}>配置 Agent</button> :
            <button type="button" className="text-button" onClick={onAccounts}>管理账号</button>}
        </div>
      ) : (
        <ModelCatalog key={catalogKey(project.id, workspaceID, selected)} target={selected}
          local={scope === "workspace"} onAccounts={onAccounts} />
      )}
    </div>
  );
}

type CatalogProps = { target: Target; local: boolean; onAccounts: () => void };
function ModelCatalog({ target, local, onAccounts }: CatalogProps) {
  const { project, workspaceID = "" } = useShell();
  const { catalog, error, waiting, loading, reload } = useCatalog(project.id, workspaceID, target);
  return (
    <>
      {target.route === "pi" && <p className="help">模型和计费由 Pi 管理，可能产生 API 费用。</p>}
      <div className="fp-settings-line">
        <h3>对话中显示的模型</h3>
        <div className="row">
          {waiting && <span role="status">正在查询可用模型</span>}
          <IconButton label="刷新模型" disabled={loading} onClick={reload}>
            {loading ? <Spinner /> : <RefreshCw />}
          </IconButton>
        </div>
      </div>
      {error && (
        <div className="row">
          <Warning value={error} />
          <button type="button" className="text-button" onClick={onAccounts}>管理账号</button>
        </div>
      )}
      {catalog && (
        <ModelRuleEditor key={String(local)} catalog={catalog} target={target} local={local} loading={loading} />
      )}
    </>
  );
}

type RuleProps = { catalog: Catalog; target: Target; local: boolean; loading: boolean };
function ModelRuleEditor({ catalog, target, local, loading }: RuleProps) {
  const { snap, project, workspaceID = "", action, toast } = useShell();
  const [query, search] = useState("");
  const [chosen, choose] = useState<string>();
  const [subset, show] = useState<string[]>();
  const [makeDefault, setDefault] = useState(false);
  const op = useOperation();
  const scope = local ? { projectID: project.id, workspaceID } : {};
  const rule = resolveRule(snap, target, scope.projectID, scope.workspaceID);
  const global = snap.workspace.default;
  const defaultAccount = global && sameAccount(global, target) && platformFor(global) === platformFor(target);
  const { models } = catalog;
  const original = catalogTarget(models, rule?.target ?? (defaultAccount ? global : target));
  const billingNotice = (!catalog.confirmBilling && catalog.billingNotice) ||
    (catalog.fromCache && (target.route === "cursor" || target.route === "grok")
      ? "正在显示本地列表。请刷新模型，核实订阅计费后可设为默认连接。" : undefined);
  const names = useMemo(() => modelNames(models, target.route), [models, target.route]);
  const modelID = chosen ?? (original.model || defaultModel(models).id);
  const selected = models.find(model => model.id === modelID);
  const visible = subset ?? visibleIDs(models, rule);
  const shown = models.filter(model => !visible.length || visible.includes(model.id));
  const needle = query.trim().toLowerCase();
  const matches = models.filter(model => (names.get(model.id) + " " + model.id).toLowerCase().includes(needle));
  const disabled = loading || op.busy;
  // Editing a local visibility rule never starts inference. A billing
  // warning still prevents activating a connection as the global default.
  const unchangedBlocked = !!billingNotice && !chosen && !subset;

  function toggle(id: string, checked: boolean) {
    // A changed default alone must not drop a curated list when some models are temporarily absent.
    if (checked && (!visible.length || visible.includes(id))) return;
    const ids = new Set(visible.length ? visible : models.map(model => model.id));
    if (checked) ids.add(id);
    else ids.delete(id);
    show(models.every(model => ids.has(model.id)) ? [] : [...ids]);
  }

  async function save(reset = false) {
    if (reset && local) {
      await action("models.save", { ...scope, target, action: "reset" });
    } else {
      if (!selected || disabled) return;
      await action("models.save", {
        ...scope,
        target: selected.id === original.model ? original : chooseModel(target, selected),
        visible,
        makeDefault: !local && !billingNotice && makeDefault,
      });
    }
    choose(undefined);
    show(undefined);
    setDefault(false);
    toast(reset ? "已恢复全局设置。" : "模型设置已保存。");
  }

  return (
    <div className="fp-model-rule">
      {catalog.confirmBilling && <p className="help">{catalog.billingNotice}</p>}
      <Warning value={billingNotice} />
      {!selected && <Warning value={"原默认型号 " + modelID + " 当前不可用，请重新选择默认模型。"} />}
      <div className="fp-settings-line fp-model-search">
        <label>
          <Search size={15} />
          <input type="search" value={query} aria-label="搜索模型" placeholder="搜索模型"
            onChange={event => search(event.target.value)} />
        </label>
        <div className="row">
          <span>已显示 {shown.length} / {models.length}</span>
          {!!visible.length && (
            <button type="button" className="text-button" disabled={disabled}
              onClick={() => show([])}>显示全部</button>
          )}
        </div>
      </div>
      <div className="fp-model-list">
        {!matches.length && <p className="help">没有符合搜索条件的模型。</p>}
        {matches.map(model => {
          const current = model.id === modelID;
          const name = names.get(model.id) || model.id;
          return (
            <div className="fp-model-row" key={model.id}>
              <label>
                <input type="checkbox" aria-label={"显示 " + name} checked={!visible.length || visible.includes(model.id)}
                  disabled={disabled || current || !selected} onChange={event => toggle(model.id, event.target.checked)} />
                <span title={model.id}>{name}{name !== model.id && <small>{model.id}</small>}</span>
              </label>
              {current ? <span>默认模型</span> : (
                <button type="button" className="text-button" aria-label={"设 " + name + " 为默认"}
                  disabled={disabled} onClick={() => { choose(model.id); toggle(model.id, true) }}>设为默认</button>
              )}
            </div>
          );
        })}
      </div>
      <p className="help">{visible.length
        ? "只显示勾选的模型。新增型号默认隐藏，可在这里勾选。"
        : "自动显示此账号新增的可用模型。"} 默认模型始终显示。</p>
      <Warning value={op.error} />
      <div className="fp-settings-line fp-save-rule">
        {local ? rule?.projectID ? (
          <button type="button" className="text-button" disabled={op.busy}
            onClick={() => void op.run(() => save(true))}>恢复全局设置</button>
        ) : <span>当前沿用全局设置，保存后只影响这个工作区。</span>
          : defaultAccount ? <span>新对话默认使用这个平台和账号。</span> : (
            <label className="check">
              <input type="checkbox" checked={!billingNotice && makeDefault} disabled={disabled || !!billingNotice}
                onChange={event => setDefault(event.target.checked)} />设为新对话的默认连接
            </label>
          )}
        <button type="button" className="button primary" disabled={disabled || !selected || unchangedBlocked}
          onClick={() => void op.run(() => save())}>{op.busy && <Spinner />}保存设置</button>
      </div>
    </div>
  );
}
