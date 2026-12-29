import { Component, useCallback, useEffect, useLayoutEffect, useRef, useState } from "react";
import type { ReactNode } from "react";
import { createRoot } from "react-dom/client";
import { X } from "lucide-react";
import { Board, CardDialog } from "./board";
import { Conversation, TextDialog } from "./chat";
import { ExampleDialog, ReviewDialog, TransferDialog } from "./collaboration";
import { Start } from "./composer";
import { RecipientSettings } from "./account-settings";
import { SettingsPage } from "./settings";
import { Usage } from "./usage";
import { Dialog, IconButton, Logo, Warning, useOperation } from "./kit";
import { Header, Sidebar } from "./navigation";
import { SearchDialog } from "./history";
import { ArchiveDialog, ProjectDialog, WorkspaceDialog, ScopeDialog, EditDialog } from "./organize";
import { clearExpiredPicks, portableFiles } from "./media";
import { defaultChoice, displayedChoice, invalidateWorkspaceCatalog, lastDisplayedChoice } from "./catalog";
import { activeLocation, locationFor, locationLabel, permissionAfterMove, spaces } from "./locations";
import { newDraft, latest, sameTarget, platformName, platformFor, allReplies, accountLabel } from "./model";
import type { Draft, Project, Subspace, Reply, Snapshot, Live, Target, Turn, Permission } from "./model";
import { ShellContext, useShell } from "./shell";
import type { Page, Panel, Question, Shell } from "./shell";
import { listen, onNotice, reason, request } from "./transport";
import "./styles.css";
type SettingsRoute = Extract<Panel, { type: "settings" }>;
function Overlay({ panel, close }: { panel: Panel; close: () => void }) {
  switch (panel.type) {
    case "card":
      return <CardDialog data={panel} close={close} />;
    case "search":
      return <SearchDialog selected={panel.selected} close={close} />;
    case "archive":
      return <ArchiveDialog close={close} />;
    case "project":
      return <ProjectDialog item={panel.item} carryDraft={panel.carryDraft} close={close} />;
    case "workspace":
      return <WorkspaceDialog data={panel} close={close} />;
    case "scope":
      return <ScopeDialog data={panel} close={close} />;
    case "chat":
      return <EditDialog data={panel} close={close} />;
    case "transfer":
      return <TransferDialog data={panel} close={close} />;
    case "judge":
      return <ReviewDialog turn={panel.turn} reply={panel.reply} close={close} />;
    case "text":
      return <TextDialog item={panel.item} save={panel.save} close={close} />;
    case "example":
      return <ExampleDialog close={close} />;
    default:
      return null;
  }
}

function PermissionPrompt({ event, count }: { event: Live; count: number }) {
  const { snap } = useShell();
  const clientBilling = event.purpose === "clientBilling";
  const c = snap.workspace.chats.find((v) => v.id === event.chatID);
  const p = snap.workspace.projects.find((v) => v.id === c?.projectID);
  const t = c?.turns.flatMap(allReplies).find((r) => r.id === event.replyID)?.target;
  const op = useOperation();
  const answer = (allow: boolean) =>
    void op.run(async () => {
      await request("approval.answer", { id: event.approvalID, allow });
    });
  return (
    <Dialog
      title={event.title ?? "需要你的确认"}
      close={() => answer(false)}
      subtitle={c && p ? locationLabel(p, c.workspaceID) + " · " + c.title : "正在核对这次操作…"}
      footer={
        <>
          <button className="button secondary" disabled={op.busy} onClick={() => answer(false)}>
            {clientBilling ? "取消发送" : "拒绝"}
          </button>
          <button className="button primary" disabled={!t || op.busy} onClick={() => answer(true)}>
            {clientBilling ? "按原应用设置发送一次" : "仅允许这一次"}
          </button>
        </>
      }
    >
      <div className="form">
        {t && (
          <p className="help">
            {[platformName(platformFor(t)), t.model, accountLabel(snap, t)].filter(Boolean).join(" · ")}
          </p>
        )}
        <pre className="path-value">{event.detail}</pre>
        <p className="micro">
          只对这一次操作生效。关闭窗口或等待超时会拒绝。
          {count > 1 ? "还有 " + (count - 1) + " 项等待确认。" : ""}
        </p>
        <Warning value={op.error} />
      </div>
    </Dialog>
  );
}

function continuedPermission(turn: Turn): Permission {
  if (!turn.permission || turn.permission === "full") return "readonly";
  return turn.scopeRevoked ? permissionAfterMove(turn.permission) : turn.permission;
}

function newDraftKey(projectID: string, workspaceID = "") {
  return JSON.stringify([projectID, workspaceID]);
}

function pinDraftRecipients(draft: Draft, pin: (target: Target) => Target): Draft {
  const { review } = draft;
  return {
    ...draft,
    targets: draft.targets.map(pin),
    review: review && { ...review, target: pin(review.target), more: review.more?.map(pin) },
  };
}

function projectRoots(project: Project, folder: string) {
  return (project.related ?? []).filter((path) => path !== folder);
}

type Position = { projectID?: string; workspaceID?: string; chatID?: string; page: Page; cardID?: string };
function Desktop({
  snap,
  refresh,
  approvals,
}: {
  snap: Snapshot;
  refresh: Shell["refresh"];
  approvals: Live[];
}) {
  const [position, setPosition] = useState<Position>({ page: "chat", projectID: snap.workspace.activeProject });
  const selected = useRef(snap.workspace.activeProject ?? snap.workspace.projects[0].id);
  const [panel, setPanel] = useState<Panel>();
  const [recipientSettings, configureRecipient] = useState<SettingsRoute>();
  const [catalogEpoch, reloadModels] = useState(0);
  const [workspaceCatalogEpochs, reloadWorkspaceModels] = useState<Record<string, number>>({});
  const [settings, openSettings] = useState<SettingsRoute>({ type: "settings" });
  const [collapsed, setCollapsed] = useState(false);
  const [drafts, updateDrafts] = useState<Record<string, Draft>>({});
  useLayoutEffect(() => {
    updateDrafts(prev => clearExpiredPicks(prev, snap.workspace));
  }, [snap.workspace]);
  const [emptyEditor, resetEditor] = useState(0);
  const [notice, toast] = useState("");
  const projects = snap.workspace.projects.filter((p) => !p.archived);
  const chat = snap.workspace.chats.find((c) => c.id === position.chatID && activeLocation(projects, c));
  const task = chat
    ? undefined
    : snap.workspace.cards.find((c) => c.id === position.cardID && !c.chatID && activeLocation(projects, c));
  const project =
    projects.find((p) => p.id === (chat?.projectID ?? task?.projectID ?? position.projectID)) ?? projects[0];
  const requested = chat ? chat.workspaceID : task ? task.workspaceID : position.workspaceID;
  const workspaceID = locationFor(project, requested)?.id ?? "";
  const folder = locationFor(project, workspaceID)?.folder ?? "";
  const expectedLocation = {
    projectID: project.id,
    workspaceID,
    folder,
    related: projectRoots(project, folder),
  };
  const panelLocation = panel?.type === "search"
    ? JSON.stringify(expectedLocation)
    : "";
  const editor = JSON.stringify([expectedLocation, chat?.id ?? "", task?.id ?? ""]);
  // Remount when a path changes to cancel stale pickers and preflight checks.
  // The unsent question itself belongs to the logical workspace.
  const slot = chat || task ? editor : newDraftKey(project.id, workspaceID);
  const fresh = newDraft(snap, chat);
  if (!chat?.origin && !latest(chat))
    fresh.targets = [defaultChoice(snap, fresh.targets[0], project.id, workspaceID)];
  const prior = latest(chat);
  const permissionLocation = {
    projectID: project.id, workspaceID, chatID: chat?.id, roots: [folder, ...expectedLocation.related],
  };
  const draft = drafts[slot] ?? {
    ...fresh,
    permissionLocation,
    permission: prior ? continuedPermission(prior) : (snap.workspace.preferences?.permission ?? "smart"),
    ...(task ? { prompt: [task.title, task.detail].filter(Boolean).join("\n\n") } : {}),
  };
  // Reopening an origin in this window can verify a previously unknown
  // login or model without changing the chat ID. Only fill in missing
  // information for an untouched recipient in that same empty thread.
  useLayoutEffect(() => {
    const saved = drafts[slot];
    const verified = chat?.origin?.target;
    if (!saved || saved.submitting || saved.changedRecipients || prior || !verified || !(verified.loginID || verified.accountID) ||
        saved.targets.length !== 1) return;
    const original = saved.targets[0];
    // If only its named binding is enabled, reopening can also promote
    // the same verified login. Never migrate between unrelated identities.
    if (sameTarget(original, verified) && original.loginID === verified.loginID) return;
    if (original.accountID && original.accountID !== verified.accountID ||
        original.loginID && original.loginID !== (verified.loginID || verified.accountID)) return;
    const resolved = { ...original, accountID: verified.accountID, model: original.model || verified.model };
    if (!sameTarget(resolved, verified)) return;
    updateDrafts(prev => prev[slot] === saved
      ? { ...prev, [slot]: { ...saved, targets: [verified] } }
      : prev);
  }, [drafts, slot, chat, prior]);
  useEffect(() => {
    if (!task || drafts[slot] || position.page !== "chat") return;
    updateDrafts((prev) => (prev[slot] ? prev : { ...prev, [slot]: draft }));
  }, [task, drafts, slot, position.page, draft]);
  const select = useCallback(
    (projectID: string, chatID?: string, page: Page = "chat", cardID?: string, workspaceID?: string) => {
      if (selected.current !== projectID) {
        selected.current = projectID;
        void request("project.select", { projectID }).catch(() =>
          toast("无法记住当前项目，下次打开可能回到上一项目。"),
        );
      }
      setPosition({ projectID, chatID, page, cardID, workspaceID });
      setPanel(undefined);
    },
    [],
  );
  function moveDraft(projectID: string, nextWorkspace = "") {
    const destination = newDraftKey(projectID, nextWorkspace);
    if (chat || task || draft.submitting || slot === destination) return;
    if (drafts[slot] && drafts[destination]) {
      toast("目标位置已有草稿。两份都已保留，切回原位置可继续编辑。");
    } else if (drafts[slot]) {
      const pin = (target: Target) => displayedChoice(snap, target, project.id, workspaceID);
      const files = portableFiles(draft.files);
      if (files.length < draft.files.length) toast("已移除原工作区的引用，请在新位置重新选择。");
      const moved: Draft = {
        ...pinDraftRecipients(draft, pin), files,
        permissionLocation: undefined,
        permission: permissionAfterMove(draft.permission),
      };
      updateDrafts((previous) => {
        const next = { ...previous, [destination]: moved };
        delete next[slot];
        return next;
      });
    }
    select(projectID, undefined, "chat", undefined, nextWorkspace);
  }
  function show(next?: Panel) {
    if (next?.type === "settings") {
      if (panel?.type === "transfer" || panel?.type === "judge") {
        configureRecipient(next);
        return;
      }
      setPanel(undefined);
      openSettings(next);
      setPosition((current) => ({ ...current, page: "settings" }));
      return;
    }
    setPanel(next);
  }
  function clearDraft() {
    updateDrafts((prev) => {
      const next = { ...prev };
      delete next[slot];
      return next;
    });
  }
  const setDraft: Shell["setDraft"] = (update) => {
    updateDrafts((prev) => {
      const current = prev[slot] ?? draft;
      const change = typeof update === "function" ? update(current) : update;
      if (!change || (current.submitting && change.submitting !== false)) return prev;
      return { ...prev, [slot]: { ...current, ...change, permissionLocation } };
    });
  };
  function finishSend(id?: string) {
    clearDraft();
    if (id)
      setPosition((current) =>
        current === position ? { projectID: project.id, workspaceID, chatID: id, page: "chat" } : current,
      );
  }
  function newChat() {
    if (!chat && !task && !draft.prompt && !draft.files.length && !draft.submitting) {
      clearDraft();
      resetEditor((v) => v + 1);
    }
    select(project.id, undefined, "chat", undefined, workspaceID);
    requestAnimationFrame(() =>
      document.querySelector<HTMLTextAreaElement>(".composer .question-input")?.focus(),
    );
  }
  async function afterAcceptance(message: string) {
    try {
      await refresh();
      return true;
    } catch {
      toast(message);
      // Never repeat a write because a subsequent snapshot could not be loaded.
      window.setTimeout(() => void refresh().catch(() => toast("列表仍未刷新，请重新打开应用。")), 450);
      return false;
    }
  }
  async function submitQuestion(params: Question) {
    const { id } = await request<{ id: string }>("chat.send", { ...params, expectedLocation });
    return (await afterAcceptance("问题已提交。列表刷新失败，不必重复发送。")) ? id : undefined;
  }
  function captureFolderEdit(method: "project.save" | "workspace.save", params: { id?: string; projectID?: string }) {
    const owner = projects.find((p) => p.id === (params.projectID ?? params.id));
    if (!owner || !params.id) return;
    const locations = spaces(owner).filter((location) => method === "project.save" || location.id === params.id);
    const staged = locations.map((location) => {
      const key = newDraftKey(owner.id, location.id);
      const here = !chat && !task && position.page === "chat" && key === slot;
      const seed = here && !drafts[key] ? draft : undefined;
      const original = drafts[key] ?? seed;
      const review = original?.review;
      const members = [...(original?.targets ?? []), ...(review ? [review.target, ...(review.more ?? [])] : [])];
      const pinned = new Map(members.map((target) => [target, lastDisplayedChoice(owner.id, location.id, target)]));
      return { key, here, seed, location, pinned };
    });
    return (saved: Project | Subspace) => {
      const next = method === "project.save" ? saved as Project : owner;
      const changed = staged.filter(({ location }) => {
        const current = method === "project.save" ? locationFor(next, location.id) : saved;
        return !!current && (current.folder !== location.folder ||
          JSON.stringify(projectRoots(owner, location.folder)) !== JSON.stringify(projectRoots(next, current.folder ?? "")));
      });
      if (!changed.length) return;
      for (const { location } of changed) invalidateWorkspaceCatalog(owner.id, location.id);
      reloadWorkspaceModels((previous) => {
        const epochs = { ...previous };
        for (const { key } of changed) epochs[key] = (epochs[key] ?? 0) + 1;
        return epochs;
      });
      updateDrafts((previous) => {
        let updated = previous;
        for (const { key, seed, pinned } of changed) {
          const current = previous[key] ?? seed;
          if (!current) continue;
          const pinnedDraft = pinDraftRecipients(current, (target) => pinned.get(target) ?? target);
          pinnedDraft.permission = permissionAfterMove(current.permission);
          pinnedDraft.permissionLocation = undefined;
          if (updated === previous) updated = { ...previous };
          updated[key] = pinnedDraft;
        }
        return updated;
      });
      if (changed.some(({ here }) => here) && portableFiles(draft.files).length < draft.files.length)
        toast("目录已变更，请重新选择工作区引用。");
    };
  }
  async function action<T>(method: string, params: unknown) {
    const dispatch = method === "chat.review" || method === "chat.retry";
    const savedFolder = method === "project.save" || method === "workspace.save"
      ? captureFolderEdit(method, params as { id?: string; projectID?: string })
      : undefined;
    const data = await request<T>(method, dispatch ? { ...(params as object), expectedLocation } : params);
    savedFolder?.(data as Project | Subspace);
    await afterAcceptance("操作已完成，列表正在刷新，不必重复操作。");
    return data;
  }
  useEffect(() => {
    if (!notice) return;
    const timer = window.setTimeout(() => toast(""), 4300);
    return () => clearTimeout(timer);
  }, [notice]);
  useEffect(() => onNotice(toast), []);
  useEffect(() => {
    function handle(key: string) {
      if (document.querySelector("dialog[open]")) return false;
      switch (key) {
        case "n":
        case "new":
          newChat();
          break;
        case "k":
        case "search":
          show({ type: "search" });
          break;
        case ",":
        case "settings":
          show({ type: "settings" });
          break;
        case "1":
        case "2":
          select(project.id, chat?.id, key === "1" ? "chat" : "board", task?.id, workspaceID);
          break;
        default:
          return false;
      }
      return true;
    }
    function keys(e: KeyboardEvent) {
      if (e.isComposing || e.repeat || e.altKey || e.defaultPrevented) return;
      if (
        e.key === "Escape" &&
        (position.page === "settings" || position.page === "usage") &&
        !document.querySelector("dialog[open],.fp-pop")
      ) {
        handle("1");
        return;
      }
      if ((e.metaKey || e.ctrlKey) && handle(e.key.toLowerCase())) e.preventDefault();
    }
    function command(e: Event) {
      handle((e as CustomEvent<string>).detail);
    }
    window.addEventListener("keydown", keys);
    window.addEventListener("fewpeers-command", command);
    return () => {
      window.removeEventListener("keydown", keys);
      window.removeEventListener("fewpeers-command", command);
    };
  });
  const controls = { collapsed, toggle: () => setCollapsed((v) => !v) };
  const value: Shell = {
    catalogEpoch: catalogEpoch + (workspaceCatalogEpochs[newDraftKey(project.id, workspaceID)] ?? 0),
    snap,
    project,
    workspaceID,
    chat,
    task,
    page: position.page,
    draft,
    setDraft,
    submitQuestion,
    finishSend,
    select,
    moveDraft,
    newChat,
    show,
    toast,
    refresh,
    action,
  };
  return (
    <ShellContext.Provider value={value}>
      <div className={"desktop" + (collapsed ? " collapsed" : "")}>
        <Sidebar {...controls} />
        <main>
          <Header {...controls} />
          {position.page === "settings" ? (
            <SettingsPage initial={settings} />
          ) : position.page === "usage" ? (
            <Usage
              snap={snap}
              onChat={(id) => {
                const c = snap.workspace.chats.find((c) => c.id === id);
                if (c && activeLocation(projects, c)) select(c.projectID, c.id);
                else show({ type: "archive" });
              }}
              onAccounts={() => show({ type: "settings", tab: "accounts" })}
              projectID={project.id} workspaceID={workspaceID} accountEpoch={catalogEpoch}
            />
          ) : position.page === "board" ? (
            <Board />
          ) : chat ? (
            <Conversation key={slot} chat={chat} />
          ) : (
            <Start key={editor + "-" + emptyEditor} />
          )}
        </main>
        {panel && <Overlay key={panel.type + panelLocation} panel={panel} close={() => show(undefined)} />}
        {recipientSettings && (
          <RecipientSettings
            initial={recipientSettings}
            close={() => {
              configureRecipient(undefined);
              reloadModels((n) => n + 1);
            }}
          />
        )}
        {approvals.length > 0 && (
          <PermissionPrompt key={approvals[0].approvalID} event={approvals[0]} count={approvals.length} />
        )}
        {notice && (
          <div className="toast" role="status">
            {notice}
            <IconButton label="关闭提示" onClick={() => toast("")}>
              <X />
            </IconButton>
          </div>
        )}
      </div>
    </ShellContext.Provider>
  );
}

function Stopped({ message }: { message: string }) {
  return (
    <div className="splash">
      <Logo size={58} />
      <h2>FewPeers</h2>
      <p role="alert">{message}</p>
    </div>
  );
}
class Guard extends Component<{ children: ReactNode }, { broken: boolean }> {
  state = { broken: false };
  static getDerivedStateFromError() {
    return { broken: true };
  }
  render() {
    return this.state.broken ? (
      <Stopped message="工作台显示遇到问题，请退出后重新打开。" />
    ) : (
      this.props.children
    );
  }
}

function App() {
  const [snap, setSnap] = useState<Snapshot>();
  const [fatal, setFatal] = useState("");
  const [approvals, queue] = useState<Live[]>([]);
  // Live updates can precede a send acknowledgement. Reconcile them by reply
  // identity and never overwrite a terminal record with an older checkpoint.
  const live = useRef(new Map<string, Reply>());
  const refresh = useCallback(async () => {
    const fresh = await request<Snapshot>("snapshot");
    const patch = (r: Reply) => {
      if (r.status !== "running") {
        live.current.delete(r.id);
        return r;
      }
      return live.current.get(r.id) ?? r;
    };
    for (const c of fresh.workspace.chats)
      for (const t of c.turns) {
        t.replies = t.replies.map(patch);
        if (t.judge) t.judge = patch(t.judge);
        if (t.extraJudges) t.extraJudges = t.extraJudges.map(patch);
      }
    setSnap((old) => (old && old.workspace.revision > fresh.workspace.revision ? old : fresh));
    return fresh;
  }, []);
  useEffect(() => {
    const unsubscribe = listen((ev) => {
      if (ev.approvalID && ev.kind === "approval") {
        queue((v) => (v.some((i) => i.approvalID === ev.approvalID) ? v : [...v, ev]));
        void refresh().catch(() => {});
        return;
      }
      if (ev.kind === "approval.closed") {
        queue((v) => v.filter((i) => i.approvalID !== ev.approvalID));
        return;
      }
      if (ev.kind === "fatal") {
        setFatal(ev.error || "本地服务已停止");
        return;
      }
      if (ev.kind === "changed") {
        void refresh().catch((e) => setFatal(reason(e)));
        return;
      }
      const update = ev.reply;
      if (!update || ev.kind !== "reply") return;
      live.current.set(update.id, update);
      const patch = (r: Reply) => (r.id === update.id ? update : r);
      setSnap((prev) => {
        if (!prev) return prev;
        const chats = prev.workspace.chats.map((c) =>
          c.id !== ev.chatID
            ? c
            : {
                ...c,
                turns: c.turns.map((t) => ({
                  ...t,
                  replies: t.replies.map(patch),
                  judge: t.judge && patch(t.judge),
                  extraJudges: t.extraJudges?.map(patch),
                })),
              },
        );
        return { ...prev, workspace: { ...prev.workspace, chats } };
      });
    });
    void refresh().catch((e) => setFatal(reason(e)));
    return unsubscribe;
  }, [refresh]);
  if (fatal) return <Stopped message={fatal} />;
  if (!snap)
    return (
      <div className="splash">
        <Logo size={54} />
        <span>打开本地工作台…</span>
      </div>
    );
  return <Desktop snap={snap} refresh={refresh} approvals={approvals} />;
}
createRoot(document.getElementById("root")!).render(
  <Guard>
    <App />
  </Guard>,
);
