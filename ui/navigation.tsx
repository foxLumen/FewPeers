import { useEffect, useState } from "react";
import type { MouseEvent, ReactNode } from "react";
import {
  Archive,
  ArrowLeftRight,
  ChartNoAxesCombined,
  ChevronDown,
  ChevronRight,
  Columns3,
  Ellipsis,
  Folder,
  FolderOpen,
  FolderPlus,
  History,
  Layers,
  MessagesSquare,
  PanelLeft,
  PencilLine,
  Pin,
  PinOff,
  Search,
  Settings2,
  SquarePen,
  Trash2,
} from "lucide-react";
import { formatTime, participants, running, platformName, platformFor, accountLabel, sources } from "./model";
import type { Chat, Project, Subspace } from "./model";
import { Avatar, IconButton, Logo, Spinner } from "./kit";
import { Mark } from "./participants";
import { Pop, type Item } from "./pop";
import { useShell, type Discovered } from "./shell";
import { reason, request } from "./transport";
import { useRecent } from "./history";
import { activeLocation, briefPath, locationFor, locationLabel, spaces } from "./locations";

type Collapse = { collapsed: boolean; toggle: () => void };
function drag(e: MouseEvent) {
  if (
    !window.fewpeers &&
    e.button === 0 &&
    !(e.target as HTMLElement).closest("button,input,select,textarea,a")
  )
    void request("native.drag").catch(() => {});
}
export function Header({ collapsed, toggle }: Collapse) {
  const { page, project, chat, workspaceID = "", task, select, show, toast } = useShell();
  function pagePick(to: "usage" | "settings") {
    if (page === to) {
      select(project.id, chat?.id, "chat", task?.id, workspaceID);
      return;
    }
    if (to === "settings") show({ type: "settings" });
    else select(project.id, chat?.id, "usage", task?.id, workspaceID);
  }
  const folder = locationFor(project, workspaceID)?.folder;
  return (
    <header className="top-bar" onMouseDown={drag}>
      {collapsed && (
        <IconButton label="展开侧栏" onClick={toggle}>
          <PanelLeft />
        </IconButton>
      )}
      {page === "chat" && chat ? (
        <div className="chat-heading">
          <button
            className="title-button"
            title="修改对话名称"
            aria-label="修改对话名称"
            onClick={() => show({ type: "chat", item: chat, action: "rename" })}
          >
            <span className="ellipsis">{chat.title}</span>
            <PencilLine size={13} />
          </button>
          <div className="location-trail">
            <button
              className="ellipsis"
              title="移动到其他项目或工作区"
              onClick={() => show({ type: "chat", item: chat, action: "move" })}
            >
              {locationLabel(project, workspaceID)}
            </button>
            {folder && (
              <IconButton
                label="在访达中打开工作区"
                title={"在访达中打开 " + folder}
                onClick={() => void request("native.open", { path: folder }).catch((e) => toast(reason(e)))}
              >
                <FolderOpen />
              </IconButton>
            )}
          </div>
        </div>
      ) : (
        collapsed && (
          <div className="mini-brand">
            <Logo size={23} />
            FewPeers
          </div>
        )
      )}
      <span className="grow" />
      <div className="header-tools">
        <button
          aria-label="用量"
          title="用量与账号统计"
          aria-pressed={page === "usage"}
          onClick={() => pagePick("usage")}
        >
          <ChartNoAxesCombined />
          用量
        </button>
        <button
          aria-label="设置"
          title="设置（⌘,）"
          aria-pressed={page === "settings"}
          onClick={() => pagePick("settings")}
        >
          <Settings2 />
          设置
        </button>
      </div>
    </header>
  );
}
function ChatEntry({ item }: { item: Chat }) {
  const { show, select, action, toast, chat, snap, page } = useShell();
  const active = page === "chat" && chat?.id === item.id;
  const project = snap.workspace.projects.find((p) => p.id === item.projectID)!;
  const people = participants(item);
  const names = people
    .map((t) => [platformName(platformFor(t)), t.model, accountLabel(snap, t)].filter(Boolean).join(" · "))
    .join("、");
  const parent = item.sourceID ? snap.workspace.chats.find((c) => c.id === item.sourceID) : undefined;
  const source = item.origin
    ? "来自 " + sources[item.origin.target.route].name + " 原会话"
    : item.reference
      ? "曾引用 " + item.reference.title
      : parent
        ? "接自「" + parent.title + "」"
        : "在 FewPeers 中创建";
  const folder = locationFor(project, item.workspaceID)?.folder;
  const info = [
    item.title,
    locationLabel(project, item.workspaceID),
    folder && briefPath(folder),
    source,
    names,
    formatTime(item.updated, true),
  ]
    .filter(Boolean)
    .join("\n");
  const change = (kind: string) =>
    void action("chat.edit", { id: item.id, action: kind }).catch((e) => toast(reason(e)));
  const items: Item[] = [
    {
      label: item.pinned ? "取消置顶" : "置顶",
      icon: item.pinned ? <PinOff /> : <Pin />,
      action: () => change("pin"),
    },
    { label: "重命名", icon: <PencilLine />, action: () => show({ type: "chat", item, action: "rename" }) },
    { label: "移动对话", icon: <ArrowLeftRight />, action: () => show({ type: "chat", item, action: "move" }) },
    { label: "归档对话", icon: <Archive />, action: () => change("archive") },
    {
      label: "删除对话",
      icon: <Trash2 />,
      danger: true,
      action: () => show({ type: "chat", item, action: "delete" }),
    },
  ];
  return (
    <div className={"chat-entry" + (active ? " active" : "")}>
      <button
        className="open-chat"
        title={info}
        aria-label={item.title}
        onClick={() => select(item.projectID, item.id)}
      >
        {running(item) ? (
          <Spinner />
        ) : item.pinned ? (
          <Pin size={14} />
        ) : people.length === 1 ? (
          <Mark platform={platformFor(people[0])} size={15} />
        ) : (
          <MessagesSquare size={14} />
        )}
        <span className="ellipsis">{item.title}</span>
      </button>
      <Pop
        noArrow
        align="end"
        label={"管理 " + item.title}
        className="entry-menu"
        title="置顶、移动、归档或删除对话"
        width={164}
        items={items}
      >
        <Ellipsis size={15} />
      </Pop>
    </div>
  );
}
function ExternalEntry({ item }: { item: Discovered }) {
  const { project, workspaceID, show } = useShell();
  const title = [
    item.title,
    "来自 " + sources[item.route].name,
    locationLabel(project, workspaceID),
    formatTime(item.updated, true),
    "预览后继续原会话，或引用到新对话",
  ].join("\n");
  return (
    <div className="chat-entry other-app">
      <button className="open-chat" title={title} onClick={() => show({ type: "search", selected: item })}>
        <Avatar route={item.route} size={15} />
        <span className="ellipsis">{item.title}</span>
        <History size={12} />
      </button>
    </div>
  );
}
function Group({
  project,
  sub,
  children,
  open,
  toggle,
  inside = false,
}: {
  project: Project;
  sub?: Subspace;
  children: ReactNode;
  open: boolean;
  toggle: () => void;
  inside?: boolean;
}) {
  const { show, select, workspaceID, project: current, toast } = useShell();
  const space = sub?.id ? sub : undefined;
  const active = project.id === current.id && (!sub || sub.id === (workspaceID ?? ""));
  const name = sub?.name ?? project.name;
  const what = sub ? "工作区" : "项目";
  const path = sub?.folder ?? project.folder;
  const title = [
    project.name,
    sub?.name,
    path ? briefPath(path) : "未关联本地目录",
    project.related?.length ? "关联目录\n" + project.related.map(briefPath).join("\n") : "",
  ]
    .filter(Boolean)
    .join("\n");
  const create = () => select(project.id, undefined, "chat", undefined, sub?.id ?? "");
  const items: Item[] = [{ label: "新建对话", icon: <SquarePen />, action: create }];
  if (!sub)
    items.push({
      label: "新建工作区",
      icon: <Layers />,
      action: () => show({ type: "workspace", projectID: project.id }),
    });
  if (path)
    items.push({
      label: "在访达中打开",
      icon: <FolderOpen />,
      action: () => void request("native.open", { path }).catch((e) => toast(reason(e))),
    });
  if (space)
    items.push({
      label: "编辑工作区",
      icon: <PencilLine />,
      action: () => show({ type: "workspace", projectID: project.id, item: space }),
    });
  else
    items.push({
      label: sub ? "编辑主目录" : "编辑项目",
      icon: <PencilLine />,
      action: () => show({ type: "project", item: project }),
    });
  if (!sub || space)
    items.push(
      {
        label: "归档" + what,
        icon: <Archive />,
        action: () => show({ type: "scope", project, workspace: space, action: "archive" }),
      },
      {
        label: "删除" + what,
        danger: true,
        icon: <Trash2 />,
        action: () => show({ type: "scope", project, workspace: space, action: "delete" }),
      },
    );
  return (
    <div className={"nav-group" + (inside ? " inner-group" : "")}>
      <div className={"group-head" + (active ? " current" : "")}>
        <button className="group-title" aria-expanded={open} title={title} onClick={toggle}>
          {open ? <ChevronDown size={13} /> : <ChevronRight size={13} />}
          {sub ? <Layers size={14} /> : <Folder size={15} />}
          <span className="ellipsis">{name}</span>
        </button>
        <IconButton
          className="entry-menu"
          label={"在 " + (sub ? project.name + " / " : "") + name + " 新建对话"}
          title={"在「" + name + "」新建对话"}
          onClick={create}
        >
          <SquarePen />
        </IconButton>
        <Pop
          noArrow
          label={"管理" + what + " " + (sub ? project.name + " / " : "") + name}
          className="entry-menu"
          title={"管理" + what}
          width={178}
          align="end"
          items={items}
        >
          <Ellipsis size={15} />
        </Pop>
      </div>
      {open && <div className="group-box">{children}</div>}
    </div>
  );
}
const modes = ["对话", "项目", "工作区"] as const;
type Mode = (typeof modes)[number];
function Rows({ chats, others }: { chats: Chat[]; others: Discovered[] }) {
  const [count, more] = useState(100);
  const entries = [...chats, ...others].sort(
    (a, b) => Number("pinned" in b && b.pinned) - Number("pinned" in a && a.pinned) || b.updated - a.updated,
  );
  return (
    <>
      {entries
        .slice(0, count)
        .map((c) => ("key" in c ? <ExternalEntry key={c.key} item={c} /> : <ChatEntry key={c.id} item={c} />))}
      {entries.length > count && (
        <button className="flat-action" onClick={() => more((n) => n + 100)}>
          显示更多对话
        </button>
      )}
    </>
  );
}
export function Sidebar({ collapsed, toggle }: Collapse) {
  const { project, workspaceID = "", chat, task, page, snap, show, select, newChat } = useShell();
  const [mode, change] = useState<Mode>("工作区");
  const [folded, fold] = useState<Record<string, boolean>>({});
  const [expanded, expand] = useState<Record<string, boolean>>({});
  const others = useRecent();
  const projects = snap.workspace.projects.filter((p) => !p.archived);
  const chats = snap.workspace.chats.filter((c) => activeLocation(snap.workspace.projects, c));
  const hasArchive =
    snap.workspace.projects.some((p) => p.archived || p.workspaces?.some((w) => w.archived)) ||
    snap.workspace.chats.some((c) => c.archived);
  const key = project.id + "/" + workspaceID;
  useEffect(() => {
    fold((f) => ({ ...f, [project.id]: false, [key]: false }));
    expand((e) => ({ ...e, [project.id]: true, [key]: true }));
  }, [key, chat?.id]);
  function props(k: string, active: boolean) {
    const open = !folded[k] && (active || !!expanded[k]);
    return {
      open,
      toggle: () => {
        fold((f) => ({ ...f, [k]: open }));
        expand((e) => ({ ...e, [k]: !open }));
      },
    };
  }
  const create: Item[] = [
    { label: "新建项目", icon: <FolderPlus />, action: () => show({ type: "project" }) },
    { label: "新建工作区", icon: <Layers />, action: () => show({ type: "workspace", projectID: project.id }) },
  ];
  if (collapsed) return null;
  return (
    <aside className="sidebar">
      <div className="sidebar-window" onMouseDown={drag}>
        <div className="brand">
          <Logo size={25} />
          <b>FewPeers</b>
        </div>
        <IconButton label="收起侧栏" onClick={toggle}>
          <PanelLeft />
        </IconButton>
      </div>
      <nav className="side-nav" aria-label="工作台">
        <div className="split-create">
          <button
            className={"new-chat" + (page === "chat" && !chat && !task ? " selected" : "")}
            onClick={newChat}
            aria-label="新对话"
            title="新对话（⌘N）"
          >
            <SquarePen />
            新对话<kbd>⌘N</kbd>
          </button>
          <Pop
            className="new-opts"
            label="更多新建选项"
            title="新建项目或工作区"
            items={create}
            align="end"
            noArrow
            width={181}
          >
            <ChevronDown size={15} />
          </Pop>
        </div>
        <button
          className={page === "board" ? "selected" : ""}
          aria-label="看板"
          title="看板（⌘2）"
          onClick={() => select(project.id, chat?.id, "board", task?.id, workspaceID)}
        >
          <Columns3 />
          看板<kbd>⌘2</kbd>
        </button>
        <button aria-label="找对话" title="查找 FewPeers 或其他应用中的对话（⌘K）" onClick={() => show({ type: "search" })}>
          <Search />
          找对话<kbd>⌘K</kbd>
        </button>
      </nav>
      <div className="modes" aria-label="对话列表分组">
        {modes.map((m) => (
          <button key={m} aria-pressed={mode === m} onClick={() => change(m)}>
            {m}
          </button>
        ))}
      </div>
      <div className="recent">
        {mode === "对话" ? (
          <Rows chats={chats} others={others} />
        ) : (
          projects.map((p) => {
            const local = chats.filter((c) => c.projectID === p.id);
            const found = project.id === p.id ? others : [];
            return (
              <Group key={p.id} project={p} {...props(p.id, p.id === project.id)}>
                {mode === "项目" ? (
                  <Rows chats={local} others={found} />
                ) : (
                  spaces(p).map((w) => {
                    const id = p.id + "/" + w.id;
                    return (
                      <Group key={id} project={p} sub={w} inside {...props(id, id === key)}>
                        <Rows
                          chats={local.filter((c) => w.id === (c.workspaceID ?? ""))}
                          others={id === key ? found : []}
                        />
                      </Group>
                    );
                  })
                )}
              </Group>
            );
          })
        )}
        {mode === "对话" && !chats.length && !others.length && (
          <p className="history-empty">对话会保存在这里</p>
        )}
        {hasArchive && (
          <div className="more-history">
            <button onClick={() => show({ type: "archive" })}>
              <Archive size={14} />
              已归档
            </button>
          </div>
        )}
      </div>
    </aside>
  );
}
