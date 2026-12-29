import { useEffect, useRef, useState } from "react";
import { MessageCircle, RefreshCw, Search } from "lucide-react";
import {
  ROUTES,
  platforms,
  formatTime,
  matches,
  historyPlatforms,
  sources,
  platformName,
  accountLabel,
} from "./model";
import type { Snapshot, Route, Target, HistoryContent, Project, Chat, Platform } from "./model";
import { Avatar, Blank, Dialog, Spinner, Warning, useOperation } from "./kit";
import { activeLocation, locationFor, locationLabel, spaces } from "./locations";
import { useShell, type Discovered } from "./shell";
import { reason, request } from "./transport";
import { HistoryMessages } from "./chat";
import { useMessageSelection } from "./quote-selection";
import "./history.css";

function localRoutes(snap: Snapshot) {
  return ROUTES.filter((r): r is Route & Platform => !sources[r].api && snap.connections[r]?.available);
}
function query(projectID: string, workspaceID: string, route: Route, days: number) {
  return request<Batch>("history.list", { projectID, workspaceID, route, days });
}
const changed = "fewpeers-history-changed";
// Reading the recent titles is independent of importing a conversation.
// Scan only the current directory, never trigger an unbounded multi-project walk.
export function useRecent() {
  const { snap, project, workspaceID = "" } = useShell();
  const days = snap.workspace.preferences?.historyDays || 3;
  const enabled = !snap.workspace.preferences?.discoveryDisabled;
  const folder = locationFor(project, workspaceID)?.folder;
  const routes = localRoutes(snap);
  const [version, bump] = useState(0);
  const criteria = JSON.stringify([project.id, workspaceID, folder, days, routes, enabled, version]);
  const [result, replace] = useState({ key: "", items: [] as Discovered[] });
  useEffect(() => {
    // Search and sidebar handles are independent. Discard the old title set
    // immediately, so an imported conversation never has two sidebar rows.
    const updated = () => bump((n) => n + 1);
    window.addEventListener(changed, updated);
    return () => window.removeEventListener(changed, updated);
  }, []);
  useEffect(() => {
    if (!enabled || !folder || !routes.length) return;
    let done = false;
    let cursor = 0;
    const batches: Discovered[][] = [];
    const worker = async () => {
      while (!done && cursor < routes.length) {
        const index = cursor++;
        try {
          const { items } = await query(project.id, workspaceID, routes[index], days);
          if (done) return;
          batches[index] = items.filter((i) => !i.chatID);
          replace({ key: criteria, items: batches.flat().sort((a, b) => b.updated - a.updated) });
        } catch {
          /* A closed external app must not interrupt local work. Manual lookup reports failures. */
        }
      }
    };
    const timer = window.setTimeout(() => {
      void worker();
      void worker();
    }, 340);
    const expire = window.setInterval(() => {
      if (!document.hidden) bump((n) => n + 1);
    }, 10 * 60000);
    return () => {
      done = true;
      clearTimeout(timer);
      clearInterval(expire);
    };
  }, [criteria]);
  return result.key === criteria ? result.items : [];
}

type SearchProps = { close: () => void; selected?: Discovered };
type Place = { project: Project; workspaceID: string };
type External = Place & { item: Discovered };
type Preview = HistoryContent & { title: string; preview: string; resumeIssue?: string; target: Target };
type Batch = { items: Discovered[]; limited?: boolean; error?: string };

function sourceKey(project: Project, workspaceID: string, route: Route) {
  return JSON.stringify([project.id, workspaceID, locationFor(project, workspaceID)?.folder, route]);
}

// Only a user-opened search spans workspaces. Keep at most two client
// lookups in flight, even while the user changes filters. Keywords and
// dates filter the same title set without launching more clients.
function useExternalSearch(places: Place[], routes: Route[], paused: boolean) {
  const [batches, setBatches] = useState<Record<string, Batch>>({});
  const pending = useRef(new Set<string>());
  const jobs = places.flatMap(({ project, workspaceID }) =>
    routes.map((route) => ({
      project,
      workspaceID,
      route,
      key: sourceKey(project, workspaceID, route),
    })),
  );
  const scope = JSON.stringify(jobs.map((job) => job.key));
  useEffect(() => {
    if (paused || !jobs.some((job) => !batches[job.key])) return;
    const timer = window.setTimeout(() => {
      for (const { key, project, workspaceID, route } of jobs) {
        if (pending.current.size >= 2) break;
        if (batches[key] || pending.current.has(key)) continue;
        pending.current.add(key);
        const finish = (batch: Batch) => {
          pending.current.delete(key);
          setBatches((old) => ({ ...old, [key]: batch }));
        };
        void query(project.id, workspaceID, route, 0).then(
          finish,
          (error) => finish({ items: [], error: reason(error) }),
        );
      }
    }, 120);
    return () => window.clearTimeout(timer);
  }, [scope, batches, paused]);
  const results: External[] = [];
  const failures: string[] = [];
  let loading = false;
  const limited: string[] = [];
  for (const { key, project, workspaceID, route } of jobs) {
    const batch = batches[key];
    if (!batch) {
      loading = true;
      continue;
    }
    if (batch.error)
      failures.push(locationLabel(project, workspaceID) + " · " + sources[route].name + " · " + batch.error);
    if (batch.limited)
      limited.push(locationLabel(project, workspaceID) + " · " + sources[route].name + " · " + batch.items.length + " 条");
    for (const item of batch.items) results.push({ project, workspaceID, item });
  }
  function retry({ project, workspaceID, item }: External) {
    setBatches(old => {
      const next = { ...old };
      delete next[sourceKey(project, workspaceID, item.route)];
      return next;
    });
  }
  return { results, loading, limited, failures, retry, refresh: () => setBatches({}) };
}

type Hit = Place & { updated: number; title: string; labels: string; local?: Chat; external?: External };

export function SearchDialog({ close, selected }: SearchProps) {
  const { snap, select, project, workspaceID = "" } = useShell();
  const [preview, setPreview] = useState<External | undefined>(
    selected && { project, workspaceID, item: selected },
  );
  const [text, setText] = useState("");
  const [owner, setOwner] = useState("");
  const [platform, setPlatform] = useState("");
  const [period, setPeriod] = useState("");
  const [from, setFrom] = useState("");
  const [to, setTo] = useState("");
  const [limit, setLimit] = useState(60);
  const projects = snap.workspace.projects.filter((p) => !p.archived);
  useEffect(() => {
    if (owner && !projects.some((p) => p.id === owner)) setOwner("");
  }, [owner, snap.workspace.projects]);
  const places = projects
    .filter((p) => !owner || p.id === owner)
    .flatMap((p) => spaces(p).map((w) => ({ project: p, workspaceID: w.id })))
    .sort((a, b) => Number(b.project.id === project.id) - Number(a.project.id === project.id));
  const routes = localRoutes(snap).filter((route) => !platform || route === platform);
  const native = useExternalSearch(places, routes, !!preview);
  const custom = period === "custom";
  const invalid = custom && !!from && !!to && from > to;
  const start = custom
    ? from
      ? new Date(from + "T00:00:00").getTime()
      : 0
    : period
      ? Date.now() - Number(period) * 86400000
      : 0;
  const end = custom && to ? new Date(to + "T23:59:59.999").getTime() : Infinity;
  const inPeriod = (updated: number) => !period || (updated >= start && updated <= end);
  const needle = text.trim().toLocaleLowerCase();
  const hits: Hit[] = [];
  const known = new Map<string, Hit>();
  const options = new Set<Platform>(["fewpeers", ...localRoutes(snap)]);
  for (const chat of snap.workspace.chats) {
    if (!activeLocation(projects, chat)) continue;
    const labels = historyPlatforms(chat);
    labels.forEach((p) => options.add(p));
    if (
      (owner && chat.projectID !== owner) ||
      (platform && !labels.some((p) => p === platform)) ||
      !inPeriod(chat.updated) ||
      !matches(chat, text)
    )
      continue;
    const hit = {
      local: chat,
      title: chat.title,
      updated: chat.updated,
      labels: labels.map(platformName).join("、"),
      project: projects.find((p) => p.id === chat.projectID)!,
      workspaceID: chat.workspaceID ?? "",
    };
    hits.push(hit);
    known.set(chat.id, hit);
  }
  for (const external of native.results) {
    const { item } = external;
    if (!inPeriod(item.updated) || !item.title.toLocaleLowerCase().includes(needle)) continue;
    const local = item.chatID && known.get(item.chatID);
    // A group can have multiple native sessions. Never use the hint to
    // resume a client without an explicit preview and ownership check.
    if (
      local &&
      !local.external &&
      local.project.id === external.project.id &&
      local.workspaceID === external.workspaceID
    ) {
      local.external = external;
      continue;
    }
    hits.push({
      ...external,
      external,
      title: item.title,
      labels: sources[item.route].name,
      updated: item.updated,
    });
  }
  hits.sort((a, b) => b.updated - a.updated);
  function open(hit: Hit) {
    if (hit.local) select(hit.project.id, hit.local.id);
    else setPreview(hit.external);
  }
  useEffect(() => {
    setLimit(60);
  }, [owner, platform, period, from, to, text]);
  return (
    <Dialog title="找对话" size="wide search-dialog" close={close}>
      {preview ? (
        <HistoryPreview result={preview} back={() => setPreview(undefined)}
          retry={() => { native.retry(preview); setPreview(undefined); }} />
      ) : (
        <>
          <div className="search-field">
            <Search size={17} />
            <input
              data-focus
              type="search"
              placeholder="搜索所有项目中的对话"
              aria-label="搜索所有项目中的对话"
              value={text}
              onChange={(e) => setText(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === "Enter" && !e.nativeEvent.isComposing && hits.length) open(hits[0]);
              }}
            />
          </div>
          <div className="search-filters">
            <select aria-label="筛选项目" value={owner} onChange={(e) => setOwner(e.target.value)}>
              <option value="">全部项目</option>
              {projects.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name}
                </option>
              ))}
            </select>
            <select aria-label="筛选平台" value={platform} onChange={(e) => setPlatform(e.target.value)}>
              <option value="">全部平台</option>
              {platforms
                .filter((p) => options.has(p))
                .map((p) => (
                  <option key={p} value={p}>
                    {platformName(p)}
                  </option>
                ))}
            </select>
            <select aria-label="查找时段" value={period} onChange={(e) => setPeriod(e.target.value)}>
              <option value="">全部时间</option>
              {[1, 3, 7, 30, 90].map((d) => (
                <option key={d} value={d}>
                  最近 {d} 天
                </option>
              ))}
              <option value="custom">自定义</option>
            </select>
          </div>
          {custom && (
            <div className="search-dates">
              <input
                type="date"
                aria-label="开始日期"
                value={from}
                max={to}
                onChange={(e) => setFrom(e.target.value)}
              />
              至
              <input
                type="date"
                aria-label="结束日期"
                value={to}
                min={from}
                onChange={(e) => setTo(e.target.value)}
              />
            </div>
          )}
          {invalid && <Warning value="开始日期不能晚于结束日期。" />}
          <div className="search-info">
            <span>{routes.length ? "本地搜标题和正文，外部应用搜标题" : "搜索本地标题和正文"}</span>
            {native.loading ? (
              <span className="row">
                <Spinner /> 正在查找
              </span>
            ) : (
              !!routes.length && (
                <button className="text-button" onClick={native.refresh}>
                  <RefreshCw size={13} /> 刷新
                </button>
              )
            )}
          </div>
          {!!native.limited.length && (
            <details className="search-errors search-coverage">
              <summary>有 {native.limited.length} 个来源只查到部分记录</summary>
              <p>部分记录无法读取，或已达到原应用的分页或读取上限。可在原应用中继续查找。</p>
              {native.limited.map((value, i) => (
                <p key={i}>{value}</p>
              ))}
            </details>
          )}
          {!!native.failures.length && (
            <details className="search-errors">
              <summary>有 {native.failures.length} 个来源暂时无法查找</summary>
              {native.failures.map((value, i) => (
                <p key={i}>{value}</p>
              ))}
            </details>
          )}
          <div className="search-hits">
            {!invalid && !hits.length && !native.loading && (
              <Blank
                title={native.limited.length || native.failures.length ? "已查到的记录中没有匹配" : "没有匹配的对话"}
                icon={<Search />}
              >
                <p>试试其他关键词或扩大查找范围。</p>
              </Blank>
            )}
            {hits.slice(0, limit).map((hit) => (
              <div className="list-entry" key={hit.local?.id ?? hit.external!.item.key}>
                <button onClick={() => open(hit)}>
                  {hit.local ? (
                    <MessageCircle size={16} />
                  ) : (
                    <Avatar route={hit.external!.item.route} size={18} />
                  )}
                  <span className="grow">
                    <span className="ellipsis">{hit.title}</span>
                    <small>
                      {locationLabel(hit.project, hit.workspaceID)} · {hit.labels}
                    </small>
                  </span>
                  <time>{formatTime(hit.updated, true)}</time>
                </button>
                {hit.local && hit.external && (
                  <button
                    className="text-button"
                    aria-label={"预览原会话 " + hit.external.item.title}
                    onClick={() => setPreview(hit.external)}
                  >
                    预览原会话
                  </button>
                )}
              </div>
            ))}
            {hits.length > limit && (
              <button className="text-button" onClick={() => setLimit(limit + 60)}>
                显示更多
              </button>
            )}
          </div>
        </>
      )}
    </Dialog>
  );
}

function HistoryPreview({ result, back, retry }: { result: External; back: () => void; retry: () => void }) {
  const { project, workspaceID, item } = result;
  const { snap, select, show, action, project: current, workspaceID: currentSpace = "" } = useShell();
  const [preview, setPreview] = useState<Preview>();
  const [error, setError] = useState("");
  const transcript = useRef<HTMLDivElement>(null);
  const excerpt = useMessageSelection(transcript);
  const op = useOperation();
  const open = useRef(true);
  const projectID = project.id;
  const key = item.key;
  const place = snap.workspace.projects.find((p) => p.id === projectID && !p.archived);
  const valid =
    !!place &&
    !!locationFor(place, workspaceID) &&
    locationFor(place, workspaceID)?.folder === locationFor(project, workspaceID)?.folder;
  useEffect(() => {
    open.current = true;
    let cancelled = false;
    setPreview(undefined);
    setError("");
    if (valid)
      void request<Preview>("history.preview", { projectID, workspaceID, key }).then(
        (value) => {
          if (!cancelled) setPreview(value);
        },
        (e) => {
          if (!cancelled) setError(reason(e));
        },
      );
    return () => {
      cancelled = true;
      open.current = false;
    };
  }, [projectID, workspaceID, key, valid]);
  if (!valid || !preview)
    return (
      <div className="form">
        {!valid || error ? <Warning value={error || "原工作区已变更，请重新查找。"} /> : <Spinner />}
        {valid && error && <button className="button primary" onClick={retry}>刷新此来源</button>}
        <button className="button secondary" onClick={back}>
          返回列表
        </button>
      </div>
    );
  return (
    <div className="form">
      <h3>{preview.title}</h3>
      <div className="row micro">
        <Avatar route={item.route} size={18} />
        {locationLabel(project, workspaceID)} · {sources[item.route].name} ·{" "}
        {accountLabel(snap, preview.target)}
        {preview.target.model && " · " + preview.target.model}
      </div>
      <div className="native-preview" ref={transcript}>
        {preview.messages?.length || preview.preview ? (
          <HistoryMessages
            source={preview}
            scope={{ projectID, workspaceID, expectedFolder: locationFor(project, workspaceID)?.folder ?? "" }}
          />
        ) : (
          "原应用没有返回可预览的正文。"
        )}
      </div>
      <p className="help">
        {preview.resumeIssue ?? "继续时使用原应用当前账号。另开对话时，可以只引用选中的文字。"}
      </p>
      <Warning value={op.error} />
      <div className="actions">
        <button className="button secondary" disabled={op.busy} onClick={back}>
          返回列表
        </button>
        <button
          className="button secondary"
          disabled={!preview.preview || op.busy}
          onMouseDown={(event) => event.preventDefault()}
          onClick={() => {
            if (projectID !== current.id || currentSpace !== workspaceID)
              select(projectID, undefined, "chat", undefined, workspaceID);
            show({ type: "transfer", context: excerpt?.text ?? preview.preview });
          }}
        >
          {excerpt ? "引用选段到新对话" : "引用到新对话"}
        </button>
        <button
          className="button primary"
          disabled={op.busy || !!preview.resumeIssue}
          onClick={() =>
            void op.run(async () => {
              const opened = await action<{ id: string }>("history.open", { projectID, workspaceID, key });
              window.dispatchEvent(new Event(changed));
              if (open.current) select(projectID, opened.id);
            })
          }
        >
          继续原会话
        </button>
      </div>
    </div>
  );
}
