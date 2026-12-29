import { useEffect, useState } from "react";
import { RefreshCw } from "lucide-react";
import { locationFor } from "./locations";
import { connectionFor, sources } from "./model";
import type { Catalog, Chat, Snapshot, Target } from "./model";
import { useShell } from "./shell";
import { reason, request } from "./transport";
import { accountKey, daysEnding, filterRows, rate, summarize, usageRows } from "./usage-math";
import type { Totals, UsageRow } from "./usage-math";
import "./account-details.css";

export type AccountScope = { projectID: string; workspaceID?: string; accountEpoch?: number };
type Details = Pick<Catalog, "plan" | "limits" | "billingNotice"> & {
  email?: string;
  loginID?: string;
  credits?: { amount?: string; unlimited?: boolean };
  balances?: { currency: string; amount: string }[];
  notice?: string;
};
type Result = (Details & { at: number }) | { error: string };
const dateTime = new Intl.DateTimeFormat("zh-CN", { month: "numeric", day: "numeric", hour: "2-digit", minute: "2-digit" });
const count = new Intl.NumberFormat("zh-CN");

// Share the local seven-day calculation across settings rows for one immutable
// snapshot. Live account information is never kept in the snapshot or this map.
const history = new WeakMap<Chat[], { day: string; totals: Map<string, Totals> }>();
function recentUsage(chats: Chat[], target: Target) {
  const range = daysEnding(7);
  let cached = history.get(chats);
  if (cached?.day !== range.to) {
    const groups = new Map<string, UsageRow[]>();
    for (const row of filterRows(usageRows(chats), range)) {
      const id = accountKey(row.target);
      const group = groups.get(id) ?? [];
      group.push(row);
      groups.set(id, group);
    }
    const totals = new Map<string, Totals>();
    for (const [id, rows] of groups) totals.set(id, summarize(rows));
    cached = { day: range.to, totals };
    history.set(chats, cached);
  }
  return cached.totals.get(accountKey(target));
}

export function AccountDetails({ target }: { target: Target }) {
  const { snap, project, workspaceID, catalogEpoch } = useShell();
  const ready = connectionFor(snap, target)?.available;
  return (
    <div className="fp-account-details">
      {ready ? <AccountAllowance snap={snap} target={target} projectID={project.id} workspaceID={workspaceID}
        accountEpoch={catalogEpoch} showTotals /> : <LocalUsage chats={snap.workspace.chats} target={target} />}
    </div>
  );
}

function LocalUsage({chats, target}: {chats: Chat[]; target: Target}) {
  const totals = recentUsage(chats, target);
  const localLogin = !target.accountID && !sources[target.route].api;
  const usage = totals
    ? [totals.requests !== undefined && (totals.requestsPartial ? "已知 " : "") + count.format(totals.requests) + " 次请求",
       totals.tokens !== undefined && count.format(totals.tokens) + " Token"].filter(Boolean).join(" · ")
    : "";
  return (
    <small>{localLogin ? target.loginID ? "当前账号近 7 天" : "本机连接近 7 天" : "本机近 7 天"}
      {!totals ? "无记录" : usage ? " · " + usage : "有记录，未报告用量"}
      {localLogin && !target.loginID && totals && "（可能包含其他登录）"}
    </small>
  );
}

// Keep bridge capacity for active conversations. Unmounted rows waiting for a
// slot are removed without opening a client or requesting a balance.
const waiting = new Set<() => void>();
let running = 0;
function startNext() {
  if (running >= 3) return;
  const first = waiting.values().next().value;
  if (first) {
    waiting.delete(first);
    first();
  }
}

// Present only recognized, actionable failures. Native errors may include
// private client output that must never appear in the settings view.
function lookupFailure(error: unknown) {
  const message = reason(error);
  if (message.includes("本机登录与所选账号不一致")) return "无法核实当前登录，请在原应用切回对应账号。";
  if (message.includes("尚未确认订阅登录")) return "请在原应用登录订阅账号，再刷新额度。";
  if (message.includes("授权已变更")) return "授权已变更，请核对当前账号。";
  if (message.includes("核对密钥与访问权限")) return "无法获取余额，请核对密钥与访问权限。";
  return "暂时无法获取，请检查账号后重试。";
}

type AllowanceProps = AccountScope & { target: Target; showTotals?: boolean };
export function AccountAllowance({ snap, ...props }: AllowanceProps & { snap: Snapshot }) {
  const { target, projectID, workspaceID, accountEpoch } = props;
  const project = snap.workspace.projects.find(item => item.id === projectID);
  const location = project && !project.archived && locationFor(project, workspaceID);
  if (!location) return null;
  // A folder edit can change the login without changing the workspace ID.
  // Use its path only to invalidate this row. The host resolves its own path.
  const key = JSON.stringify([projectID, workspaceID, location.folder, accountKey(target), accountEpoch]);
  return <Allowance key={key} {...props} chats={snap.workspace.chats} />;
}

function Allowance({ target, projectID, workspaceID, chats, showTotals }: AllowanceProps & {chats: Chat[]}) {
  const { route, accountID, loginID } = target;
  const api = sources[route].api;
  const [revision, setRevision] = useState(0);
  const [result, setResult] = useState<Result>();
  useEffect(() => {
    let current = true;
    function start() {
      running++;
      request<Details>("account.details", { projectID, workspaceID, target: { route, accountID, loginID } })
        .then(info => {
          if (current) setResult({ ...info, at: Date.now() });
        }, error => {
          if (current) setResult({ error: lookupFailure(error) });
        }).finally(() => {
          running--;
          startNext();
        });
    }
    waiting.add(start);
    startNext();
    return () => {
      current = false;
      waiting.delete(start);
    };
  }, [projectID, workspaceID, route, accountID, loginID, revision]);
  const details = result && "at" in result ? result : undefined;
  const label = api ? "API 余额" : accountID ? "账号额度" : "本机当前登录";
  const guidanceOnly = details?.notice && !details.email && !details.credits && !details.limits?.length && !details.balances?.length;
  // A verified login can also be a named account. Older unassigned rows
  // remain separate rather than being attributed to whoever is signed in now.
  const totals = showTotals && <LocalUsage chats={chats} target={
    !accountID && details?.loginID ? { ...target, loginID: details.loginID } : target
  } />;
  if (guidanceOnly) return <>{totals}<div className="usage-quota"><p>{details.notice}</p></div></>;
  const action = api ? "刷新余额" : route === "cursor" ? "查看计费提示" : "刷新额度";
  return (
    <>{totals}<div className="usage-quota" aria-live="polite" aria-busy={!result}>
      <div className="row">
        <span className="grow">{details?.email || label}{details?.plan && " · " + details.plan}</span>
        {details && <time>{dateTime.format(details.at)} 已更新</time>}
        <button className="flat-action" type="button" disabled={!result} onClick={() => {
          setResult(undefined);
          setRevision(value => value + 1);
        }}>
          <RefreshCw size={13} className={!result ? "spin" : ""} />{action}
        </button>
      </div>
      {result && "error" in result && <p>{result.error}</p>}
      {details?.credits && <span className="usage-balance">积分余额 {details.credits.unlimited ? "不限额" : details.credits.amount}</span>}
      {details?.balances?.map(item =>
        <span className="usage-balance" key={item.currency}>{item.amount} {item.currency}</span>)}
      {details?.limits?.map((limit, index) => {
        const percent = limit.remainingPercent;
        const known = typeof percent === "number" && percent >= 0 && percent <= 100;
        return (
          <div className="usage-limit" key={index}>
            <span>{limit.label}</span>
            {known && <meter min={0} max={100} value={percent} aria-label={limit.label} />}
            <span>剩余 {known ? rate(percent / 100) : "—"}</span>
            {limit.resetsAt && Number.isFinite(new Date(limit.resetsAt).getTime())
              ? <span>{dateTime.format(limit.resetsAt)} 重置</span> : null}
          </div>
        );
      })}
      {details?.billingNotice && <p>{details.billingNotice}</p>}
      {details?.notice && <p>{details.notice}</p>}
      {details && !details.limits?.length && !details.balances?.length && !details.credits && !details.notice &&
        <p>{api ? "此账号未提供余额。" : "此账号未提供额度。"}</p>}
    </div></>
  );
}
