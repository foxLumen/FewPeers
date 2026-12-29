import { useEffect, useMemo, useRef, useState } from "react";
import type { ReactNode } from "react";
import {
  ArrowUpRight, ChartNoAxesColumn, ChevronDown, ChevronRight, SlidersHorizontal, X,
} from "lucide-react";
import { Avatar } from "./kit";
import {
  ROUTES, accountFor, accountLabel, connectionFor, platformFor, platformName, platforms, sources, targetFor,
} from "./model";
import { AccountAllowance } from "./account-details";
import type { AccountScope } from "./account-details";
import type { Chat, Project, Snapshot, Target } from "./model";
import { accountKey, daysEnding, filterRows, rate, summarize, trend, usageRows, workspaceKey } from "./usage-math";
import type { DateRange, Filters, Totals, UsageAttempt, UsageRow } from "./usage-math";
import { estimateRow, money, moneyRange } from "./usage-estimates";
import type { PriceBook } from "./usage-estimates";
import { UsagePricing, loadPriceBook } from "./usage-pricing";
import "./usage.css";

type Props = AccountScope & {
  snap: Snapshot;
  onChat: (chatID: string) => void;
  onAccounts: () => void;
};
type Tab = "用量分析" | "账号概览";
type Facet = Exclude<keyof Filters, keyof DateRange>;
const labels = { project: "项目", workspace: "工作区", chat: "对话", platform: "平台", account: "账号", model: "模型" };
const facets = Object.keys(labels) as Facet[];
const counts = new Intl.NumberFormat("zh-CN");
const decimals = new Intl.NumberFormat("zh-CN", { maximumFractionDigits: 1 });
const seconds = new Intl.NumberFormat("zh-CN", { maximumFractionDigits: 2 });
const dateTime = new Intl.DateTimeFormat("zh-CN", { month: "numeric", day: "numeric", hour: "2-digit", minute: "2-digit" });

function count(value?: number) {
  return value === undefined ? "—" : counts.format(value);
}
function requestsText(totals: Totals) {
  return (totals.requestsPartial ? "已知 " : "") + count(totals.requests);
}
function duration(ms?: number) {
  if (ms === undefined) return "—";
  return ms > 0 && ms < 10 ? Math.round(ms) + " ms" : seconds.format(ms / 1000) + " s";
}
function cacheCount(value: number | undefined, unverified: boolean) {
  if (value !== undefined) return count(value);
  return unverified ? "客户端报 0" : "未报告";
}
function speed(value?: number) {
  return value === undefined ? "—" : decimals.format(value) + " Token/s";
}
function accountName(snap: Snapshot, target: Target) {
  const label = target.accountID || target.loginID ? accountLabel(snap, target) : sources[target.route].api ? "默认密钥" : "本机连接";
  return sources[target.route].name + " · " + label;
}
function spaceName(project: Project, chat: Chat) {
  return project.workspaces?.find(space => space.id === chat.workspaceID)?.name ?? "主工作区";
}

function accountTargets(snap: Snapshot, rows: UsageRow[]) {
  const targets = new Map<string, Target>();
  // Prefer the configured connection over model/executor choices stored on
  // individual replies. Removed accounts remain selectable for history only.
  for (const { target } of snap.workspace.accounts ?? []) targets.set(accountKey(target), target);
  for (const route of ROUTES) {
    const target = targetFor(snap, route);
    if (connectionFor(snap, target)?.available) targets.set(accountKey(target), target);
  }
  for (const { target } of rows) {
    if (!targets.has(accountKey(target))) {
      targets.set(accountKey(target), target.accountID || target.loginID ? target : targetFor(snap, target.route));
    }
  }
  return targets;
}

function choices(snap: Snapshot, rows: UsageRow[], targets: Map<string, Target>, filters: Filters) {
  const items: Record<Facet, Map<string, string>> = {
    project: new Map(), workspace: new Map(), chat: new Map(),
    platform: new Map(platforms.map(id => [id, platformName(id)])), account: new Map(), model: new Map(),
  };
  for (const project of snap.workspace.projects) {
    items.project.set(project.id, project.name);
    if (filters.project && project.id !== filters.project) continue;
    const prefix = filters.project ? "" : project.name + " · ";
    for (const space of [{ id: "", name: "主工作区" }, ...(project.workspaces ?? [])]) {
      items.workspace.set(workspaceKey({ projectID: project.id, workspaceID: space.id }), prefix + space.name);
    }
  }
  for (const chat of snap.workspace.chats) {
    if (filters.project && chat.projectID !== filters.project) continue;
    if (filters.workspace && workspaceKey(chat) !== filters.workspace) continue;
    if (chat.turns.length) items.chat.set(chat.id, chat.title);
  }
  for (const [key, target] of targets) items.account.set(key, accountName(snap, target));
  for (const row of rows) items.model.set(row.model, row.model);
  return items;
}

export function Usage({ snap, onChat, onAccounts, ...scope }: Props) {
  const [tab, setTab] = useState<Tab>("用量分析");
  const [period, setPeriod] = useState("7");
  const [prices, setPrices] = useState(loadPriceBook);
  const [custom, setCustom] = useState(() => daysEnding(7));
  const [filters, setFilters] = useState<Filters>({});
  const [showFilters, setShowFilters] = useState(false);
  const container = useRef<HTMLDivElement>(null);
  const [today, setToday] = useState(Date.now);
  useEffect(() => {
    const midnight = new Date().setHours(24, 0, 0, 0);
    const timer = window.setTimeout(() => setToday(Date.now()), midnight - Date.now() + 100);
    return () => clearTimeout(timer);
  }, [today]);

  const all = useMemo(() => usageRows(snap.workspace.chats), [snap.workspace.chats]);
  const targets = useMemo(() => accountTargets(snap, all), [snap, all]);
  const options = useMemo(() => choices(snap, all, targets, filters), [snap, all, targets, filters]);
  const range = period === "custom" ? custom : period === "all" ? {} : daysEnding(Number(period), today);
  const invalid = period === "custom" && (
    custom.from.length !== 10 || custom.to.length !== 10 || custom.from > custom.to
  );
  const selected = filterRows(all, { ...filters, ...range });
  const active = facets.filter(field => filters[field]);
  function switchTab(next: Tab) {
    setTab(next);
    container.current?.scrollTo(0, 0);
  }
  function change(field: Facet, value: string) {
    const next = { ...filters, [field]: value };
    if (field === "project") next.workspace = "";
    if (field === "workspace" || field === "project") next.chat = "";
    setFilters(next);
  }
  function explore(field: "chat" | "account", value: string) {
    change(field, value);
    setShowFilters(false);
    switchTab("用量分析");
  }
  return (
    <div ref={container} className="usage" aria-label="用量">
      <div className="usage-page">
        <div className="usage-toolbar">
          <div className="usage-tabs" role="group" aria-label="查看用量">
            {(["用量分析", "账号概览"] as const).map(name =>
              <button key={name} aria-pressed={tab === name} onClick={() => switchTab(name)}>{name}</button>)}
          </div>
          <div className="grow" />
          <select aria-label="日期" value={period} onChange={event => setPeriod(event.target.value)}>
            <option value="1">今天</option><option value="7">最近 7 天</option>
            <option value="30">最近 30 天</option><option value="all">全部时间</option>
            <option value="custom">自定义</option>
          </select>
          <button className="button secondary" aria-expanded={showFilters} onClick={() => setShowFilters(!showFilters)}>
            <SlidersHorizontal size={14} />筛选
          </button>
        </div>
        {period === "custom" && (
          <div className="usage-dates">
            <input type="date" max="9999-12-31" aria-label="开始日期" value={custom.from}
              onChange={event => setCustom({ ...custom, from: event.target.value })} />
            至
            <input type="date" max="9999-12-31" aria-label="结束日期" value={custom.to}
              onChange={event => setCustom({ ...custom, to: event.target.value })} />
          </div>
        )}
        {showFilters ? (
          <div className="usage-filters">
            {facets.map(field => (
              <label key={field}>{labels[field]}
                <select aria-label={labels[field]} value={filters[field] ?? ""}
                  onChange={event => change(field, event.target.value)}>
                  <option value="">全部</option>
                  {Array.from(options[field], ([key, name]) => <option key={key} value={key}>{name}</option>)}
                </select>
              </label>
            ))}
            <button className="text-button" disabled={!active.length} onClick={() => setFilters({})}>清空筛选</button>
          </div>
        ) : active.length > 0 && (
          <div className="usage-selection">
            {active.map(field => (
              <button key={field} onClick={() => change(field, "")} title={"取消" + labels[field] + "筛选"}>
                <span>{options[field].get(filters[field]!) ?? labels[field]}</span><X size={13} />
              </button>
            ))}
          </div>
        )}
        {invalid ? <p role="alert" className="danger-text">请填写完整日期，开始日期不能晚于结束日期。</p>
        : tab === "账号概览" ? (
          <Accounts {...{ snap, selected, targets, ...scope, onAccounts, filters }}
            onExplore={key => explore("account", key)} />
        ) : !selected.length ? (
          <div className="usage-empty">
            <ChartNoAxesColumn size={32} />
            <h3>暂无用量记录</h3>
            {all.length ? <button className="text-button" onClick={() => { setFilters({}); setPeriod("all"); }}>
              查看全部记录</button> : <p>开始对话后，可在这里查看用量和响应速度。</p>}
          </div>
        ) : (
          <>
            <Overview rows={selected} range={range}>
              <UsagePricing attempts={all} rows={selected} prices={prices} onChange={setPrices}
                accountName={target => accountName(snap, target)} />
            </Overview>
            <Chats rows={selected} range={range} snap={snap} prices={prices}
              onChat={onChat} onExplore={id => explore("chat", id)} />
          </>
        )}
        {!invalid && (selected.length > 0 || tab === "账号概览") && (
          <details className="usage-note">
            <summary>统计口径<span>仅汇总已知值。— 表示未报告，0 表示实测为零。</span></summary>
            <p>对话数按所选时段内有提问或执行记录的本机对话去重。提问按原日期统计，重试不增加提问次数。回答和评审按执行日期统计，只计完成的条目。用量和请求保留失败、中断及重试的已知消耗。服务实报金额汇总美元回执。服务没有返回实际型号时，按所选型号归类。</p>
            <p>直连 API 按实际发起的请求计数。外部助手按能核实的模型调用次数或逐次回执计数。只提供汇总 Token 时，请求数记为未报告。一次工具调用未必发起模型请求。没有单独报告模型耗时时，仅显示总耗时。</p>
            <p>输入已含缓存。命中率仅按同时报告输入和缓存读取的请求计算。供应商明确回报读取为 0 表示未命中。部分客户端用 0 填充缺失的缓存字段。回执缺少分项时，输入余量显示为未拆分。未能计入输入的缓存仍在图例中单独显示。各项时间按有记录的执行分别取平均，控制耗时为同次执行的总耗时减去模型耗时。</p>
            <p>计价档位不明确时，参考成本显示当前价表中可能适用的区间。Codex 缓存写入使用 30 分钟档的 API 单价。存储和工具等项目由服务方另行计价。</p>
            <p>首 Token 延迟从开始执行算到收到首段有效内容。输出速度用有效记录的输出量除以首段内容到执行结束的总秒数，含工具等待。</p>
          </details>
        )}
      </div>
    </div>
  );
}

function Coverage({ totals }: { totals: Totals }) {
  const { attempts, requests, requestSubtotals, model, read, write } = totals.coverage;
  if (!attempts) return null;
  const fields = [[requests + requestSubtotals, "请求数"], [model, "模型耗时"], [read, "缓存读取"], [write, "缓存写入"]] as const;
  const missing = fields.filter(([n]) => !n).map(([, name]) => name);
  const partial = fields.filter(([n]) => n > 0 && n < attempts).map(([n, name]) => {
    const zero = (name === "缓存读取" && totals.read === 0) || (name === "缓存写入" && totals.write === 0);
    return count(n) + " 次报告" + name + (zero ? "，均为 0" : "");
  });
  const notes = [...partial];
  if (requestSubtotals) notes.unshift("请求数仅为已知小计");
  else if (totals.partial && totals.tokens !== undefined) notes.unshift("部分记录不完整");
  const usage = missing.filter(name => !name.startsWith("缓存"));
  if (usage.length) notes.push("未报告" + usage.join("和"));
  const missingRead = !read && !totals.readUnverified;
  const missingWrite = !write && !totals.writeUnverified;
  if (missingRead) notes.push("未报告缓存读取" + (missingWrite ? "和写入" : "") + "，无法判断是否命中");
  else if (missingWrite) notes.push("未报告缓存写入");
  if (totals.readUnverified || totals.writeUnverified) notes.push("客户端报告的 0 可能来自缺省值");
  if (!notes.length) return null;
  return (
    <p className="usage-coverage">
      共 {count(attempts)} 次执行。{notes.join("。")}。
    </p>
  );
}

function Overview({ rows, range, children }: { rows: UsageRow[]; range: DateRange; children: ReactNode }) {
  const totals = summarize(rows, range);
  const [expanded, setExpanded] = useState(false);
  const parts = [
    { label: "未缓存输入", value: totals.uncached, stacked: totals.stack.uncached, color: "#5d8dc2" },
    { label: "缓存读取", value: totals.read, stacked: totals.stack.read, color: "var(--accent)", cache: true, unverified: totals.readUnverified > 0 },
    { label: "缓存写入", value: totals.write, stacked: totals.stack.write, color: "#df9f4d", cache: true, unverified: totals.writeUnverified > 0 },
    ...(totals.unsplit ? [{ label: "未拆分", value: totals.unsplit, stacked: totals.unsplit, color: "#a8b2af" }] : []),
    { label: "输出", value: totals.output, stacked: totals.output, color: "#9278c2" },
  ];
  return (
    <>
      <div className="usage-counts">
        <div title={totals.partial ? "部分项目没有完整记录，仅汇总已知数量" : undefined}>
          总 Token<strong>{count(totals.tokens)}</strong>
        </div>
        <div>对话数<strong>{count(totals.chats)}</strong></div>
        <div>提问次数<strong>{count(totals.questions)}</strong></div>
        <div title="已完成的回答和评审">回答 / 评审<strong>{count(totals.answers)} / {count(totals.reviews)}</strong></div>
        <div>{totals.requestsPartial && "已知"}模型请求<strong>{count(totals.requests)}</strong></div>
        <div>服务实报{totals.costPartial && "小计"}<strong>{money(totals.cost)}</strong></div>
      </div>
      <Coverage totals={totals} />
      {children}
      <section className="usage-parts" aria-label="Token 构成">
        <div className="row">
          <h3>Token 构成</h3>
          <span className="grow">输入 {count(totals.input)}</span>
          <button className="flat-action" aria-label="用量趋势" aria-expanded={expanded}
            title="用量趋势" onClick={() => setExpanded(!expanded)}><ChartNoAxesColumn />趋势</button>
          <span>缓存命中率 <strong>{rate(totals.hitRate)}</strong></span>
        </div>
        <div className="usage-bar" aria-hidden="true">
          {parts.filter(part => part.stacked).map(({ label, color, stacked }) =>
            <i key={label} style={{ backgroundColor: color, flexGrow: stacked }} title={label + " " + count(stacked)} />)}
        </div>
        <div className="usage-legend">
          {parts.map(({ label, color, value, stacked, cache, unverified }) =>
            <span key={label} title={value && value !== stacked ? "其中 " + count(value - (stacked ?? 0)) + " 未计入输入" : undefined}>
              <i style={{ backgroundColor: color }} />{label} <b>{cache ? cacheCount(value, Boolean(unverified)) : count(value)}</b>
            </span>)}
        </div>
        {expanded && <TokenChart rows={rows} range={range} />}
      </section>
      <section className="usage-timing" aria-label="耗时与速度">
        <div className="row"><h3 className="grow">耗时与速度</h3><span>平均值</span></div>
        <div className="usage-performance">
          <div title={"累计 " + duration(totals.duration)}>总耗时<strong>{duration(totals.avgDuration)}</strong></div>
          <div title={"累计 " + duration(totals.control)}>控制耗时<strong>{duration(totals.avgControl)}</strong></div>
          <div title={"累计 " + duration(totals.model)}>模型耗时<strong>{duration(totals.avgModel)}</strong></div>
          <div>首 Token 延迟<strong>{duration(totals.first)}</strong></div>
          <div>输出速度<strong>{speed(totals.speed)}</strong></div>
        </div>
      </section>
    </>
  );
}

function TokenChart({ rows, range }: { rows: UsageRow[]; range: DateRange }) {
  const points = trend(rows, range);
  const max = Math.max(...points.map(point => point.tokens ?? 0), 0);
  const [hovered, setHovered] = useState<number>();
  const point = hovered !== undefined ? points[hovered] : undefined;
  const tick = Math.ceil((points.length - 1) / 6);
  return (
    <div className="usage-chart">
      <div>{point ? point.title + "　" + count(point.tokens) + " Token" : "用量趋势"}</div>
      {points.some(item => item.tokens !== undefined) ? (
        <div className="usage-bars" role="img" aria-label={points.map(item => item.title + " " + count(item.tokens)).join("，")}
          onMouseLeave={() => setHovered(undefined)}>
          {points.map((item, i) => (
            <div key={i} onMouseEnter={() => setHovered(i)}>
              {item.tokens !== undefined && item.tokens > 0 && (
                <i style={{ height: (100 * item.tokens / max) + "%" }} />
              )}
              {(i === points.length - 1 || (i % tick === 0 && i < points.length - tick / 2)) && <span>{item.label}</span>}
            </div>
          ))}
        </div>
      ) : <div className="usage-placeholder">暂无可绘制的记录</div>}
    </div>
  );
}

function grouped(rows: UsageRow[], key: (row: UsageRow) => string) {
  const groups = new Map<string, UsageRow[]>();
  for (const row of rows) {
    const id = key(row);
    if (!groups.has(id)) groups.set(id, []);
    groups.get(id)!.push(row);
  }
  return groups;
}

const columns = {
  概览: ["提问", "请求", "总 Token", "命中率", "服务实报"],
  "Token 构成": ["未缓存输入", "缓存读取", "缓存写入", "未拆分", "输出"],
  耗时与速度: ["总耗时", "控制耗时", "模型耗时", "首 Token", "输出速度"],
};
type Detail = keyof typeof columns;
function cells(detail: Detail, totals: Totals) {
  if (detail === "Token 构成") return [totals.uncached, totals.read, totals.write, totals.unsplit, totals.output].map(count);
  if (detail === "耗时与速度") return [
    duration(totals.avgDuration), duration(totals.avgControl), duration(totals.avgModel), duration(totals.first), speed(totals.speed),
  ];
  return [count(totals.questions), requestsText(totals), count(totals.tokens), rate(totals.hitRate), (totals.costPartial ? "小计 " : "") + money(totals.cost)];
}

type ChatsProps = Pick<Props, "snap" | "onChat"> & {
  rows: UsageRow[];
  range: DateRange;
  prices: PriceBook;
  onExplore: (id: string) => void;
};

function Chats({ rows, range, snap, prices, onExplore, onChat }: ChatsProps) {
  const [shown, setShown] = useState(30);
  const [detail, setDetail] = useState<Detail>("概览");
  const groups = Array.from(grouped(rows, row => row.chat.id).values(), items => ({
    items, chat: items[0].chat, totals: summarize(items, range),
  })).sort((a, b) => (b.totals.tokens ?? -1) - (a.totals.tokens ?? -1) || b.chat.updated - a.chat.updated);
  const projects = new Map(snap.workspace.projects.map(project => [project.id, project]));
  return (
    <section className="usage-chats" aria-label="对话用量">
      <div className="row">
        <h3 className="grow">按对话</h3>
        <div className="usage-details-tabs" role="group" aria-label="对话统计">
          {(Object.keys(columns) as Detail[]).map(name =>
            <button key={name} aria-pressed={detail === name} onClick={() => setDetail(name)}>{name}</button>)}
        </div>
      </div>
      <div className="usage-columns">
        <span>对话</span>{columns[detail].map(label => <span key={label}>{label}</span>)}
      </div>
      {groups.slice(0, shown).map(({ items, chat, totals }) => (
        <ChatUsage key={chat.id} project={projects.get(chat.projectID)!}
          {...{ snap, items, totals, detail, prices, onChat, onExplore }} />
      ))}
      {groups.length > shown && (
        <button className="text-button" onClick={() => setShown(shown + 30)}>显示更多对话</button>
      )}
    </section>
  );
}

function ChatUsage({ project, items, totals, detail, snap, prices, onChat, onExplore }:
  Pick<ChatsProps, "snap" | "prices" | "onChat" | "onExplore"> & {
    project: Project;
    items: UsageRow[];
    totals: Totals;
    detail: Detail;
  },
) {
  const [visible, setVisible] = useState(0);
  const chat = items[0].chat;
  const attempts = visible ? items.filter(item => item.status !== "question") : [];
  const location = project.name + " · " + spaceName(project, chat);
  return (
    <details onToggle={event => setVisible(event.currentTarget.open ? 20 : 0)}>
      <summary className="usage-columns">
        <span title={chat.title + " · " + location}>
          <Avatar route={items[0].target.route} size={18} /><span>{chat.title}</span>
        </span>
        {cells(detail, totals).map((value, index) => <span key={index}>{value}</span>)}<ChevronDown size={14} />
      </summary>
      {visible > 0 && (
        <div className="usage-chat-body">
          <div className="row">
            <span className="grow">{location}　回答 {totals.answers} · 评审 {totals.reviews}</span>
            <button className="text-button" onClick={() => onExplore(chat.id)}>查看总览</button>
            <button className="button subtle" onClick={() => onChat(chat.id)}>打开对话<ArrowUpRight size={14} /></button>
          </div>
          {!attempts.length && <p className="help">这段时间没有执行记录。</p>}
          {attempts.sort((a, b) => b.at - a.at).slice(0, visible).map((item, index) =>
            <AttemptLine key={index} row={item} snap={snap} prices={prices} />)}
          {attempts.length > visible && (
            <button className="text-button" onClick={() => setVisible(visible + 20)}>显示更多记录</button>
          )}
        </div>
      )}
    </details>
  );
}

const statusNames = {
  running: "进行中", failed: "失败", stopped: "已停止", unsaved: "未保存", done: "完成", prior: "此前尝试",
};
function AttemptLine({ row, snap, prices }: { row: UsageAttempt; snap: Snapshot; prices: PriceBook }) {
  const account = accountLabel(snap, row.target);
  const estimate = estimateRow(row, prices);
  return (
    <div className="usage-attempt">
      <div>
        <span>{row.review ? "评审" : "回答"} · {statusNames[row.status]}</span>
        <time>{row.day ? dateTime.format(row.at) : "—"}</time>
      </div>
      <div>
        <span>{platformName(platformFor(row.target))} · {row.selectedModel && "所选 "}{row.model}</span>
        <small>{row.target.accountID ? sources[row.target.route].account + " · " : ""}{account}</small>
      </div>
      <div>
        <span>输入 {count(row.input)} · 输出 {count(row.output)}</span>
        <small>缓存读取 {cacheCount(row.read, row.readUnverified)} · 缓存写入 {cacheCount(row.write, row.writeUnverified)}</small>
        <small>{row.metrics.requestsPartial && "已知"}请求 {count(row.metrics.requests)} · 服务实报{row.metrics.costPartial && "小计"} {money(row.metrics.costUSD)}</small>
        {estimate && <small>估算{!estimate.complete && "小计"} {moneyRange(estimate, estimate.currency)}</small>}
        <small>总耗时 {duration(row.metrics.durationMS)} · 模型耗时 {duration(row.metrics.modelMS)}</small>
      </div>
    </div>
  );
}

type AccountProps = AccountScope & Pick<Props, "snap" | "onAccounts"> & {
  selected: UsageRow[];
  targets: Map<string, Target>;
  filters: Filters;
  onExplore: (key: string) => void;
};

function Accounts({ snap, onAccounts, selected, targets, filters, onExplore, ...scope }: AccountProps) {
  const groupedRows = grouped(selected, row => accountKey(row.target));
  const entries = Array.from(targets).filter(([key, target]) => {
    if (filters.account && filters.account !== key) return false;
    if (groupedRows.has(key)) return true;
    if (filters.project || filters.workspace || filters.chat || filters.model || filters.platform) return false;
    return accountFor(snap, target) || connectionFor(snap, target)?.available || filters.account === key;
  });
  return (
    <section className="usage-accounts" aria-label="账号用量">
      <div className="row">
        <h3 className="grow">账号用量</h3>
        <button className="text-button" onClick={onAccounts}>管理账号<ArrowUpRight size={14} /></button>
      </div>
      {!entries.length && <p className="help">暂无符合条件的账号。</p>}
      {entries.map(([key, target]) => {
        const rows = groupedRows.get(key) ?? [];
        const totals = summarize(rows);
        const ready = connectionFor(snap, target)?.available;
        return (
          <article key={key} className="usage-card">
            <div className="row">
              <Avatar route={target.route} size={29} />
              <strong className="grow">{accountName(snap, target)}</strong>
              {!ready && accountFor(snap, target) && <span className="micro">未连接</span>}
              {rows.length > 0 && <button className="text-button" onClick={() => onExplore(key)}>查看总览<ChevronRight size={14} /></button>}
            </div>
            <div className="usage-account-totals">
              {rows.length ? <>
                <span>{totals.chats} 个对话</span><span>{count(totals.tokens)} Token</span>
                <span>{requestsText(totals)} 次请求</span><span>服务实报{totals.costPartial && "小计"} {money(totals.cost)}</span>
              </> : <span className="micro">这段时间还没有记录</span>}
            </div>
            {!target.accountID && !target.loginID && rows.length > 0 && !sources[target.route].api &&
              <p className="micro">本机连接的历史用量可能来自不同登录。</p>}
            {ready && <AccountAllowance snap={snap} target={target} {...scope} />}
          </article>
        );
      })}
    </section>
  );
}
