import { SkillNotice } from "./skill-notice";
import { memo, useCallback, useEffect, useLayoutEffect, useRef, useState } from "react";
import {
  ArrowDown,
  ArrowRightLeft,
  ArrowUpRight,
  BookOpenText,
  Check,
  ChevronDown,
  CircleAlert,
  Clipboard,
  CornerUpLeft,
  Download,
  FileText,
  FolderOpen,
  Folder,
  Quote,
  Plus,
  ExternalLink,
  GitFork,
  Image as ImageIcon,
  RotateCcw,
  Scale,
  SquareArrowOutUpRight,
  SquareKanban,
} from "lucide-react";
import Markdown, { defaultUrlTransform } from "react-markdown";
import { checkMaterials, imageFormat, validatePicture, workspacePick } from "./media";
import remarkGfm from "remark-gfm";
import {
  accountFor,
  connectionFor,
  formatTime,
  latest,
  platformFor,
  platformName,
  requestCount,
  responseText,
  running,
  sources,
  unsaved,
} from "./model";
import type { Card, Chat, Material, Project, Reply, Turn } from "./model";
import { copyText, Dialog, IconButton, saveText, Spinner, useOperation, Warning } from "./kit";
import { reason, request } from "./transport";
import { useShell } from "./shell";
import { Mark, billing, effortLabel } from "./participants";
import { Pop } from "./pop";
import { activeLocation, locationFor } from "./locations";
import { Composer } from "./composer";
import { QuoteSelection } from "./quote-selection";

function InlinePicture({ url, name }: { url: string; name: string }) {
  const [checked, setChecked] = useState<{ url: string; valid: boolean }>();
  useEffect(() => {
    let active = true;
    void validatePicture(url).then(
      () => { if (active) setChecked({ url, valid: true }); },
      () => { if (active) setChecked({ url, valid: false }); },
    );
    return () => { active = false; };
  }, [url]);
  if (checked?.url !== url) return <span className="muted">〔图片〕</span>;
  if (!checked.valid) return <span className="muted">〔图片已损坏〕</span>;
  return <FilePill item={{ name, text: "", kind: "image", image: url }} />;
}

type PictureScope = {
  projectID: string;
  workspaceID: string;
  expectedFolder: string;
  chatID?: string;
  turnID?: string;
};

function pictureScope(projects: Project[], chat: Chat, turn?: Turn): PictureScope | undefined {
  if (chat.archived || (turn ? turn.locationRevoked : !chat.origin || chat.originLocationRevoked)) return;
  const project = projects.find(p => p.id === chat.projectID && !p.archived);
  const workspaceID = chat.workspaceID ?? "";
  const expectedFolder = project && locationFor(project, workspaceID)?.folder;
  if (expectedFolder) return { projectID: chat.projectID, workspaceID, expectedFolder, chatID: chat.id, turnID: turn?.id };
}

// Only show a click target for a plain path in this message's primary
// directory. URLs must never be assigned to an img or resolved by a browser.
function workspaceImagePath(url: string, folder: string) {
  if (!url || url.length > 12288 || !folder.startsWith("/") || folder === "/") return;
  let path: string;
  try {
    path = decodeURIComponent(url);
  } catch {
    return;
  }
  if (!/\.(png|jpe?g|gif)$/i.test(path) || /[\\:?#\p{Cc}\p{Cf}]/u.test(path)) return;
  if (path.startsWith("/")) {
    if (!path.startsWith(folder + "/")) return;
    path = path.slice(folder.length + 1);
  } else if (path.startsWith("./")) {
    path = path.slice(2);
  }
  if (path.split("/").some(part => !part.trim() || part.trimStart().startsWith("."))) return;
  return path;
}

function WorkspacePicture({ input }: { input: PictureScope & { path: string } }) {
  const { snap } = useShell();
  const op = useOperation();
  const [picture, setPicture] = useState<Material>();
  async function load() {
    const file = await request<Material>("files.reference", { ...input, root: 1 });
    if (file.kind !== "image" || file.imageID || !imageFormat(file.image)) throw Error("图片不可用");
    const { projectID, workspaceID, expectedFolder, chatID } = input;
    const project = snap.workspace.projects.find(p => p.id === projectID && !p.archived);
    if (!project || locationFor(project, workspaceID)?.folder !== expectedFolder) throw Error("工作区不可用");
    const photo: Material = { kind: "image", text: "", name: file.name, image: file.image };
    // If explicitly added to a draft, keep the normal workspace-pick boundary.
    const roots = [expectedFolder, ...(project.related ?? []).filter(path => path !== expectedFolder)];
    workspacePick(photo, { projectID, workspaceID, chatID, roots });
    setPicture(photo);
  }
  return (
    <span onClick={event => { event.preventDefault(); event.stopPropagation(); }}>
      {picture ? <FilePill item={picture} /> : (
        <button type="button" className="file-pill" aria-label={"查看工作区图片 " + input.path}
          title={input.path} disabled={op.busy} onClick={() => void op.run(load)}>
          <ImageIcon size={15} />
          <span>{op.busy ? "读取中" : op.error ? "图片不可用，重试" : "查看工作区图片"} · {input.path}</span>
        </button>
      )}
    </span>
  );
}

const plugins = [remarkGfm];
export const RichText = memo(function RichText({ text, ...scope }: { text: string } & Partial<PictureScope>) {
  return (
    <div className="markdown">
      <Markdown
        remarkPlugins={plugins}
        skipHtml
        urlTransform={(url, key) => key === "src" && imageFormat(url) ? url : defaultUrlTransform(url)}
        components={{
          img: ({ alt, src }) => {
            const url = typeof src === "string" ? src : "";
            const format = imageFormat(url);
            if (format) return <InlinePicture url={url} name={(alt || "图片") + "." + format} />;
            const { projectID, workspaceID = "", expectedFolder } = scope;
            const path = expectedFolder && workspaceImagePath(url, expectedFolder);
            if (projectID && expectedFolder && path) {
              const input = { ...scope, projectID, workspaceID, expectedFolder, path };
              return <WorkspacePicture key={JSON.stringify(input)} input={input} />;
            }
            return <span className="muted" title="未加载外部图片或本机路径，请在原应用查看">〔{alt || "原图不可用"}〕</span>;
          },
          a: ({ href, children }) =>
            href && /^https?:\/\//i.test(href) ? (
              <a
                href={href}
                title={href}
                onClick={(e) => {
                  e.preventDefault();
                  void request("native.link", { url: href }).catch(() => {});
                }}
              >
                {children}
                <SquareArrowOutUpRight size={11} />
              </a>
            ) : (
              <span>{children}</span>
            ),
          table: ({ children }) => (
            <div className="table-scroll">
              <table>{children}</table>
            </div>
          ),
          input: ({ checked }) => <input type="checkbox" disabled readOnly checked={!!checked} />,
        }}
      >
        {text}
      </Markdown>
    </div>
  );
});

// A history snapshot contains only image handles. Read bytes for nearby
// messages, share concurrent reads and release references on unmount.
const pendingPictures = new Map<string, Promise<string>>();
function StoredPicture({id, name}: {id: string; name: string}) {
  const mount = useRef<HTMLSpanElement>(null);
  const [image, setImage] = useState("");
  const [failed, setFailed] = useState(false);
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    const node = mount.current;
    if (!node) return;
    let active = true;
    function load() {
      let read = pendingPictures.get(id);
      if (!read) {
        read = request<string>("pictures.read", {id}).finally(() => pendingPictures.delete(id));
        pendingPictures.set(id, read);
      }
      void read.then((value) => {
        if (!active) return;
        if (imageFormat(value)) setImage(value);
        else setFailed(true);
      }, () => { if (active) setFailed(true); });
    }
    const observer = new IntersectionObserver((entries) => {
      if (!active || !entries.some((entry) => entry.isIntersecting)) return;
      observer.disconnect();
      load();
    }, {rootMargin: "480px 0px"});
    observer.observe(node);
    return () => { active = false; observer.disconnect(); };
  }, [id, attempt]);
  if (image) return <FilePill item={{name, text:"", kind:"image", image}} />;
  if (failed) return <button className="file-pill" title="无法读取原图，请重新载入"
    onClick={() => {setFailed(false); setAttempt((n) => n + 1);}}><RotateCcw size={15} />重新载入图片</button>;
  return <span className="photo-pending muted" ref={mount}>{name}</span>;
}

function PictureButton({ item }: { item: Material }) {
  const { show } = useShell();
  const [expanded, expand] = useState(false);
  const [broken, fail] = useState<string>();
  if (!imageFormat(item.image) || broken === item.image) return <span className="muted">图片已损坏</span>;
  return (
    <button
      type="button"
      className={"photo" + (expanded ? " enlarged" : "")}
      title={expanded ? "缩小图片" : "放大图片"}
      aria-label={"查看图片 " + item.name}
      onClick={(event) => {
        // Keep the open dialog mounted while inspecting a picture.
        if (event.currentTarget.closest("dialog")) expand(!expanded);
        else show({ type: "text", item });
      }}
    >
      <img loading="lazy" src={item.image} alt={item.name} onError={() => fail(item.image)} />
    </button>
  );
}

export function FilePill({ item, save = false }: { item: Material; save?: boolean }) {
  const { show } = useShell();
  if (item.source?.revoked) return (
    <span className="file-pill muted" title={item.name + " 的工作区授权已失效，请重新选择"}>
      <span>{item.name}</span> · 已失效
    </span>
  );
  if (item.kind === "image") {
    if (item.imageID) return <StoredPicture key={item.imageID} id={item.imageID} name={item.name} />;
    return <PictureButton item={item} />;
  }
  return (
    <button
      type="button"
      title={item.name}
      className={"file-pill" + (save ? " created" : "")}
      onClick={() => show({ type: "text", item, save })}
    >
      {item.kind === "folder" ? <Folder size={16} /> :
        !item.path && !save && item.name.startsWith("引用") ? <Quote size={16} /> : <FileText size={16} />}
      <span>{item.name}</span>
      {save && <ArrowUpRight size={14} />}
    </button>
  );
}
export function TextDialog({ item, save, close }: { item: Material; save?: boolean; close: () => void }) {
  const { toast, draft, setDraft } = useShell();
  const op = useOperation();
  const preview = useRef<HTMLDivElement>(null);
  const path = !save && item.path;
  const ref = item.kind === "file" || item.kind === "folder";
  const format = item.kind === "image" && imageFormat(item.image);
  if (format) return (
    <Dialog title={item.name} size="wide" close={close} subtitle={format.toUpperCase() + " 图片"}
      footer={<>
        <button className="button secondary" disabled={op.busy || draft.submitting} onClick={() => {
          // Markdown alt text is a caption and may contain slashes, colons
          // or more characters than the core permits in a material name.
          const name = item.name.trim();
          const safe = name && !name.startsWith(".") && !/[/\\:\p{Cc}\p{Cf}]/u.test(item.name) &&
            Array.from(item.name).length <= 120;
          const files = [...draft.files, safe ? item : { ...item, name: "图片." + format }];
          try {
            checkMaterials(files);
            setDraft({ files });
            close();
          } catch (err) {
            op.setError(reason(err));
          }
        }}>
          <Plus size={15} />添加到输入框
        </button>
        <button className="button primary" disabled={op.busy} onClick={() => void op.run(async () => {
          const result = await request<{ saved: boolean }>("native.saveImage", { image: item.image });
          if (result.saved) toast("图片已保存");
        })}>
          <Download size={15} />另存图片
        </button>
      </>}>
      <Warning value={op.error} />
      <div className="photo-preview"><img src={item.image} alt={item.name} /></div>
    </Dialog>
  );
  // The attachment label can differ from its actual filename. Electron checks the grant again.
  const canOpen = item.kind !== "folder" && path && /[^/]\.(txt|md|markdown|csv|tsv|json|log|pdf)$/i.test(path);
  const open = (method: "native.open" | "native.reveal") =>
    void op.run(async () => {
      await request(method, { path });
    });
  return (
    <Dialog
      title={item.name}
      size="wide"
      close={close}
      subtitle={ref ? (item.kind === "folder" ? "文件夹引用" : "文件引用") : Array.from(item.text).length.toLocaleString("zh-CN") + " 字"}
      footer={
        <>
          {path && (
            <>
              {canOpen && (
                <button className="button secondary" disabled={op.busy} onClick={() => open("native.open")}>
                  <ExternalLink size={15} />
                  打开文件
                </button>
              )}
              <button className="button secondary" disabled={op.busy} onClick={() => open("native.reveal")}>
                <FolderOpen size={15} />
                在访达中显示
              </button>
            </>
          )}
          <button
            className="button secondary"
            disabled={op.busy}
            onClick={() =>
              void op.run(async () => {
                await copyText(ref ? item.path! : item.text);
                toast("已复制");
              })
            }
          >
            <Clipboard size={15} />
            {ref ? "复制路径" : "复制"}
          </button>
          {save && (
            <button
              className="button primary"
              disabled={op.busy}
              onClick={() =>
                void op.run(async () => {
                  if (await saveText(item)) {
                    if (preview.current) close();
                    toast("文档已保存");
                  }
                })
              }
            >
              <Download size={15} />
              另存文档
            </button>
          )}
        </>
      }
    >
      <Warning value={op.error} />
      <div className="text-preview" ref={preview}>
        {!ref && path && <p className="micro chat-file-note">这里展示添加时的文字，原文件可能已有变化。</p>}
        {ref ? <pre>{item.path}</pre> : save && item.name.toLowerCase().endsWith(".md") ? (
          <RichText text={item.text} />
        ) : (
          <pre>{item.text}</pre>
        )}
      </div>
    </Dialog>
  );
}

function Execution({ reply }: { reply: Reply }) {
  const { target, metrics, actions, modelUsed } = reply;
  const active = reply.status === "running";
  const input = reply.inputTokens ?? (metrics?.inputKnown ? 0 : undefined);
  const requests = requestCount(metrics);
  const output = reply.outputTokens ?? (metrics?.outputKnown ? 0 : undefined);
  const selection = [
    target.model && modelUsed && target.model !== modelUsed && "所选型号 · " + target.model,
    target.effort && "思考 · " + effortLabel(target.effort),
    target.serviceTier && "快速模式 · " + target.serviceTier,
  ]
    .filter(Boolean)
    .join("　");
  if (!actions?.length && !selection && input == null && output == null && requests == null)
    return null;
  return (
    <details className="execution">
      <summary>
        <ChevronDown size={13} />
        {active ? <span className="ellipsis">{actions?.at(-1) || "正在生成"}</span> : "执行详情"}
      </summary>
      <div>
        {selection && <span>{selection}</span>}
        {actions?.map((a, i) => (
          <span key={i}>
            {i + 1}. {a}
          </span>
        ))}
        {(input != null || output != null) && (
          <span>
            输入 {input ?? "未知"} · 输出 {output ?? "未知"} tokens{metrics?.partial && "（部分统计）"}
          </span>
        )}
        {requests != null && <span>{metrics?.requestsPartial && "已知"}模型请求 {requests} 次</span>}
      </div>
    </details>
  );
}

function Invite({ turn }: { turn: Turn }) {
  const { show } = useShell();
  return (
    <button className="flat-action chat-invite" onClick={() => show({ type: "judge", turn })}>
      <Scale />
      {turn.judge ? "追加评审" : "邀请评审"}
    </button>
  );
}

function ReplyActions({
  chat,
  turn,
  reply,
  judge,
  canRetry,
  invite,
}: {
  chat: Chat;
  turn: Turn;
  reply: Reply;
  judge: boolean;
  canRetry: boolean;
  invite: boolean;
}) {
  const { show, toast, action, snap } = useShell();
  const op = useOperation();
  const [accepted, setAccepted] = useState(false);
  const [copied, setCopied] = useState(false);
  const { target, status } = reply;
  const missing = !connectionFor(snap, target).available;
  const removed = target.accountID && !accountFor(snap, target);
  const pending = status === "unsaved";
  const generated = Boolean(reply.text || reply.documents?.length);
  const transfer = { type: "transfer" as const, from: chat, turn, reply };

  async function copy() {
    try {
      await copyText(responseText(reply));
      setCopied(true);
      setTimeout(() => setCopied(false), 1600);
    } catch (e) {
      toast(reason(e));
    }
  }
  function retry() {
    if (accepted) return;
    if (!pending && judge) {
      show({ type: "judge", turn, reply });
      return;
    }
    void op.run(async () => {
      await action(pending ? "chat.savePending" : "chat.retry", { chatID: chat.id, replyID: reply.id });
      // Keep this button locked until a new reply or terminal status replaces it.
      setAccepted(true);
    });
  }
  return (
    <>
      <div className="message-actions">
        {generated && (
          <>
            <IconButton label={copied ? "已复制" : "复制回答"} onClick={copy}>
              {copied ? <Check /> : <Clipboard />}
            </IconButton>
            <IconButton
              label="另存回答"
              disabled={op.busy}
              onClick={() =>
                void op.run(async () => {
                  if (await saveText({ name: judge ? "评审.md" : "回答.md", text: responseText(reply) }))
                    toast("回答已保存");
                })
              }
            >
              <Download />
            </IconButton>
            <button className="flat-action" onClick={() => show(transfer)} title="将所选问答交给其他 AI">
              <ArrowRightLeft />
              接着做
            </button>
            <button className="flat-action" onClick={() => show({ ...transfer, targets: [target] })}>
              <GitFork />
              从这里分叉
            </button>
          </>
        )}
        {invite && <Invite turn={turn} />}
        {pending && (
          <button className="button subtle" disabled={op.busy || accepted} onClick={retry}>
            <Download size={14} />
            重新保存
          </button>
        )}
        {canRetry && (!missing || judge) && (
          <button
            className="flat-action chat-retry"
            title={judge ? "确认评审人和待评审的回答" : "仅重试这一份，使用原账号，只读执行"}
            disabled={op.busy || accepted}
            onClick={retry}
          >
            <RotateCcw />
            {judge ? (missing ? "换一位评审" : "重新评审") : "重试"}
          </button>
        )}
        {missing && !pending && status !== "done" && (
          <span className="micro">{removed ? "原账号已移除" : "原账号不可用"}</span>
        )}
        {!removed && (status === "failed" || (missing && status === "stopped")) && (
          <button
            className="flat-action"
            onClick={() =>
              show({ type: "settings", tab: "accounts", route: target.route, accountID: target.accountID })
            }
          >
            检查连接
          </button>
        )}
      </div>
      {canRetry && !judge && !missing && <SkillNotice answers={[target]} />}
      <Warning value={op.error} />
    </>
  );
}

function Message({
  chat,
  turn,
  reply,
  index,
  judge = false,
  retry,
  invite = false,
}: {
  chat: Chat;
  turn: Turn;
  reply: Reply;
  index: number;
  judge?: boolean;
  retry: boolean;
  invite?: boolean;
}) {
  const { snap } = useShell();
  const { target, status } = reply;
  const isActive = status === "running";
  const multi = turn.replies.length > 1 && !judge;
  const platform = platformFor(target);
  const engine = platformName(platform);
  const identity = billing(snap, target, true);
  const model = reply.modelUsed || (target.model ? "所选型号 · " + target.model : "");
  const modelHint = !reply.modelUsed && !isActive ? model + "，服务未返回实际型号" : model;
  const problem =
    reply.error ||
    (status === "stopped"
      ? "已停止"
      : status === "failed"
        ? "未完成"
        : status === "unsaved"
          ? "回复尚未保存"
          : "");
  return (
    <article
      className={"answer" + (multi ? " compare" : "") + (judge ? " judge" : "")}
      aria-label={judge ? "评审意见" : engine + " 的回答"}
    >
      <header className="answer-head">
        {multi && <span className="letter">{String.fromCharCode(65 + index)}</span>}
        {judge && (
          <span className="judge-tag">
            <Scale size={15} />
            评审{!!turn.extraJudges?.length && index + 1}
          </span>
        )}
        <Mark platform={platform} size={21} />
        <strong>{engine}</strong>
        {model && (
          <span className="model-meta" title={modelHint}>
            {model}
          </span>
        )}
        <span className="chat-billing" title={identity}>
          {identity}
        </span>
        {isActive && <Spinner />}
      </header>
      <Execution reply={reply} />
      {reply.text && <RichText text={reply.text} {...pictureScope(snap.workspace.projects, chat, turn)} />}
      {isActive && !reply.text && (
        <div className="waiting" aria-label="正在生成">
          <i />
          <i />
          <i />
        </div>
      )}
      {reply.documents?.map((doc, i) => (
        <FilePill key={i} item={doc} save />
      ))}
      {problem && (
        <div className={"reply-error" + (status === "stopped" ? " stopped" : "")}>
          <CircleAlert size={15} />
          <span>
            {problem}
            {!judge && turn.permission && turn.permission !== "readonly" && (status === "stopped" || status === "failed") && (
              <span className="write-reminder">已生效的改动不会自动撤销。继续前请检查工作区和工具记录。</span>
            )}
          </span>
        </div>
      )}
      {!isActive && (
        <ReplyActions
          key={status}
          chat={chat}
          turn={turn}
          reply={reply}
          judge={judge}
          invite={invite}
          canRetry={retry && (status === "stopped" || status === "failed")}
        />
      )}
    </article>
  );
}

function Round({ chat, turn, idle, last }: { chat: Chat; turn: Turn; idle: boolean; last: boolean }) {
  const { show, snap } = useShell();
  const ready = turn.replies.filter((r) => r.status === "done").length;
  const active = turn.replies.filter((r) => r.status === "running").length;
  const judges = turn.judge ? [turn.judge, ...(turn.extraJudges ?? [])] : [];
  const reviewed = judges.some((r) => r.status === "done");
  const limit = snap.workspace.preferences?.reviewLimit || 2;
  // The core replaces a lone failed review. That action lives on the failed reply.
  const canJudge = ready > 0 && idle && judges.length < limit && !(judges.length === 1 && !reviewed);
  const waiting = turn.requestedJudge && 1 + (turn.extraRequested?.length ?? 0);
  const inline = turn.replies.length === 1 && !waiting && !turn.judge;
  return (
    <section className="round">
      <div className="user-message">
        <time className="user-message-time">{formatTime(turn.at, true)}</time>
        {turn.context && (
          <button
            className="quote"
            onClick={() => show({ type: "text", item: { name: "交接资料", text: turn.context! } })}
          >
            <BookOpenText size={14} />
            查看交接资料
          </button>
        )}
        {!!turn.files?.length && (
          <div className="given-files">
            {turn.files.map((file, i) => (
              <FilePill key={i} item={file} />
            ))}
          </div>
        )}
        <div className="bubble">{turn.prompt}</div>
      </div>
      <div className={turn.replies.length > 1 ? "answers together" : "answers"}>
        {turn.replies.map((reply, i) => (
          <Message
            key={reply.id}
            chat={chat}
            turn={turn}
            reply={reply}
            index={i}
            retry={idle && last && !reviewed}
            invite={canJudge && inline}
          />
        ))}
      </div>
      {!inline && (
        <div className="review-strip">
          {turn.replies.length > 1 && (
            <span>
              {active
                ? "还有 " + active + " 位正在回答"
                : ready + " / " + turn.replies.length + " 份回答已完成"}
            </span>
          )}
          {waiting && <span>{active ? "已预邀 " + waiting + " 位评审" : "尚未评审"}</span>}
          {(waiting || turn.judge) && (
            <button
              className="flat-action"
              onClick={() =>
                show({
                  type: "text",
                  item: { name: "评审要求", text: turn.criteria || "未填写额外要求，按原问题核查回答。" },
                })
              }
            >
              <BookOpenText />
              查看评审要求
            </button>
          )}
          {canJudge && <Invite turn={turn} />}
        </div>
      )}
      {judges.map((reply, i) => (
        <Message key={reply.id} chat={chat} turn={turn} reply={reply} index={i} judge retry={idle} />
      ))}
    </section>
  );
}

function HistorySteps({ steps }: { steps?: string[] }) {
  if (!steps?.length) return null;
  return (
    <details className="execution history-steps">
      <summary><ChevronDown size={13} />思考与操作 · {steps.length} 项</summary>
      <div>{steps.map((step, index) => <span key={index}>{step}</span>)}</div>
    </details>
  );
}

// Imported messages are a read-only transcript. They have no local reply,
// timing, retry or review state and are never inserted into chat.turns.
export function HistoryMessages({ source, scope }: { source: NonNullable<Chat["origin"]>; scope?: PictureScope }) {
  if (!source.messages?.length) return <pre className="history-excerpt">{source.preview}</pre>;
  const platform = platformFor(source.target);
  const name = platformName(platform);
  const details = new Map(source.details?.map(detail => [detail.index, detail]));
  return (
    <div className="history-transcript" aria-label="原会话内容">
      {source.truncated && <p className="micro">仅展示最近部分</p>}
      {source.messages.map((message, i) => {
        const detail = details.get(i);
        const missing = detail?.missing ?? 0;
        const count = (detail?.pictures?.length ?? 0) + missing;
        // The text-only quotation retains image markers. Suppress them here
        // only when all of the markers match the supplied media count.
        const parts = count ? message.content.split("〔图片〕") : [];
        const body = parts.length === count + 1 ? parts.join("").replace(/^\n+|\n+$/g, "") : message.content;
        const media = count > 0 && (
          <div className="history-pictures">
            {detail?.pictures?.map((item, index) => <FilePill key={index} item={item} />)}
            {missing > 0 && <span className="micro">{missing} 张原图不可用，请在原应用查看</span>}
          </div>
        );
        const steps = <HistorySteps steps={detail?.steps} />;
        return message.role === "user" ? (
          <div key={i} className="user-message">
            {media}
            {body && <div className="bubble">{body}</div>}
            {steps}
          </div>
        ) : message.role === "assistant" ? (
          <article key={i} className="answer" aria-label={name + " 的历史回答"}>
            <header className="answer-head">
              <Mark platform={platform} size={21} />
              <strong>{name}</strong>
            </header>
            {steps}
            {body && <RichText text={body} {...scope} />}
            {media}
          </article>
        ) : null;
      })}
    </div>
  );
}

function ChatSource({ chat }: { chat: Chat }) {
  const { show, select, snap } = useShell();
  const source = chat.sourceID && snap.workspace.chats.find((c) => c.id === chat.sourceID);
  const archived = !!source && !activeLocation(snap.workspace.projects, source);
  const history = chat.origin ?? chat.reference;
  return (
    <>
      {source && (
        <button
          className="context-link"
          aria-label="查看来源对话"
          disabled={archived}
          onClick={() => select(source.projectID, source.id)}
        >
          <CornerUpLeft size={15} />
          来自 {source.title}
          {archived && "（已归档）"}
        </button>
      )}
      {history && (
        <>
          <section className="origin">
            <div className="row">
              <BookOpenText size={16} />
              <strong className="grow">
                {sources[history.target.route].name}
                {chat.origin ? " 原会话" : " 历史引用 · " + chat.reference?.title}
              </strong>
              {history.preview && (
                <button
                  className="text-button"
                  onClick={() => show({ type: "transfer", from: chat, context: history.preview })}
                >
                  引用到新对话
                </button>
              )}
            </div>
            <p>
              {chat.origin
                ? "追问会接着写入原应用。请先结束其他窗口的生成操作。"
                : "已与原会话分离。这里保留的历史摘录不会自动发给助手。"}
            </p>
            {!history.messages?.length && history.preview && (
              <details open={!chat.turns.length}>
                <summary>原文摘录（未记录发言人）</summary>
                <HistoryMessages source={history} />
              </details>
            )}
          </section>
          {!!history.messages?.length && (
            <HistoryMessages source={history} scope={pictureScope(snap.workspace.projects, chat)} />
          )}
        </>
      )}
    </>
  );
}

function ChatTasks({ chat }: { chat: Chat }) {
  const { show, snap } = useShell();
  const links = snap.workspace.cards.filter((c) => c.chatID === chat.id);
  const edit = (card?: Card) =>
    show({
      type: "card",
      card,
      projectID: chat.projectID,
      workspaceID: chat.workspaceID,
      chatID: chat.id,
      title: chat.title,
    });
  if (links.length > 1) {
    return (
      <Pop
        className="flat-action"
        align="end"
        label="查看关联任务"
        items={links.map((card) => ({ label: card.title, key: card.id, action: () => edit(card) }))}
      >
        <SquareKanban />
        关联任务 · {links.length}
      </Pop>
    );
  }
  return (
    <button className="flat-action" onClick={() => edit(links[0])}>
      <SquareKanban />
      {links.length ? "查看关联任务" : "加入看板"}
    </button>
  );
}

export function Conversation({ chat }: { chat: Chat }) {
  const scroller = useRef<HTMLDivElement>(null);
  const atBottom = useRef(true);
  const [showJump, setShowJump] = useState(false);
  const multi = chat.turns.some((turn) => turn.replies.length > 1);
  const idle = !chat.archived && !running(chat) && !unsaved(chat);
  const latestTurn = latest(chat);
  const jump = useCallback(() => {
    const el = scroller.current;
    if (el) {
      el.scrollTop = el.scrollHeight;
      atBottom.current = true;
      setShowJump(false);
    }
  }, []);
  useLayoutEffect(() => {
    if (atBottom.current) jump();
  }, [chat, jump]);
  useEffect(() => {
    window.addEventListener("fewpeers-bottom", jump);
    return () => window.removeEventListener("fewpeers-bottom", jump);
  }, [jump]);
  return (
    <div className={"conversation" + (multi ? " is-parallel" : "")}>
      <div
        className="chat-scroll"
        ref={scroller}
        onScroll={(e) => {
          const el = e.currentTarget;
          atBottom.current = el.scrollHeight - el.clientHeight - el.scrollTop < 64;
          setShowJump(!atBottom.current);
        }}
      >
        <div className="chat-body">
          <ChatSource chat={chat} />
          {chat.turns.map((t) => (
            <Round key={t.id} chat={chat} turn={t} idle={idle} last={t === latestTurn} />
          ))}
        </div>
      </div>
      <QuoteSelection scope={scroller} />
      <div className="chat-compose">
        {showJump && (
          <IconButton className="jump-bottom" label="回到最新回复" onClick={jump}>
            <ArrowDown />
          </IconButton>
        )}
        <div className="conversation-tools">
          <ChatTasks chat={chat} />
        </div>
        <Composer />
      </div>
    </div>
  );
}
