import { useEffect, useState } from "react";
import { Archive, ArrowUp, FolderOpen, Folder, Layers, MessageCircle, RotateCcw, X } from "lucide-react";
import { Blank, Dialog, FormActions, IconButton, Warning, useOperation } from "./kit";
import { request } from "./transport";
import { useShell, type Panel } from "./shell";
import type { Chat, Project, Subspace } from "./model";
import { briefPath, spaces, locationFor, tail } from "./locations";

type Close = { close: () => void };
function useBusy(close: () => void) {
  const op = useOperation();
  return {
    ...op,
    close: () => {
      if (!op.busy) close();
    },
  };
}
export function ProjectDialog({ item, close, carryDraft }: Close & { item?: Project; carryDraft?: boolean }) {
  const { action, select, moveDraft } = useShell();
  const [name, setName] = useState(item?.name ?? "");
  const [folders, setFolders] = useState<string[]>(item?.folder ? [item.folder, ...(item.related ?? [])] : []);
  const op = useBusy(close);
  async function choose() {
    const selection = await request<{ folder: string; folders?: string[] }>("native.folders");
    const paths = [...new Set([...folders, ...(selection.folders ?? [selection.folder]).filter(Boolean)])];
    if (paths.length > 17) throw Error("一个项目最多可选一个主目录和 16 个关联目录。");
    if (!name.trim() && paths[0]) setName(tail(paths[0]));
    setFolders(paths);
  }
  return (
    <Dialog title={item ? "编辑项目" : "新建项目"} close={op.close}>
      <form
        className="form"
        onSubmit={op.submit(async () => {
          const saved = await action<Project>("project.save", {
            id: item?.id,
            name,
            folder: folders[0] ?? "",
            related: folders.slice(1),
          });
          if (item) close();
          else if (carryDraft) moveDraft(saved.id);
          else select(saved.id);
        })}
      >
        <label>
          项目名称
          <input
            data-focus
            value={name}
            maxLength={80}
            onChange={(e) => setName(e.target.value)}
            placeholder="例如，春日市集"
          />
        </label>
        <div className="field-row">
          本地文件夹
          <button
            type="button"
            className="button secondary"
            disabled={op.busy}
            onClick={() => void op.run(choose)}
          >
            <FolderOpen size={15} />
            选择文件夹
          </button>
        </div>
        {!!folders.length && (
          <div className="folder-list">
            {folders.map((path, i) => (
              <div className="picked-folder" key={path}>
                <small>{i === 0 ? "主工作区" : "关联目录"}</small>
                <span className="grow" title={path}>
                  {briefPath(path)}
                </span>
                {i > 0 && (
                  <IconButton
                    label={"设为主工作区 " + tail(path)}
                    disabled={op.busy}
                    onClick={() => setFolders([path, ...folders.filter((p) => p !== path)])}
                  >
                    <ArrowUp />
                  </IconButton>
                )}
                <IconButton
                  label={"移除目录 " + tail(path)}
                  disabled={op.busy}
                  onClick={() => setFolders(folders.filter((p) => p !== path))}
                >
                  <X />
                </IconButton>
              </div>
            ))}
          </div>
        )}
        <p className="help">
          {folders.length > 0 && "首个文件夹是主工作区，其他目录按对话权限读写。"}
          {item &&
          JSON.stringify(folders) !== JSON.stringify(item.folder ? [item.folder, ...(item.related ?? [])] : [])
            ? "更换目录会保留原文件和新对话草稿，工作区引用需重新选择。"
            : item?.folder
              ? "移除关联不会删除文件。"
              : !item && !folders.length ? "留空将在 ~/.fewpeers/projects 下创建独立的项目文件夹。同名目录会自动编号。" : ""}
        </p>
        <Warning value={op.error} />
        <FormActions
          submit={item ? "保存更改" : "创建项目"}
          cancel={op.close}
          busy={op.busy}
          disabled={!name.trim() || (!!item?.folder && !folders.length)}
        />
      </form>
    </Dialog>
  );
}

export function WorkspaceDialog({ data, close }: Close & { data: Extract<Panel, { type: "workspace" }> }) {
  const { action, select, moveDraft, project, snap } = useShell();
  const { item } = data;
  const [projectID, setProjectID] = useState(data.projectID ?? project.id);
  const [name, setName] = useState(item?.name ?? "");
  const [folder, setFolder] = useState(item?.folder ?? "");
  const op = useBusy(close);
  const owner = snap.workspace.projects.find((p) => p.id === projectID && !p.archived);
  const root = owner?.folder;
  type Checkout = { path: string; branch: string };
  const [git, setGit] = useState<{ root: string; items: Checkout[] }>();
  useEffect(() => {
    if (!root) return;
    let active = true;
    request<{ items: Checkout[] }>("native.worktrees", { folder: root })
      .then(({ items }) => { if (active) setGit({ root, items }); })
      .catch(() => { if (active) setGit(undefined); });
    return () => { active = false; };
  }, [root]);
  const checkouts = git && git.root === root ? git.items : [];
  const main = checkouts.find((row) => row.path === root);
  const alternatives = checkouts.filter((row) => row.path !== root &&
    !owner?.workspaces?.some((w) => w.folder === row.path));
  function choose(worktree?: Checkout) {
    void op.run(async () => {
      const result = await request<{ folder: string }>("native.folder", { folder: root, worktree: worktree?.path });
      if (!result.folder) return;
      setFolder(result.folder);
      const checkout = checkouts.find((row) => row.path === result.folder);
      if (!name.trim() || name === tail(folder) || name === checkouts.find((row) => row.path === folder)?.branch)
        setName(checkout?.branch ?? tail(result.folder));
    });
  }
  return (
    <Dialog title={item ? "编辑工作区" : "新建工作区"} close={op.close}>
      <form
        className="form"
        onSubmit={op.submit(async () => {
          const saved = await action<Subspace>("workspace.save", { projectID, id: item?.id, name, folder });
          if (item) close();
          else if (data.carryDraft) moveDraft(projectID, saved.id);
          else select(projectID, undefined, "chat", undefined, saved.id);
        })}
      >
        <label>
          所属项目
          <select disabled={!!item || op.busy} value={projectID} onChange={(e) => {
            setProjectID(e.target.value);
            setFolder("");
            if (name === tail(folder) || name === checkouts.find((row) => row.path === folder)?.branch) setName("");
          }}>
            {snap.workspace.projects
              .filter((p) => !p.archived)
              .map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name}
                </option>
              ))}
          </select>
        </label>
        <div className="workspace-root">
          <div className="row micro">
            项目位置
            {main && <span className="ellipsis">Git · {main.branch}</span>}
          </div>
          <div className="path-value" aria-label="项目位置" title={root}>
            {root ? briefPath(root) : "尚未关联本地目录"}
          </div>
        </div>
        {!!alternatives.length && (
          <div className="folder-list" role="group" aria-label="可选 Git 工作区">
            {alternatives.map((row) => (
              <button type="button" key={row.path} disabled={op.busy} className="picked-folder"
                title={row.path} onClick={() => choose(row)}>
                <Layers size={15} /><span className="ellipsis">{row.branch}</span>
                <small className="ellipsis">{briefPath(row.path)}</small>
              </button>
            ))}
          </div>
        )}
        <label>
          工作区名称
          <input
            data-focus
            maxLength={80}
            value={name}
            onChange={(e) => setName(e.target.value)}
            placeholder="例如，宣传物料"
          />
        </label>
        <div className="field-row">
          工作文件夹
          <button
            type="button"
            className="button secondary"
            disabled={op.busy}
            onClick={() => choose()}
          >
            <FolderOpen size={15} />
            选择文件夹
          </button>
        </div>
        {folder && (
          <div className="path-value" title={folder}>
            {briefPath(folder)}
          </div>
        )}
        <p className="help">
          {item && item.folder !== folder
            ? "新对话草稿会保留，原工作区引用需重新选择。"
            : main
              ? "可选择已有 Git 工作树或其他文件夹。不会切换分支或修改仓库。"
              : "可选择已有目录，也可以在系统窗口中新建文件夹。"}
        </p>
        <Warning value={op.error} />
        <FormActions
          submit={item ? "保存更改" : "创建工作区"}
          cancel={op.close}
          busy={op.busy}
          disabled={!owner || !folder || !name.trim()}
        />
      </form>
    </Dialog>
  );
}

export function ScopeDialog({ data, close }: Close & { data: Extract<Panel, { type: "scope" }> }) {
  const { action, snap } = useShell();
  const op = useBusy(close);
  const { project, workspace, action: mode } = data;
  const matches = (c: { projectID: string; workspaceID?: string }) =>
    c.projectID === project.id && (!workspace || c.workspaceID === workspace.id);
  const n = snap.workspace.chats.filter(matches).length;
  const tasks = snap.workspace.cards.filter(matches).length;
  const remove = mode === "delete";
  const name = workspace?.name ?? project.name;
  const verb = remove ? "删除" : "归档";
  return (
    <Dialog title={verb + (workspace ? "工作区" : "项目")} close={op.close}>
      <form
        className="form"
        onSubmit={op.submit(async () => {
          await action(workspace ? "workspace.edit" : "project.edit", {
            projectID: project.id,
            id: workspace?.id,
            action: mode,
          });
          close();
        })}
      >
        <p>
          「{name}」包含 {n} 个对话、{tasks} 个任务。
        </p>
        <p className="help">
          {remove
            ? "上述内容、所属的设置及归档记录将从 FewPeers 中永久删除。"
            : "归档后其中的记录将隐藏，随时可以从「已归档」恢复。"}
          磁盘上的文件和原应用的会话都会保留。
        </p>
        <Warning value={op.error} />
        <FormActions submit={"确认" + verb} cancel={op.close} danger={remove} busy={op.busy} />
      </form>
    </Dialog>
  );
}

export function EditDialog({ data, close }: Close & { data: Extract<Panel, { type: "chat" }> }) {
  const { item, action: mode } = data;
  const { snap, action, chat, select } = useShell();
  const [title, setTitle] = useState(item.title);
  const [projectID, setProjectID] = useState(item.projectID);
  const [workspaceID, setWorkspaceID] = useState(item.workspaceID ?? "");
  const project = snap.workspace.projects.find((p) => p.id === projectID)!;
  const remove = mode === "delete",
    move = mode === "move";
  const op = useBusy(close);
  return (
    <Dialog title={remove ? "删除对话" : move ? "移动对话" : "重命名对话"} close={op.close}>
      <form
        className="form"
        onSubmit={op.submit(async () => {
          if (move) {
            await action("chat.move", { id: item.id, projectID, workspaceID, detach: true });
            if (item.id === chat?.id) select(projectID, item.id, "chat", undefined, workspaceID);
            else close();
          } else {
            await action("chat.edit", { id: item.id, title, action: mode });
            close();
          }
        })}
      >
        {remove ? (
          <p className="help">
            将删除 FewPeers 中的「{item.title}」及其中的资料。外部助手的原会话、关联任务和已交接的副本会保留。
          </p>
        ) : move ? (
          <>
            <p className="help">将「{item.title}」和关联任务一起移到</p>
            <label>
              目标项目
              <select
                value={projectID}
                onChange={(e) => {
                  setProjectID(e.target.value);
                  setWorkspaceID("");
                }}
              >
                {snap.workspace.projects
                  .filter((p) => !p.archived)
                  .map((p) => (
                    <option key={p.id} value={p.id}>
                      {p.name}
                    </option>
                  ))}
              </select>
            </label>
            <label>
              目标工作区
              <select value={workspaceID} onChange={(e) => setWorkspaceID(e.target.value)}>
                {spaces(project).map((w) => (
                  <option key={w.id} value={w.id}>
                    {w.name}
                  </option>
                ))}
              </select>
            </label>
            <p className="help">
              移动只变更工作位置，不搬动文件。若已连接原应用会话，将保留可见历史并断开续写，之后从新目录继续。
              {item.turns.some(t => t.files?.some(f => f.source && !f.source.revoked)) &&
                "原工作区引用将失效，需要时请重新选择。"}
            </p>
          </>
        ) : (
          <label>
            对话名称
            <input data-focus maxLength={120} value={title} onChange={(e) => setTitle(e.target.value)} />
          </label>
        )}
        <Warning value={op.error} />
        <FormActions
          submit={remove ? "确认删除" : move ? "确认移动" : "保存更改"}
          cancel={op.close}
          danger={remove}
          busy={op.busy}
          disabled={
            !title.trim() || (move && item.projectID === projectID && (item.workspaceID ?? "") === workspaceID)
          }
        />
      </form>
    </Dialog>
  );
}

export function ArchiveDialog({ close }: Close) {
  const { snap, action, toast } = useShell();
  const op = useBusy(close);
  const rows: {
    id: string;
    kind: "project" | "workspace" | "chat";
    name: string;
    scope: string;
    projectID: string;
  }[] = [];
  for (const p of snap.workspace.projects) {
    if (p.archived) {
      rows.push({ kind: "project", id: p.id, name: p.name, scope: "项目", projectID: p.id });
      continue;
    }
    for (const w of p.workspaces ?? [])
      if (w.archived)
        rows.push({ kind: "workspace", id: w.id, name: w.name, scope: p.name + " · 工作区", projectID: p.id });
    for (const c of snap.workspace.chats) {
      if (c.archived && c.projectID === p.id && locationFor(p, c.workspaceID))
        rows.push({
          kind: "chat",
          id: c.id,
          name: c.title,
          scope: p.name + " · " + locationFor(p, c.workspaceID)?.name,
          projectID: p.id,
        });
    }
  }
  return (
    <Dialog title="已归档" close={op.close}>
      {!rows.length && (
        <Blank icon={<Archive />} title="还没有归档的内容">
          <p>可从项目、工作区或对话旁的菜单归档。</p>
        </Blank>
      )}
      {rows.map((r) => (
        <div className="archived-row" key={r.kind + r.id}>
          {r.kind === "project" ? <Folder /> : r.kind === "chat" ? <MessageCircle /> : <Layers />}
          <span className="grow">
            {r.name}
            <small>{r.scope}</small>
          </span>
          <button
            className="button secondary"
            disabled={op.busy}
            aria-label={"恢复 " + r.name}
            onClick={() =>
              void op.run(async () => {
                await action(r.kind + ".edit", { action: "restore", id: r.id, projectID: r.projectID });
                toast("已恢复「" + r.name + "」");
              })
            }
          >
            <RotateCcw size={14} />
            恢复
          </button>
        </div>
      ))}
      <Warning value={op.error} />
    </Dialog>
  );
}
