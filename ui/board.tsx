import { useRef, useState } from "react";
import type { DragEvent } from "react";
import { Archive, ArrowUpRight, Columns3, Ellipsis, Eye, EyeOff, List, MessageSquare, Plus, Search, Trash2 } from "lucide-react";
import { Pop } from "./pop";
import { formatTime } from "./model";
import type { Card, Chat, Project, Stage } from "./model";
import type { Panel } from "./shell";
import { useShell } from "./shell";
import { reason } from "./transport";
import { Dialog, FormActions, IconButton, Warning, useOperation } from "./kit";

const steps = [
  { id: "todo", title: "待处理" },
  { id: "doing", title: "进行中" },
  { id: "review", title: "待确认" },
  { id: "done", title: "已完成" },
] as const;

const dragType = "application/x-fewpeers-card";

function TaskTitle({ card }: { card: Card }) {
  const { show, action, toast } = useShell();
  const [pending, setPending] = useState(false);
  async function toggle() {
    if (pending) return;
    setPending(true);
    try {
      await action("card.save", { ...card, previous: card, hidden: !card.hidden });
      toast(card.hidden ? "任务已恢复" : "任务已隐藏，可在「已隐藏」中恢复");
    } catch (error) {
      toast(reason(error));
    } finally {
      setPending(false);
    }
  }
  return (
    <div className="task-heading">
      <button
        type="button"
        className="open-task"
        title={card.title}
        aria-label={"编辑任务 " + card.title}
        onClick={() => show({ type: "card", card })}
      >
        <strong>{card.title}</strong>
        {card.detail && <span>{card.detail}</span>}
      </button>
      <Pop
        label={"管理任务 " + card.title}
        className="manage-task"
        disabled={pending}
        align="end"
        noArrow
        width={148}
        items={[
          {
            label: card.hidden ? "恢复任务" : "隐藏任务",
            icon: card.hidden ? <Eye size={15} /> : <EyeOff size={15} />,
            action: toggle,
          },
          {
            label: "删除任务",
            icon: <Trash2 size={15} />,
            danger: true,
            action: () => show({ type: "card", card, remove: true }),
          },
        ]}
      >
        <Ellipsis size={16} />
      </Pop>
    </div>
  );
}

function workspaceName(card: Card, project: Project) {
  return project.workspaces?.find((w) => w.id === card.workspaceID)?.name ?? "主工作区";
}

function TaskLocation({ card, project }: { card: Card; project: Project }) {
  const label = project.name + " · " + workspaceName(card, project);
  return <span className="task-location" title={label}>{label}</span>;
}

function TaskConversation({ card, chat }: { card: Card; chat?: Chat }) {
  const { select } = useShell();
  if (chat?.archived) {
    return (
      <span className="task-link archived" title={chat.title + " · 已归档"}>
        <Archive size={13} />
        <span>{chat.title}</span>
        <small>已归档</small>
      </span>
    );
  }
  if (card.chatID && !chat) return <span className="task-link archived">对话不可用</span>;
  return (
    <button
      type="button"
      className="task-link"
      onClick={() => {
        if (chat) select(card.projectID, chat.id);
        else select(card.projectID, undefined, "chat", card.id);
      }}
      title={chat ? "打开原对话 · " + chat.title : undefined}
    >
      <MessageSquare size={13} />
      <span>{chat?.title ?? "开始对话"}</span>
      <ArrowUpRight className="task-link-arrow" size={12} />
    </button>
  );
}

export function Board() {
  const { project, workspaceID, snap, show, action, toast } = useShell();
  const [layout, setLayout] = useState<"board" | "list">("board");
  const [filter, setFilter] = useState("");
  const [query, setQuery] = useState("");
  const [hidden, setHidden] = useState(false);
  const needle = query.trim().toLocaleLowerCase();
  const [limits, setLimits] = useState<Partial<Record<Stage | "list", number>>>({});
  function batch(group: Stage | "list", total: number) {
    const size = group === "list" ? 100 : 50;
    const limit = limits[group] ?? size;
    const more = limit < total && (
      <button type="button" className="text-button board-more" aria-label="显示更多任务"
        onClick={() => setLimits((current) => ({ ...current, [group]: limit + size }))}>
        显示更多 · 还有 {total - limit} 项
      </button>
    );
    return { limit, more };
  }
  function toggleHidden() {
    setHidden(value => !value);
    setLimits({});
  }
  const [hover, setHover] = useState<Stage>();
  const moving = useRef(new Set<string>());
  const projects = new Map(snap.workspace.projects.filter((p) => !p.archived).map((p) => [p.id, p]));
  const chats = new Map(snap.workspace.chats.map((chat) => [chat.id, chat]));
  const selected = projects.get(filter);
  const matches = snap.workspace.cards.flatMap((card) => {
    const owner = projects.get(card.projectID);
    if (!owner || (selected && selected.id !== owner.id)) return [];
    if (card.workspaceID && !owner.workspaces?.some((w) => w.id === card.workspaceID && !w.archived)) return [];
    const chat = card.chatID ? chats.get(card.chatID) : undefined;
    const linked = chat?.projectID === card.projectID && (chat.workspaceID ?? "") === (card.workspaceID ?? "");
    const conversation = linked ? chat : undefined;
    if (needle && ![
      card.title, card.detail, conversation?.title, owner.name, workspaceName(card, owner),
      steps.find((step) => step.id === card.stage)?.title,
    ].some(value => value?.toLocaleLowerCase().includes(needle))) return [];
    return [{ card, owner, chat: conversation }];
  });
  const hiddenCount = matches.filter(({ card }) => card.hidden).length;
  const entries = matches.filter(({ card }) => !!card.hidden === hidden)
    .sort((a, b) => b.card.updated - a.card.updated);
  const list = batch("list", entries.length);
  const columns = steps.map((step) => {
    const items = entries.filter(({ card }) => card.stage === step.id);
    return { ...step, entries: items, ...batch(step.id, items.length) };
  });

  function add(stage?: Stage) {
    const owner = selected ?? projects.get(project.id) ?? projects.values().next().value;
    if (!owner) return;
    const sameWorkspace = owner.id === project.id && owner.workspaces?.some((w) => w.id === workspaceID && !w.archived);
    show({ type: "card", projectID: owner.id, workspaceID: sameWorkspace ? workspaceID : "", stage });
  }

  async function drop(e: DragEvent, stage: Stage) {
    if (!e.dataTransfer.types.includes(dragType)) return;
    e.preventDefault();
    setHover(undefined);
    const id = e.dataTransfer.getData(dragType);
    const card = entries.find(({ card }) => card.id === id)?.card;
    if (!card || card.stage === stage || moving.current.has(id)) return;
    moving.current.add(id);
    try {
      await action("card.move", { id, stage });
    } catch (error) {
      toast(reason(error));
    } finally {
      moving.current.delete(id);
    }
  }

  return (
    <div className="board">
      <header className="board-heading">
        <h1>任务看板</h1>
        <div className="board-controls">
          <div className="board-layout" role="group" aria-label="任务视图">
            <button type="button" aria-label="四列看板" aria-pressed={layout === "board"} onClick={() => setLayout("board")}>
              <Columns3 size={14} /> 看板
            </button>
            <button type="button" aria-pressed={layout === "list"} onClick={() => setLayout("list")}>
              <List size={14} /> 列表
            </button>
          </div>
          {!hidden && (
            <button type="button" className="button primary" disabled={!projects.size} onClick={() => add()}>
              <Plus size={15} /> 新建任务
            </button>
          )}
        </div>
      </header>
      <div className="board-scope">
        <label className="board-search">
          <Search size={15} />
          <input type="search" aria-label="搜索任务" placeholder="搜索任务、说明或关联对话"
            value={query} onChange={(e) => { setQuery(e.target.value); setLimits({}); }} />
        </label>
        <select aria-label="项目筛选" value={selected?.id ?? ""} onChange={(e) => { setFilter(e.target.value); setLimits({}); }}>
          <option value="">全部项目</option>
          {[...projects.values()].map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}
        </select>
        <button type="button" className="board-hidden" aria-label="已隐藏" aria-pressed={hidden}
          onClick={toggleHidden} title={hidden ? "返回未隐藏任务" : "查看已隐藏任务"}>
          <EyeOff size={14} /> 已隐藏 <span>{hiddenCount}</span>
        </button>
      </div>

      <div className="board-summary" role="group" aria-label="任务统计">
        <div className="board-summary-labels">
          <span className="board-total">共 <strong>{entries.length}</strong> 项任务</span>
          <div className="board-status-totals">
            {columns.map(({ id, title, entries }) => (
              <span className={"board-stage " + id} key={id}>
                <span className="board-dot" aria-hidden="true" />
                {title} <strong>{entries.length}</strong>
              </span>
            ))}
          </div>
        </div>
        <div className="board-summary-bar" aria-hidden="true">
          {columns.filter(({ entries }) => entries.length > 0).map(({ id, entries }) => (
            <span className={"board-stage " + id} key={id} style={{ flexGrow: entries.length }} />
          ))}
        </div>
      </div>

      {!entries.length && (hidden || needle) ? (
        <p className="board-empty">
          {needle ? "没有匹配的任务" : "暂无隐藏任务"}
          {hidden && <button className="text-button" onClick={toggleHidden}>返回任务看板</button>}
        </p>
      ) : layout === "board" ? (
        <div className="columns">
          {columns.map(({ id, title, entries, limit, more }) => (
            <section
              aria-label={title}
              key={id}
              className={"board-stage column " + id + (hover === id ? " hovered" : "")}
              onDragOver={(e) => {
                if (!e.dataTransfer.types.includes(dragType)) return;
                e.preventDefault();
                e.dataTransfer.dropEffect = "move";
                setHover(id);
              }}
              onDragLeave={(e) => {
                if (!(e.relatedTarget instanceof Node && e.currentTarget.contains(e.relatedTarget))) setHover(undefined);
              }}
              onDrop={(e) => void drop(e, id)}
            >
              <header>
                <span className="board-dot" aria-hidden="true" />
                <h2>{title}</h2>
                <span className="column-count">{entries.length}</span>
                {!hidden && entries.length > 0 && (
                  <IconButton label={"添加" + title + "任务"} onClick={() => add(id)}><Plus /></IconButton>
                )}
              </header>
              <div className="task-list">
                {entries.slice(0, limit).map(({ card, owner, chat }) => (
                  <article
                    draggable
                    key={card.id}
                    className="task"
                    onDragEnd={() => setHover(undefined)}
                    onDragStart={(e) => {
                      e.dataTransfer.setData(dragType, card.id);
                      e.dataTransfer.effectAllowed = "move";
                    }}
                  >
                    <TaskTitle card={card} />
                    <TaskLocation card={card} project={owner} />
                    <TaskConversation card={card} chat={chat} />
                  </article>
                ))}
                {more}
                {!hidden && !needle && !entries.length && (
                  <button type="button" className="add-card" aria-label={"添加" + title + "任务"} onClick={() => add(id)}>
                    <Plus size={14} /> 添加任务
                  </button>
                )}
              </div>
            </section>
          ))}
        </div>
      ) : entries.length > 0 ? (
        <div className="board-list">
          <table aria-label="任务列表">
            <thead>
              <tr>
                <th scope="col">任务</th>
                <th scope="col">项目与工作区</th>
                <th scope="col">进度</th>
                <th scope="col">对话</th>
                <th className="task-updated" scope="col">更新时间</th>
              </tr>
            </thead>
            <tbody>
              {entries.slice(0, list.limit).map(({ card, owner, chat }) => (
                <tr key={card.id}>
                  <td><TaskTitle card={card} /></td>
                  <td><TaskLocation card={card} project={owner} /></td>
                  <td>
                    <span className={"board-stage task-status " + card.stage}>
                      <span className="board-dot" aria-hidden="true" />
                      {steps.find(({ id }) => id === card.stage)?.title}
                    </span>
                  </td>
                  <td><TaskConversation card={card} chat={chat} /></td>
                  <td className="task-updated"><time>{formatTime(card.updated, true)}</time></td>
                </tr>
              ))}
            </tbody>
          </table>
          {list.more}
        </div>
      ) : (
        <p className="board-empty">暂无任务</p>
      )}
    </div>
  );
}

export function CardDialog({ data, close }: { data: Extract<Panel, { type: "card" }>; close: () => void }) {
  const { project, workspaceID: currentWorkspace, snap, action, toast, select, page } = useShell();
  const old = data.card;
  const origin = snap.workspace.chats.find((chat) => chat.id === data.chatID);
  const initialProject = old?.projectID ?? data.projectID ?? origin?.projectID ?? project.id;
  const workspaceFromProject = initialProject === project.id ? currentWorkspace ?? "" : "";
  const workspaceFromOrigin = origin ? origin.workspaceID ?? "" : workspaceFromProject;
  const initialWorkspace = old ? old.workspaceID ?? "" : data.workspaceID ?? workspaceFromOrigin;
  const [projectID, setProjectID] = useState(initialProject);
  const [workspaceID, setWorkspaceID] = useState(initialWorkspace);
  const [title, setTitle] = useState(old?.title ?? data.title ?? "");
  const [stage, setStage] = useState<Stage>(old?.stage ?? data.stage ?? "todo");
  const [detail, setDetail] = useState(old?.detail ?? data.detail ?? "");
  const [chatID, setChatID] = useState(old ? old.chatID ?? "" : data.chatID ?? "");
  const [remove, setRemove] = useState(!!data.remove);
  const op = useOperation();

  const projects = snap.workspace.projects.filter((p) => !p.archived);
  const owner = projects.find((p) => p.id === projectID);
  const workspaces = owner?.workspaces?.filter((w) => !w.archived) ?? [];
  const scopeAvailable = Boolean(owner && (!workspaceID || workspaces.some((w) => w.id === workspaceID)));
  const chats = snap.workspace.chats
    .filter((c) => c.projectID === projectID && (c.workspaceID ?? "") === workspaceID && (!c.archived || c.id === chatID))
    .sort((a, b) => b.updated - a.updated);
  const linkedID = chats.some((c) => c.id === chatID) ? chatID : "";

  return (
    <form
      onSubmit={op.submit(async () => {
        if (remove && old) {
          await action("card.delete", { id: old.id });
          toast("任务已删除");
          close();
          return;
        }
        if (!owner || !scopeAvailable || !title.trim()) return;
        await action<Card>("card.save", {
          id: old?.id,
          previous: old,
          hidden: old?.hidden,
          projectID,
          workspaceID,
          title: title.trim(),
          stage,
          detail,
          chatID: linkedID,
        });
        toast(old ? "任务已更新" : "已加入「" + owner.name + "」看板");
        if (!old && !linkedID && page === "chat") select(projectID, undefined, "board");
        else close();
      })}
    >
      <Dialog
        title={remove ? "删除任务" : old ? "编辑任务" : "新建任务"}
        close={() => { if (!op.busy) close(); }}
        size="board-task-dialog"
        subtitle={old ? owner?.name : undefined}
        footer={
          <div className="row board-task-footer">
            {old && !remove && (
              <IconButton className="danger-text" label="删除任务" onClick={() => setRemove(true)} disabled={op.busy}>
                <Trash2 />
              </IconButton>
            )}
            <div className="grow" />
            <FormActions
              cancel={() => !op.busy && (remove && !data.remove ? setRemove(false) : close())}
              submit={remove ? "确认删除" : old ? "保存更改" : "创建任务"}
              danger={remove}
              busy={op.busy}
              disabled={!remove && (!scopeAvailable || !title.trim())}
            />
          </div>
        }
      >
        <fieldset disabled={op.busy} className="form board-task-form">
          {remove ? (
            <p className="help">确定删除「{old?.title}」？关联的对话会保留。</p>
          ) : (
            <>
              <label>
                任务标题
                <input
                  data-focus
                  maxLength={120}
                  value={title}
                  onChange={(e) => setTitle(e.target.value)}
                  placeholder="下一步准备做什么？"
                />
              </label>
              <div className="board-task-fields">
                {!old && (
                  <label>
                    项目
                    <select value={projectID} onChange={(e) => {
                      setProjectID(e.target.value);
                      setWorkspaceID("");
                    }}>
                      {!owner && <option value={projectID} disabled>请选择项目</option>}
                      {projects.map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}
                    </select>
                  </label>
                )}
                <label>
                  工作区
                  <select value={workspaceID} onChange={(e) => setWorkspaceID(e.target.value)}>
                    <option value="">主工作区</option>
                    {!!workspaceID && !workspaces.some((w) => w.id === workspaceID) && (
                      <option value={workspaceID} disabled>工作区不可用</option>
                    )}
                    {workspaces.map((w) => <option key={w.id} value={w.id}>{w.name}</option>)}
                  </select>
                </label>
                <label>
                  进度
                  <select value={stage} onChange={(e) => setStage(e.target.value as Stage)}>
                    {steps.map(({ id, title }) => <option key={id} value={id}>{title}</option>)}
                  </select>
                </label>
              </div>
              <label>
                任务说明
                <textarea
                  rows={3}
                  value={detail}
                  maxLength={5000}
                  onChange={(e) => setDetail(e.target.value)}
                  placeholder="补充目标、资料或注意事项"
                />
              </label>
              <div className="board-task-conversation">
                <label>
                  关联对话
                  <select value={linkedID} onChange={(e) => setChatID(e.target.value)}>
                    <option value="">暂不关联</option>
                    {chats.map((c) => (
                      <option key={c.id} value={c.id}>{c.title}{c.archived ? "（已归档）" : ""}</option>
                    ))}
                  </select>
                </label>
                {linkedID && (
                  <button type="button" className="text-button" onClick={() => setChatID("")}>解除关联</button>
                )}
              </div>
              {chatID && !linkedID && <p className="help">保存后解除原关联，对话会保留。</p>}
            </>
          )}
          <Warning value={op.error || (!remove && !scopeAvailable ? "请选择可用的项目和工作区。" : undefined)} />
        </fieldset>
      </Dialog>
    </form>
  );
}
