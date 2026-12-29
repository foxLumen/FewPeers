import { SkillNotice } from "./skill-notice";
import { useLayoutEffect, useRef, useState } from "react";
import { ArrowRight, ArrowRightLeft, FileText, GitFork, Plus, Scale } from "lucide-react";
import { Dialog, FormActions, Warning, useOperation } from "./kit";
import { addition, cachedCatalog, chooseModel, defaultChoice } from "./catalog";
import {
  Participant,
  PermissionPick,
  billing,
  readOnlyReason,
  useDisplayedModels,
  type DisplayedModels,
} from "./participants";
import {
  connectionFor,
  fileList,
  platformName,
  platformFor,
  preferred,
  responseText,
  running,
  sameSelection,
  sameTarget,
  selectionConflict,
  selectionModel,
  sources,
  transferText,
  unsaved,
} from "./model";
import type { Chat, Material, Permission, Reply, Target, Turn } from "./model";
import { FilePill } from "./chat";
import { locationFor } from "./locations";
import type { Panel } from "./shell";
import { useShell } from "./shell";
import { reason } from "./transport";

function duplicate(targets: Target[]) {
  return targets.some((t, i) => targets.slice(0, i).some((other) => selectionConflict(t, other)));
}

function Recipients({
  selection,
  kind,
  targets,
  change,
  limit,
  avoid = [],
}: {
  selection: DisplayedModels;
  kind: "评审" | "接手";
  targets: Target[];
  change: (next: Target[]) => void;
  limit: number;
  avoid?: Target[];
}) {
  const { project, workspaceID = "", snap } = useShell();
  const review = kind === "评审";
  function add() {
    const next = addition(snap, [...avoid, ...targets], project.id, workspaceID);
    // If no distinct default exists the new row stays editable. A duplicate cannot be sent.
    change([...targets, next ?? { ...targets[0] }]);
  }
  return (
    <div className="chat-recipients">
      <div className="field-row">
        <span className="row">
          {review ? <Scale size={16} /> : <ArrowRightLeft size={16} />}
          {review ? "评审者" : "接手的助手"}
        </span>
        {targets.length < limit && (
          <button type="button" className="text-button" onClick={add}>
            <Plus size={14} />
            {review ? "加评审" : "添加接手者"}
          </button>
        )}
      </div>
      <div className="participants">
        {targets.map((target, i) => (
          <Participant
            selection={selection}
            key={i}
            kind={kind}
            index={i}
            numbered={targets.length > 1}
            value={target}
            choose={(t) => change(targets.map((value, j) => (j === i ? t : value)))}
            remove={targets.length > 1 ? () => change(targets.filter((_, j) => j !== i)) : undefined}
          />
        ))}
      </div>
      {targets.some((t) => t.route === "pi" || sources[t.route].api) && (
        <p className="chat-cost">
          {targets.some((t) => sources[t.route].api) && "API 按量计费。"}
          {targets.some((t) => t.route === "pi") && "Pi 沿用自身设置，可能产生 API 费用。"}
        </p>
      )}
    </div>
  );
}

function ReviewPictures({ files }: { files?: Material[] }) {
  return files?.filter((file) => file.kind === "image").map((file, i) => <FilePill key={i} item={file} />);
}

function ReviewSummary({ turn }: { turn: Turn }) {
  const { snap } = useShell();
  const [expanded, setExpanded] = useState(false);
  const count = turn.replies.filter((r) => r.status === "done").length;
  return (
    <div className="summary-box">
      <strong>{count} 份完整回答</strong>
      <span className="help">　包含本轮问题、交接内容、附件和回答中的文档。</span>
      <button
        type="button"
        aria-expanded={expanded}
        className="text-button"
        onClick={() => setExpanded(!expanded)}
      >
        {expanded ? "收起原问题和资料" : "查看原问题和资料"}
      </button>
      {expanded && (
        <>
          <pre>{[turn.prompt, turn.context, fileList(turn.files)].filter(Boolean).join("\n\n")}</pre>
          <ReviewPictures files={turn.files} />
        </>
      )}
      {count < turn.replies.length && (
        <p className="help">未完成的回答会跳过。评审完成后，这一轮不能再重试回答。</p>
      )}
      {turn.replies.map(
        (r, i) =>
          r.status === "done" && (
            <details key={r.id}>
              <summary>
                {String.fromCharCode(65 + i)} · {platformName(platformFor(r.target))} ·{" "}
                {billing(snap, r.target, true)}
                {r.modelUsed ? " · " + r.modelUsed : r.target.model && " · 所选型号 " + r.target.model}
              </summary>
              <pre>{responseText(r)}</pre>
              <ReviewPictures files={r.documents} />
            </details>
          ),
      )}
    </div>
  );
}

// A model lookup can outlive a moved project, a changed folder or the selected draft.
function useDestination() {
  const { project, workspaceID = "", chat, task } = useShell();
  const folder = locationFor(project, workspaceID)?.folder ?? "";
  const related = (project.related ?? []).filter((path) => path !== folder);
  const key = JSON.stringify([project.id, workspaceID, folder, related, chat?.id, task?.id]);
  const [initial] = useState(key);
  const active = useRef(key);
  useLayoutEffect(() => {
    active.current = key;
  }, [key]);
  return { destinationChanged: key !== initial, stillHere: () => active.current === initial };
}

function unboundReviewer(t: Target) {
  return !sources[t.route].api && t.route !== "pi" && !t.loginID && !t.accountID;
}

export function ReviewDialog({ turn, reply, close }: { turn?: Turn; reply?: Reply; close: () => void }) {
  const { snap, chat, project, workspaceID = "", draft, setDraft, action, toast } = useShell();
  const { destinationChanged, stillHere } = useDestination();
  const [sending, setSending] = useState(false);
  const form = useRef<HTMLFormElement>(null);
  const selection = useDisplayedModels((target, loginID) =>
    setTargets(rows => rows.map(t => t === target ? { ...t, loginID } : t)));
  const op = useOperation();
  const candidates = turn ? turn.replies.map((r) => r.target) : draft.targets;
  const existing = turn?.judge ? [turn.judge, ...(turn.extraJudges ?? [])] : [];
  const occupied = existing.filter((r) => r.id !== reply?.id).map((r) => r.target);
  const singleRetry = !!reply && existing.length === 1 && reply.id === turn?.judge?.id;
  const groupRetry = !!reply && !singleRetry;
  const limit = groupRetry ? 1 : (snap.workspace.preferences?.reviewLimit || 2) - occupied.length;
  const [targets, setTargets] = useState<Target[]>(() => {
    if (reply) return [reply.target];
    if (turn?.requestedJudge) return [turn.requestedJudge, ...(turn.extraRequested ?? [])];
    if (!turn && draft.review) return [draft.review.target, ...(draft.review.more ?? [])];
    const next = addition(snap, [...candidates, ...occupied], project.id, workspaceID, !!turn);
    return [next ?? defaultChoice(snap, preferred(snap), project.id, workspaceID)];
  });
  const [instructions, setInstructions] = useState((turn ? turn.criteria : draft.review?.criteria) ?? "");
  const [confirmed, setConfirmed] = useState(false);
  const legacySource = reply && unboundReviewer(reply.target)
    ? reply.id
    : !turn?.judge && turn?.requestedJudge && [turn.requestedJudge, ...(turn.extraRequested ?? [])].some(unboundReviewer)
      ? turn.id : undefined;
  const [approved, setApproved] = useState("");
  const recipients = JSON.stringify(targets);
  const locked = !!turn?.judge && !(singleRetry && targets.length === 1);
  const criteria = locked ? (turn.criteria ?? "") : instructions;
  const selfReview = (people: Target[]) =>
    turn?.replies.some((r) => r.status === "done" && people.some((t) => {
      if (t.route !== r.target.route) return false;
      const model = (id: string) => selectionModel(t.route, t.route === "cursor" ? id.replace(/-fast$/, "") : id);
      return (!r.target.model && !r.modelUsed) || model(r.target.model) === model(t.model) ||
        (!!r.modelUsed && model(r.modelUsed) === model(t.model));
    }));
  const self = selfReview(targets);
  function effective(t: Target) {
    if (t.effort || t.executor || !sources[t.route].api) return t;
    const model = cachedCatalog(project.id, workspaceID, t)?.models.find((m) => m.id === t.model);
    return model ? { ...t, effort: chooseModel(t, model).effort } : t;
  }
  function problem(people: Target[]) {
    if (duplicate(people)) return "请为每位评审者选择不同的模型组合。";
    if (people.some((t) => candidates.some((answer) => selectionConflict(answer, t, !!turn))))
      return turn ? "同一平台请使用与回答者一致的本机登录。" : "请另选评审者，也可以在回答完成后邀请原模型。";
    if (people.some((t) => occupied.some((prev) => sameSelection(effective(prev), effective(t)))))
      return "这位评审者已参加本轮评审，请另选一位。";
    if (
      singleRetry &&
      people.length > 1 &&
      !people.some((t) => sameSelection(effective(t), effective(reply.target)))
    )
      return "同时追加评审时，请保留原评审者。若要替换，只选一位即可。";
    if (people.length > limit) return "超过当前评审人数上限，请移除多出的评审者。";
    return "";
  }
  const conflict = !sending && destinationChanged ? "工作区已变更，请重新打开评审。" : problem(targets);
  const disabled =
    !!conflict ||
    (self && !confirmed) ||
    (!!legacySource && (approved !== recipients || targets.some(unboundReviewer))) ||
    targets.some((t) => !connectionFor(snap, t).available) ||
    (turn
      ? !chat || running(chat) || unsaved(chat) || !turn.replies.some((r) => r.status === "done")
      : !candidates.length);
  const title = !turn ? "预先邀请评审" : reply ? "重新评审" : turn.judge ? "追加评审" : "邀请评审";
  async function send() {
    if (disabled) return;
    const files = turn
      ? [...(turn.files ?? []), ...turn.replies.filter(r => r.status === "done")
          .flatMap(r => (r.documents ?? []).filter(f => f.kind === "image"))]
      : draft.files;
    const resolved = await Promise.all(targets.map((t) => selection.resolve(t, false, files)));
    if (!form.current || !stillHere()) return;
    const issue = problem(resolved);
    if (issue || (selfReview(resolved) && !confirmed)) {
      setTargets(resolved);
      return;
    }
    const [target, ...more] = resolved;
    const plan = { target, more: more.length ? more : undefined, criteria };
    if (!turn) {
      setDraft({ review: plan });
      close();
      return;
    }
    if (!chat) return;
    setSending(true);
    try {
      const expectedReplies = turn.replies.filter(r => r.status === "done").map(r => r.id);
      const retryReplyID = more.length ? undefined : reply?.id;
      await action("chat.review", {
        chatID: chat.id, turnID: turn.id, expectedReplies, retryReplyID,
        selfConfirmed: confirmed || undefined, reassignFrom: legacySource, ...plan,
      });
      if (form.current) close();
    } catch (error) {
      if (form.current) throw error;
      toast("评审未确认。" + reason(error));
    } finally {
      setSending(false);
    }
  }
  return (
    <form ref={form} onSubmit={op.submit(send)}>
      <Dialog
        title={title}
        size="wide chat-collab"
        close={close}
        subtitle={
          turn
            ? "每位评审者只读、独立作答，互相看不到评审意见。"
            : "仅本轮。所有回答成功保存后才开始评审，评审者只能阅读。"
        }
        footer={
          <>
            <Warning value={conflict || op.error} />
            {sending && <p className="micro" role="status">请求已发出，关闭窗口后仍会处理。</p>}
            <FormActions
              cancel={close}
              cancelLabel={sending ? "关闭窗口" : "取消"}
              submit={sending ? "正在提交…" : turn ? "开始评审" : "确认邀请"}
              busy={op.busy}
              disabled={disabled}
            />
          </>
        }
      >
        <fieldset className="form chat-fields" disabled={op.busy}>
          <Recipients
            selection={selection}
            kind="评审"
            targets={targets}
            limit={limit}
            avoid={[...candidates, ...occupied]}
            change={(next) => {
              setTargets(next);
              setApproved("");
              setConfirmed(false);
              op.setError("");
            }}
          />
          <SkillNotice reviews={targets} />
          <label>
            评审要求
            <textarea
              aria-label="评审要求"
              rows={3}
              maxLength={3000}
              value={criteria}
              readOnly={locked}
              onChange={(e) => setInstructions(e.target.value)}
              placeholder={locked ? "未填写额外要求" : "例如，复算总开支，指出遗漏，给出修改建议。"}
            />
          </label>
          {locked && <p className="micro">
            {groupRetry ? "重新评审沿用本轮要求，其他评审意见会保留。" : "追加评审沿用本轮要求，原评审意见会保留。"}
          </p>}
          {legacySource && (
            <label className="check">
              <input type="checkbox" disabled={targets.some(unboundReviewer)} checked={approved === recipients}
                onChange={(e) => setApproved(e.target.checked ? recipients : "")} />
              原记录未保存评审账号。我确认将问题、资料和已完成的回答发送给
              {targets.map(t => platformName(platformFor(t)) + " · " + billing(snap, t, true)).join("、")}
            </label>
          )}
          {turn && <ReviewSummary turn={turn} />}
          {self && (
            <label className="check">
              <input type="checkbox" checked={confirmed} onChange={(e) => setConfirmed(e.target.checked)} />
              确认让参与回答的同一模型独立评审
            </label>
          )}
        </fieldset>
      </Dialog>
    </form>
  );
}

type TransferPanel = Extract<Panel, { type: "transfer" }>;
type Scope = "selected" | "branch" | "whole";

// A fork follows the chosen answerer's own completed exchanges only. Judges
// have no shared conversation history; their selected opinion starts afresh.
function branchText(from: Chat, turn: Turn, reply: Reply) {
  if (!turn.replies.some((r) => r.id === reply.id)) return transferText(from, turn, reply, false);
  const lines = [from.origin?.preview ?? ""];
  for (const item of from.turns) {
    const current = item.id === turn.id;
    const own = current
      ? reply
      : item.replies.find((r) => r.status === "done" && sameTarget(r.target, reply.target));
    if (own) {
      lines.push(item.context ?? "", fileList(item.files), transferText(from, item, own, false));
    }
    if (current) break;
  }
  return lines.filter(Boolean).join("\n\n");
}

export function TransferDialog({ data, close }: { data: TransferPanel; close: () => void }) {
  const { from, turn, reply } = data;
  const { snap, project, workspaceID = "", submitQuestion, select, toast } = useShell();
  const form = useRef<HTMLFormElement>(null);
  const { destinationChanged, stillHere } = useDestination();
  const [sending, setSending] = useState(false);
  const selection = useDisplayedModels((target, loginID) =>
    setTargets(rows => rows.map(t => t === target ? { ...t, loginID } : t)));
  const fork = !!data.targets?.length;
  const op = useOperation();
  const hasBranch = fork && turn?.replies.some((r) => r.id === reply?.id);
  const [scope, setScope] = useState<Scope>(hasBranch ? "branch" : "selected");
  function original(choice: Scope) {
    if (!from || !turn || !reply) return data.context ?? "";
    if (choice === "branch") return branchText(from, turn, reply);
    const text = transferText(from, turn, reply, choice === "whole");
    // The full transcript filters incomplete replies. Keep the explicitly chosen excerpt.
    return choice === "whole" && reply.status !== "done"
      ? text + "\n\n选中的回复（未完成）\n" + responseText(reply)
      : text;
  }
  const [context, setContext] = useState(() => original(scope));
  const [prompt, setPrompt] = useState("");
  const [targets, setTargets] = useState<Target[]>(() => {
    if (data.targets?.length) return data.targets;
    const next = reply && addition(snap, [reply.target], project.id, workspaceID, true);
    return [next ?? defaultChoice(snap, preferred(snap), project.id, workspaceID)];
  });
  const [permission, setPermission] = useState<Permission>("readonly");
  const [confirm, setConfirm] = useState<Scope>();
  const count = Array.from(context).length;
  const limit = snap.workspace.preferences?.answerLimit || 3;
  const restriction = readOnlyReason(targets);
  const conflict = duplicate(targets);
  const requestError = conflict ? "请选择不同的助手或模型组合。" : op.error;
  const warning = !sending && destinationChanged ? "工作区已变更，请重新打开交接。" : requestError;
  const disabled =
    destinationChanged ||
    !prompt.trim() ||
    !context.trim() ||
    count > 80000 ||
    targets.length > limit ||
    conflict ||
    targets.some((t) => !connectionFor(snap, t).available);
  function changeScope(next: Scope) {
    if (context !== original(scope) && confirm !== next) {
      setConfirm(next);
      return;
    }
    setContext(original(next));
    setScope(next);
    setConfirm(undefined);
  }
  async function send() {
    if (disabled) return;
    const resolved = await Promise.all(targets.map((t) => selection.resolve(t)));
    if (!form.current || !stillHere()) return;
    if (duplicate(resolved)) {
      setTargets(resolved);
      return;
    }
    setSending(true);
    try {
      const id = await submitQuestion({
        projectID: project.id,
        workspaceID,
        sourceID: from?.id,
        context,
        prompt,
        targets: resolved,
        permission: readOnlyReason(resolved) ? "readonly" : permission,
      });
      if (!form.current) return;
      if (id && stillHere()) {
        select(project.id, id);
      } else {
        if (id) toast("新对话已提交到发起交接时的工作区。");
        close();
      }
    } catch (error) {
      if (form.current) throw error;
      toast("交接未确认。" + reason(error));
    } finally {
      setSending(false);
    }
  }
  return (
    <form ref={form} onSubmit={op.submit(send)}>
      <Dialog
        title={fork ? "从这里分叉" : reply ? "接着做" : "引用到新对话"}
        size="wide chat-collab"
        close={close}
        subtitle="确认交接的文字和新要求。原对话会保留。"
        footer={
          <>
            <Warning value={warning} />
            {sending && <p className="micro" role="status">请求已发出，关闭窗口后仍会处理。</p>}
            <FormActions
              cancel={close}
              cancelLabel={sending ? "关闭窗口" : "取消"}
              submit={sending ? "正在提交…" : "开始新对话"}
              busy={op.busy}
              disabled={disabled}
            />
          </>
        }
      >
        <fieldset className="form chat-fields" disabled={op.busy}>
          <Recipients
            selection={selection}
            kind="接手"
            targets={targets}
            limit={limit}
            change={(next) => {
              setTargets(next);
              setPermission("readonly");
              op.setError("");
            }}
          />
          <SkillNotice answers={targets} />
          <div className="field-row">
            <span>本次权限</span>
            <PermissionPick value={permission} change={setPermission} limit={restriction} />
          </div>
          <div>
            <div className="field-row">
              <label htmlFor="transfer-context">{fork && <GitFork size={14} />}交接内容</label>
              {from && turn && reply && (
                <div className="chat-scope">
                  {scope !== "selected" && (
                    <button type="button" className="text-button" onClick={() => changeScope("selected")}>
                      {confirm === "selected" ? "确认替换已编辑的内容" : "只用所选问答"}
                    </button>
                  )}
                  {hasBranch && scope !== "branch" && (
                    <button type="button" className="text-button" onClick={() => changeScope("branch")}>
                      {confirm === "branch" ? "确认替换已编辑的内容" : "只带这位助手的上下文"}
                    </button>
                  )}
                  {scope !== "whole" && (
                    <button type="button" className="text-button" onClick={() => changeScope("whole")}>
                      {confirm === "whole" ? "确认替换已编辑的内容" : "带上此前完整对话"}
                    </button>
                  )}
                </div>
              )}
            </div>
            <textarea
              className="handoff-text"
              id="transfer-context"
              rows={5}
              value={context}
              onChange={(e) => {
                setContext(e.target.value);
                setConfirm(undefined);
              }}
            />
            <p className={count > 80000 ? "warning" : "micro"}>
              {count.toLocaleString("zh-CN")} / 80,000 字
              {count > 80000 ? "，请删减后再发送。" : "，请检查是否包含敏感信息。"}
            </p>
          </div>
          <label>
            下一步要求
            <textarea
              aria-label="下一步要求"
              data-focus
              rows={2}
              maxLength={24000}
              value={prompt}
              onChange={(e) => setPrompt(e.target.value)}
              placeholder="接下来希望它完成什么？"
            />
          </label>
        </fieldset>
      </Dialog>
    </form>
  );
}

export function ExampleDialog({ close }: { close: () => void }) {
  const { show } = useShell();
  const [stage, setStage] = useState(0);
  const solution =
    "在图书馆办一场 30 人的手作体验。场地费 600 元，讲师费 1,200 元，材料费 900 元，预留 300 元。";
  const [context, setContext] = useState(solution);
  return (
    <Dialog
      title="体验一次协作"
      close={close}
      size="wide sample"
      subtitle="离线示例 · 以下内容已预先写好，不调用模型，不消耗额度。"
    >
      <div className="steps">
        {["独立回答", "邀请评审", "交接与跟进"].map((s, i) => (
          <button key={s} onClick={() => setStage(i)} className={stage === i ? "on" : ""}>
            <span>{i + 1}</span>
            {s}
          </button>
        ))}
      </div>
      <div className="sample-question">预算 3,000 元，怎样办一场 30 人的社区手作活动？</div>
      {stage === 0 && (
        <>
          <div className="sample-answers">
            <section>
              <span className="letter">A</span>
              <h3>花园里的小集市</h3>
              <p>租用社区花园，搭三张手作台。场地布置 1,200 元，材料 1,000 元，茶歇 500 元。</p>
            </section>
            <section>
              <span className="letter">B</span>
              <h3>图书馆共享课堂</h3>
              <p>在图书馆分两组轮流上课。场地 600 元，讲师 1,200 元，材料 900 元。</p>
            </section>
          </div>
          <p className="help">两位回答者收到相同的问题，各自作答。你可以自己比较，也可以让第三位评审。</p>
        </>
      )}
      {stage === 1 && (
        <section className="sample-review">
          <div className="row">
            <Scale size={18} />
            <h3>评审意见</h3>
          </div>
          <p>两个方案都花了 2,700 元。A 适合自由交流，但没有安排雨天场地。B 不受天气影响，也有明确的带领者。</p>
          <p>
            <b>建议采用 B。</b> {solution}
          </p>
        </section>
      )}
      {stage === 2 && (
        <div className="form">
          <p className="help">选取评审建议，改成自己的版本。这次直接把它放进看板，稍后继续。</p>
          <label>
            <span className="row">
              <FileText size={15} />
              准备交接的内容
            </span>
            <textarea rows={4} value={context} onChange={(e) => setContext(e.target.value)} />
          </label>
        </div>
      )}
      <div className="actions">
        <button type="button" className="button secondary" onClick={close}>
          退出示例
        </button>
        <button
          className="button primary"
          disabled={stage === 2 && !context.trim()}
          onClick={() => {
            if (stage < 2) setStage(stage + 1);
            else show({ type: "card", title: "筹备社区手作课", detail: context, stage: "todo" });
          }}
        >
          {["查看评审", "准备交接", "加入看板"][stage]}
          <ArrowRight size={15} />
        </button>
      </div>
    </Dialog>
  );
}
