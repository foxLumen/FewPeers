import { SkillNotice } from "./skill-notice";
import { useEffect, useLayoutEffect, useRef, useState } from "react";
import {
  ArrowUp,
  ArrowUpRight,
  Quote,
  CheckCheck,
  FileText,
  Folder,
  FolderOpen,
  FolderPlus,
  Layers,
  Paperclip,
  PencilLine,
  Play,
  Square,
  Split,
  UserPlus,
  X,
} from "lucide-react";
import { Friends, IconButton, Spinner, Warning, useOperation } from "./kit";
import { Pop } from "./pop";
import { Participant, PermissionPick, readOnlyReason, useDisplayedModels } from "./participants";
import { addition } from "./catalog";
import {
  accountFor,
  connectionFor,
  participants,
  running,
  sameTarget,
  sameAccount,
  sources,
  unsaved,
  latest,
  responseText,
  selectionConflict,
} from "./model";
import type { Draft, Material, Target } from "./model";
import { briefPath, locationFor, spaces } from "./locations";
import { checkMaterials, pastedPictures, validatePicture } from "./media";
import { FileMenu } from "./file-menu";
import { useShell } from "./shell";
import { request, reason } from "./transport";
import "./composer.css";

function Location() {
  const { project, workspaceID = "", snap, show, moveDraft, task, draft, toast } = useShell();
  const location = locationFor(project, workspaceID);
  const active = snap.workspace.projects.filter((p) => !p.archived);
  const folder = location?.folder;
  const roots = spaces(project);
  return (
    <div className="choose-place">
      <div className="place-picks">
        <Pop
          selector
          label="切换项目"
          disabled={!!task || draft.submitting}
          search={active.length > 7}
          width={264}
          items={[
            ...active.map((p) => ({
              key: p.id,
              label: p.name,
              detail: p.folder ? briefPath(p.folder) : undefined,
              active: p.id === project.id,
              action: () => {
                if (project.id !== p.id) moveDraft(p.id);
              },
            })),
            {
              label: "新建项目",
              section: "项目",
              icon: <FolderPlus size={15} />,
              action: () => show({ type: "project", carryDraft: true }),
            },
          ]}
        >
          <Folder size={15} />
          <span className="ellipsis">{project.name}</span>
        </Pop>
        <span className="muted">/</span>
        <Pop
          selector
          label="切换工作区"
          disabled={!!task || draft.submitting}
          search={roots.length > 7}
          width={264}
          items={[
            ...roots.map((w) => ({
              key: w.id,
              label: w.name,
              detail: w.folder ? briefPath(w.folder) : undefined,
              active: w.id === workspaceID,
              action: () => {
                if (w.id !== workspaceID) moveDraft(project.id, w.id);
              },
            })),
            {
              label: "新建工作区",
              section: "工作区",
              icon: <Layers size={15} />,
              action: () => show({ type: "workspace", projectID: project.id, carryDraft: true }),
            },
          ]}
        >
          <Layers size={15} />
          <span className="ellipsis">{location?.name}</span>
        </Pop>
      </div>
      {folder ? (
        <button
          className="place-path"
          title={"在访达中打开 " + folder}
          aria-label="在访达中打开工作区"
          onClick={() => void request("native.open", { path: folder }).catch((e) => toast(reason(e)))}
        >
          <span className="ellipsis">{briefPath(folder)}</span>
          <FolderOpen size={13} />
        </button>
      ) : (
        <button className="place-path" onClick={() => show({ type: "project", item: project })}>
          关联本地文件夹
        </button>
      )}
    </div>
  );
}
// Any shortcut which changes who receives the question must use the same
// reset rules as the participant picker, including full access and judges.
function changedAnswers(draft: Draft, next: Target[], toast: (message: string) => void): Partial<Draft> {
  const changes: Partial<Draft> = { targets: next, multi: next.length > 1 };
  const previous = draft.targets;
  const changed = next.length !== previous.length || next.some((t, i) =>
    !sameAccount(t, previous[i]) || t.executor !== previous[i].executor ||
    (!!previous[i].loginID && previous[i].loginID !== t.loginID));
  // Resolving an unknown identity for the first time is not a change.
  // Explicitly releasing a verified pin is, even before the next lookup.
  if (changed) changes.changedRecipients = true;
  if (changed && draft.review) {
    changes.review = undefined;
    toast("回答者已更换，请重新邀请评审。");
  }
  if (draft.permission === "full") changes.permission = "smart";
  return changes;
}
export function Start() {
  const { show, setDraft, draft, snap, task, select, project, workspaceID = "", toast } = useShell();
  function starter(prompt: string, compare = false) {
    const next =
      compare && draft.targets.length === 1 && (snap.workspace.preferences?.answerLimit ?? 3) > 1
        ? addition(snap, draft.targets, project.id, workspaceID)
        : undefined;
    setDraft({ prompt, ...(next ? changedAnswers(draft, [...draft.targets, next], toast) : {}) });
    requestAnimationFrame(() => {
      const area = document.querySelector<HTMLTextAreaElement>(".composer textarea");
      area?.focus();
      area?.setSelectionRange(prompt.length, prompt.length);
    });
  }
  return (
    <div className="home-scroll">
      <div className="home">
        <section className="welcome">
          <Friends />
          <h1>{task ? "一起推进这项任务" : "今天想做点什么？"}</h1>
          {task && <p className="help">发送后，对话会与看板任务关联。</p>}
          <Location />
        </section>
        <Composer home />
        {task ? (
          <div className="starts task-return">
            <button
              onClick={() => select(project.id, undefined, "board", task.id, workspaceID)}
              title={task.title}
            >
              <ArrowUpRight />
              <span className="ellipsis">返回看板 · {task.title}</span>
            </button>
          </div>
        ) : (
          <div className="starts">
            <button disabled={!!draft.prompt} onClick={() => starter("请帮我起草一份文档，读者是")}>
              <PencilLine />
              起草文档
            </button>
            <button
              disabled={!!draft.prompt}
              onClick={() => starter("请从成本、时间和风险三个角度比较下面的方案，并给出建议。\n", true)}
            >
              <Split />
              比较方案
            </button>
            <button onClick={() => show({ type: "example" })}>
              <Play />
              体验协作示例
            </button>
          </div>
        )}
      </div>
    </div>
  );
}
function invited(draft: Draft) {
  return draft.review ? [draft.review.target, ...(draft.review.more ?? [])] : [];
}
function recipients(draft: Draft) {
  return [...draft.targets, ...invited(draft)];
}
function equal(a: Target[], b: Target[]) {
  return a.length === b.length && a.every((t, i) => sameTarget(t, b[i]) && t.loginID === b[i].loginID);
}
function plan(targets: Target[], criteria = "") {
  return targets.length ? { target: targets[0], more: targets.slice(1), criteria } : undefined;
}
export function Composer({ home = false }: { home?: boolean }) {
  const {
    chat,
    project,
    workspaceID = "",
    task,
    draft,
    setDraft,
    finishSend,
    snap,
    show,
    submitQuestion,
    toast,
  } = useShell();
  const [drag, setDrag] = useState(false);
  const [mention, setMention] = useState<{ start: number; end: number; filter: string }>();
  const area = useRef<HTMLTextAreaElement>(null);
  const composing = useRef(false);
  const active = useRef<Draft | null>(draft);
  useLayoutEffect(() => {
    active.current = draft;
    return () => {
      active.current = null;
    };
  }, [draft]);
  const op = useOperation();
  const stop = useOperation();
  const generating = running(chat);
  const busy = op.busy || Boolean(draft.submitting);
  const hasContent = draft.prompt || draft.files.length || draft.context || draft.review;
  const selection = useDisplayedModels(!busy && hasContent ? (person, loginID) => {
    // Multiple recipients can resolve during the same render. Apply each
    // identity only to the very object that initiated the catalog lookup.
    setDraft(current => {
      const bind = (t: Target) => t === person ? { ...t, loginID } : t;
      if (current.targets.includes(person)) return { targets: current.targets.map(bind) };
      if (current.review && invited(current).includes(person))
        return { review: plan(invited(current).map(bind), current.review.criteria) };
    });
  } : undefined);
  const targets = draft.targets,
    judges = invited(draft),
    people = recipients(draft);
  const prefs = snap.workspace.preferences;
  const unavailable = people.find((t) => !connectionFor(snap, t).available);
  const hasPicture = draft.files.some(f => f.kind === "image");
  const blocked = (!draft.prompt.trim() && !hasPicture) || busy || unsaved(chat);
  const original = participants(chat);
  // A native conversation can be moved before it has received its first
  // local question. Its detached excerpt has no original recipients.
  const branch = original.length > 0 && !equal(original, targets);
  const native = !!chat?.origin && !branch;
  const limit = readOnlyReason(targets, native);
  const access = draft.permission ?? prefs?.permission ?? "smart";
  const multi = targets.length > 1;
  const paid = people.some((t) => sources[t.route].api);
  const pi = people.some((t) => t.route === "pi");
  const last = latest(chat);
  // Switching an existing team is explicit. No sibling answer, tool transcript
  // or attachment is inserted into the new context without a visible choice.
  const switchContext =
    last?.replies.length === 1 && last.replies[0].status === "done"
      ? "问题\n" + last.prompt + "\n\n回答\n" + responseText(last.replies[0])
      : "";
  useLayoutEffect(() => {
    const input = area.current;
    if (!input) return;
    input.style.height = "0";
    input.style.height = Math.min(Math.max(home ? 86 : 48, input.scrollHeight), home ? 182 : 143) + "px";
  }, [draft.prompt, home]);
  useEffect(() => {
    if (!generating) area.current?.focus({ preventScroll: true });
  }, [chat?.id, home]);
  function change(next: Target[], reviewing = false) {
    op.setError("");
    if (reviewing) {
      setDraft({ review: plan(next, draft.review?.criteria) });
      return;
    }
    const changes = changedAnswers(draft, next, toast);
    if (chat && equal(original, next)) changes.context = undefined;
    setDraft(changes);
  }
  function add(reviewing: boolean) {
    const next = addition(snap, reviewing ? people : targets, project.id, workspaceID);
    if (!next) {
      if (!people.some((t) => connectionFor(snap, t).available)) {
        show({ type: "settings", tab: "accounts" });
        return;
      }
      // Show a row even if the only available account still needs a second model.
      change([...(reviewing ? judges : targets), { ...people[0] }], reviewing);
      op.setError("请选择另一款模型或账号。只有一款时，也可以答完后再邀请它复核。");
      return;
    }
    change([...(reviewing ? judges : targets), next], reviewing);
  }
  async function attach(pending: Promise<Material[]>, at?: typeof mention) {
    setMention(undefined);
    const files = await pending;
    if (!files.length) return;
    checkMaterials(files);
    for (const file of files) if (file.kind === "image") await validatePicture(file.image);
    const current = active.current;
    if (!current) {
      toast("已离开原对话，未添加刚才选择的资料。");
      return;
    }
    if (!equal(people, recipients(current))) {
      toast("接收资料的助手已更换，未添加刚才选择的资料。请重新选择。");
      return;
    }
    const combined = [...current.files, ...files];
    checkMaterials(combined);
    const clear = at && current.prompt === draft.prompt;
    setDraft({
      files: combined,
      ...(clear ? { prompt: current.prompt.slice(0, at.start) + current.prompt.slice(at.end) } : {}),
    });
    requestAnimationFrame(() => {
      const el = area.current;
      el?.focus({ preventScroll: true });
      if (clear) el?.setSelectionRange(at.start, at.start);
    });
  }
  async function send() {
    if (generating || blocked) return;
    stop.setError("");
    if (unavailable) {
      if (unavailable.accountID && !accountFor(snap, unavailable))
        throw Error(chat ? "原账号已移除。请更换接收者，另开对话。" : "账号已移除，请重新选择接收者。");
      show({ type: "settings", tab: "accounts", route: unavailable.route, accountID: unavailable.accountID });
      return;
    }
    setDraft({ submitting: true });
    let id: string | undefined;
    try {
      const members = await Promise.all(
        people.map((t, i) => selection.resolve(t, original.length > 0 && !branch && i < targets.length, draft.files)),
      );
      if (members.some((t, i) => members.slice(0, i).some((o) => selectionConflict(t, o))))
        throw Error("有两位使用了相同的模型组合或冲突的登录，请调整后再发送。");
      if (!active.current) {
        toast("已离开原对话，未发送问题。");
        setDraft({ submitting: false });
        return;
      }
      id = await submitQuestion({
        projectID: project.id,
        workspaceID,
        chatID: branch ? undefined : chat?.id,
        cardID: task?.id,
        prompt: draft.prompt.trim() ? draft.prompt : "请分析图片中的内容。",
        // Normalized values above are for checking duplicate choices. A
        // continuation keeps its original stored identity, including legacy
        // participants whose default effort had never been recorded.
        targets: original.length && !branch ? targets : members.slice(0, targets.length),
        files: draft.files,
        permission: limit ? "readonly" : access,
        context: draft.context,
        sourceID: branch ? chat?.id : draft.sourceID,
        review: plan(members.slice(targets.length), draft.review?.criteria),
      });
    } catch (error) {
      setDraft({ submitting: false });
      throw error;
    }
    finishSend(id);
    if (id && active.current) requestAnimationFrame(() => window.dispatchEvent(new Event("fewpeers-bottom")));
  }
  function mentionAt(value: string, end: number) {
    const match = /(?:^|[^a-zA-Z0-9._%+-])@([^\s@]{0,90})$/.exec(value.slice(0, end));
    setMention(match ? { start: end - 1 - match[1].length, end, filter: match[1] } : undefined);
  }
  function list(rows: Target[], reviewing: boolean) {
    return rows.map((t, i) => (
      <Participant
        key={i}
        value={t}
        selection={selection}
        locked={!reviewing && !!original.length && !branch}
        index={i}
        kind={reviewing ? "评审" : "回答"}
        numbered={reviewing || rows.length > 1}
        native={!reviewing && native}
        choose={(newTarget) =>
          change(
            rows.map((v, j) => (i === j ? newTarget : v)),
            reviewing,
          )
        }
        remove={
          reviewing || rows.length > 1
            ? () =>
                change(
                  rows.filter((_, j) => i !== j),
                  reviewing,
                )
            : undefined
        }
      />
    ));
  }
  return (
    <div className={"composer-wrap" + (home ? " home-composer" : "")}>
      <div
        className={"composer" + (drag ? " fp-dragging" : "")}
        inert={!!draft.submitting && !generating}
        onDragOver={(e) => {
          if (!e.dataTransfer.types.includes("Files")) return;
          e.preventDefault();
          if (!busy) setDrag(true);
        }}
        onDragLeave={(e) => {
          if (!e.currentTarget.contains(e.relatedTarget as Node)) setDrag(false);
        }}
        onDrop={(e) => {
          e.preventDefault();
          setDrag(false);
          if (busy || !e.dataTransfer.files.length) return;
          const files = Array.from(e.dataTransfer.files);
          void op.run(async () => {
            if (!window.fewpeers?.drop) throw Error("请用回形针按钮选择资料。");
            await attach(
              window.fewpeers.drop(files).then((r) => {
                if (r.error) throw Error(r.error);
                return r.files ?? [];
              }),
            );
          });
        }}
      >
        {drag && <div className="file-drop">放开即可添加资料</div>}
        {(draft.files.length > 0 || branch) && (
          <div className="composer-materials">
            {!!draft.files.length && (
              <div className="attachments">
                {chat && draft.files.length > 2 && (
                  <span className="file-count">{draft.files.length} 份资料</span>
                )}
                {draft.files.map((file, i) => (
                  <div className={"attachment " + (file.kind ?? "text")} key={file.name + i}>
                    <button onClick={() => show({ type: "text", item: file })} title={file.name}>
                      {file.kind === "image" ? <img alt="" src={file.image} /> :
                        file.kind === "folder" ? <Folder size={14} /> :
                        !file.path && file.name.startsWith("引用") ? <Quote size={14} /> : <FileText size={14} />}
                      <span className="ellipsis">{file.name}</span>
                    </button>
                    <IconButton
                      label={"移除 " + file.name}
                      onClick={() => setDraft({ files: draft.files.filter((_, j) => i !== j) })}
                    >
                      <X />
                    </IconButton>
                  </div>
                ))}
              </div>
            )}
            {branch && (
              <div className="fork-note">
                <div className="row">
                  <strong>换了回答者，将另开对话</strong>
                  <button onClick={() => change(original)}>恢复原选择</button>
                </div>
                {switchContext ? (
                  <label className="check">
                    <input
                      type="checkbox"
                      checked={draft.context !== undefined}
                      onChange={(e) => setDraft({ context: e.target.checked ? switchContext : undefined })}
                    />
                    附上上一轮问题和回答
                  </label>
                ) : (
                  <small>仅发送本次输入和附件。要转交某个回答，请点「接着做」。</small>
                )}
                {draft.context !== undefined && (
                  <textarea
                    rows={3}
                    value={draft.context}
                    aria-label="引用的上下文"
                    onChange={(e) => setDraft({ context: e.target.value })}
                  />
                )}
              </div>
            )}
          </div>
        )}
        <textarea
          rows={1}
          aria-label="输入问题"
          ref={area}
          value={draft.prompt}
          maxLength={24000}
          className="question-input"
          readOnly={busy}
          placeholder={
            generating
              ? "可以先写下一个问题…"
              : hasPicture ? "请分析图片中的内容。" : home
                ? "输入消息，或粘贴图片…"
                : branch
                  ? "输入新对话的问题…"
                  : "继续聊聊…"
          }
          onChange={(e) => {
            setDraft({ prompt: e.target.value });
            mentionAt(e.target.value, e.target.selectionStart);
          }}
          onPaste={(event) => {
            if (busy) return;
            const files = Array.from(event.clipboardData.files).filter(f => f.type.startsWith("image/"));
            if (!files.length) return;
            event.preventDefault();
            void op.run(() => attach(pastedPictures(files)));
          }}
          onCompositionStart={() => {
            composing.current = true;
          }}
          onCompositionEnd={() => {
            composing.current = false;
          }}
          onKeyDown={(e) => {
            if (
              e.key === "Enter" &&
              !e.shiftKey &&
              !e.nativeEvent.isComposing &&
              !composing.current &&
              e.nativeEvent.keyCode !== 229
            ) {
              e.preventDefault();
              if (!e.repeat) void op.run(send);
            }
          }}
        />
        {area.current && mention && !busy && (
          <FileMenu
            anchor={area.current}
            filter={mention.filter}
            close={() => setMention(undefined)}
            attach={(pending) => void op.run(() => attach(pending, mention))}
          />
        )}
        <div className="composer-members">
          <div className="participants">{list(targets, false)}</div>
          {draft.review && (
            <div className="participants pre-review">
              {list(judges, true)}
              <input
                aria-label="评审要求"
                placeholder="评审要求（选填），如核对预算、标出遗漏"
                maxLength={3000}
                value={draft.review.criteria}
                onChange={(e) => setDraft({ review: plan(judges, e.target.value) })}
              />
            </div>
          )}
        </div>
        <div className="composer-tools">
          <IconButton
            label="添加资料"
            title="添加文件、文件夹或图片，也可以直接拖入"
            className="attach"
            disabled={draft.files.length >= 6 || busy}
            onClick={() => void op.run(() => attach(request<Material[]>("native.files", { folder: locationFor(project, workspaceID)?.folder })))}
          >
            <Paperclip />
          </IconButton>
          <PermissionPick value={access} change={(permission) => setDraft({ permission })} limit={limit} />
          <span className="invite-buttons">
            {targets.length < (prefs?.answerLimit || 3) && (
              <button onClick={() => add(false)} title="加一位独立回答同一个问题">
                <UserPlus size={14} />
                加一位
              </button>
            )}
            {judges.length < (prefs?.reviewLimit || 2) && (
              <button onClick={() => add(true)} title="回答完成后，按你的要求独立评审">
                <CheckCheck size={15} />
                加评审
              </button>
            )}
          </span>
          <span className="grow" />
          {generating ? (
            <IconButton
              label="停止生成"
              className="send stop"
              disabled={stop.busy}
              onClick={() =>
                void stop.run(async () => {
                  const r = await request<{ stopped: boolean }>("chat.stop", { chatID: chat?.id });
                  toast(r.stopped ? "正在停止" : "本轮已经结束");
                })
              }
            >
              <Square fill="currentColor" />
            </IconButton>
          ) : (
            <IconButton
              className="send"
              label="发送"
              title="发送（回车），换行用 Shift + 回车"
              disabled={blocked}
              onClick={() => void op.run(send)}
            >
              {busy ? <Spinner /> : <ArrowUp />}
            </IconButton>
          )}
        </div>
      </div>
      <Warning value={stop.error || op.error} />
      <SkillNotice answers={targets} reviews={judges} />
      {(multi || judges.length > 0 || paid || pi) && (
        <div className="under-composer">
          {multi &&
            (chat && !branch
              ? `${targets.length} 位分别延续自己的对话。`
              : `${targets.length} 位独立作答，彼此看不到回答。`)}
          {judges.length > 0 && `全部答完后由 ${judges.length} 位只读评审。`}
          {paid && "所选 API 按量计费。"}
          {pi && "Pi 可能产生 API 费用。"}
        </div>
      )}
    </div>
  );
}
