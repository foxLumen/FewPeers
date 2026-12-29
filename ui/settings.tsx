import { useRef, useState } from "react";
import type { ReactNode } from "react";
import {
  Archive,
  BookOpenCheck,
  Box,
  Ellipsis,
  FolderOpen,
  Globe2,
  Monitor,
  Plus,
  Settings2,
  Trash2,
} from "lucide-react";
import { AgentSettings } from "./agent-settings";
import { AccountSettings, ModelSettings } from "./account-settings";
import { Blank, Dialog, FormActions, Spinner, Warning, useOperation } from "./kit";
import { Pop } from "./pop";
import { Switch, scopes } from "./participants";
import { briefPath, locationFor, tail } from "./locations";
import type { Extension, Preferences, Target } from "./model";
import { useShell, type Panel, type SettingTab } from "./shell";
import { request, reason } from "./transport";
import "./settings.css";

const tabs: { id: SettingTab; label: string }[] = [
  { id: "general", label: "常用" },
  { id: "accounts", label: "账号" },
  { id: "agents", label: "Agent" },
  { id: "models", label: "模型" },
  { id: "tools", label: "技能与工具" },
];
export function SettingsPage({ initial }: { initial: Extract<Panel, { type: "settings" }> }) {
  const [tab, go] = useState<SettingTab>(initial.tab ?? (initial.route ? "accounts" : "general"));
  const [target, setTarget] = useState<Target | undefined>(initial.target);
  const first = useRef(true);
  function select(next: SettingTab, model?: Target) {
    first.current = false;
    go(next);
    setTarget(model);
  }
  return (
    <div className="preferences-scroll">
      <div className="preferences">
        <header>
          <h1>设置</h1>
        </header>
        <nav aria-label="设置类别">
          {tabs.map((t) => (
            <button key={t.id} aria-pressed={tab === t.id} onClick={() => select(t.id)}>
              {t.label}
            </button>
          ))}
        </nav>
        <section key={tab}>
          {tab === "general" ? (
            <General />
          ) : tab === "accounts" ? (
            <AccountSettings
              initial={first.current ? initial.route : undefined}
              accountID={first.current ? initial.accountID : undefined}
              onModels={(t) => select("models", t)}
            />
          ) : tab === "agents" ? (
            <AgentSettings initial={target} onAccounts={() => select("accounts")} onModels={t => select("models", t)} />
          ) : tab === "models" ? (
            <ModelSettings initial={target} onAccounts={() => select("accounts")} onAgents={t => select("agents",t)} />
          ) : (
            <Extensions />
          )}
        </section>
      </div>
    </div>
  );
}
function Row({ label, detail, children }: { label: string; detail?: string; children: ReactNode }) {
  return (
    <div className="pref-row">
      <div className="grow">
        {label}
        {detail && <p>{detail}</p>}
      </div>
      {children}
    </div>
  );
}
function General() {
  const { snap, action, show, toast } = useShell();
  const op = useOperation();
  const pref = snap.workspace.preferences ?? {};
  const save = (v: Preferences) =>
    void op.run(async () => {
      await action("preferences.save", v);
    });
  function list(
    key: "answerLimit" | "reviewLimit" | "historyDays",
    label: string,
    values: number[],
    value: number,
  ) {
    return (
      <select
        aria-label={label}
        disabled={op.busy}
        value={pref[key] || value}
        onChange={(e) => save({ [key]: Number(e.target.value) })}
      >
        {values.map((n) => (
          <option value={n} key={n}>
            {key === "historyDays" ? "最近 " + n + " 天" : n + " 位"}
          </option>
        ))}
      </select>
    );
  }
  return (
    <div className="fp-general">
      <h3>对话与协作</h3>
      <Row label="回答人数上限" detail="新对话从一位开始，需要时再添加。">
        {list("answerLimit", "回答人数上限", [1, 2, 3, 4], 3)}
      </Row>
      <Row label="评审人数上限" detail="只邀请需要的评审者，单份回答也能评审。">
        {list("reviewLimit", "评审人数上限", [1, 2, 3, 4], 2)}
      </Row>
      <Row label="默认权限" detail="仅用于新对话。完全访问需在发送时单独确认。">
        <select
          disabled={op.busy}
          aria-label="默认权限"
          value={pref.permission || "smart"}
          onChange={(e) => save({ permission: e.target.value as Preferences["permission"] })}
        >
          {scopes
            .filter((s) => s.value !== "full")
            .map((s) => (
              <option value={s.value} key={s.value}>
                {s.name}
              </option>
            ))}
        </select>
      </Row>
      <h3>本机历史</h3>
      <Row label="显示其他应用的对话" detail="在侧栏显示当前工作区的近期对话。关闭后仍可在「找对话」中主动查找。">
        <Switch
          label="显示其他应用的对话"
          disabled={op.busy}
          value={!pref.discoveryDisabled}
          onChange={() => save({ discoveryDisabled: !pref.discoveryDisabled })}
        />
      </Row>
      {!pref.discoveryDisabled && <Row label="历史范围">{list("historyDays", "历史范围", [1, 3, 7], 3)}</Row>}
      <Row label="已归档" detail="恢复项目、工作区或对话。">
        <button className="text-button" onClick={() => show({ type: "archive" })}>
          <Archive size={15} />
          查看归档
        </button>
      </Row>
      <Row label="本地数据" detail="对话与附件保存在这台 Mac。">
        <button
          className="text-button"
          onClick={() => void request("native.openData").catch((e) => toast(reason(e)))}
        >
          <FolderOpen size={15} />
          在访达中打开
        </button>
      </Row>
      <Warning value={op.error} />
    </div>
  );
}
type Edit = { kind: Extension["kind"]; item?: Extension; remove?: boolean };
const kinds = { skill: "技能", stdio: "本机程序", http: "远程服务" };
function Extensions() {
  const { snap, project, workspaceID = "", action, toast } = useShell();
  const [edit, open] = useState<Edit>();
  const op = useOperation();
  const [checking, check] = useState("");
  const [report, setReport] = useState<Record<string, string>>({});
  const list = snap.workspace.extensions ?? [];
  function row(ext: Extension) {
    const p = snap.workspace.projects.find((p) => p.id === ext.projectID);
    const scope = !p
      ? "所有项目"
      : !ext.workspaceID
        ? p.name + " · 全部工作区"
        : p.name + " / " + (locationFor(p, ext.workspaceID)?.name ?? "已归档");
    const icon = ext.kind === "skill" ? <BookOpenCheck /> : ext.kind === "stdio" ? <Monitor /> : <Globe2 />;
    const dest = ext.path ? briefPath(ext.path) : ext.url;
    const local =
      !ext.projectID || (ext.projectID === project.id && (!ext.workspaceID || ext.workspaceID === workspaceID));
    function update(text: string) {
      setReport((old) => ({ ...old, [ext.id]: text }));
    }
    return (
      <div className="ext-block" key={ext.id}>
        <div className="pref-row">
          <div className="ext-icon">{icon}</div>
          <div className="grow">
            <strong>{ext.name}</strong>
            <p>
              {kinds[ext.kind]} · {scope}
              {snap.extensionKeys?.[ext.id] && " · 临时令牌"}
            </p>
            <p className="ellipsis" title={dest}>
              {dest}
            </p>
          </div>
          {ext.enabled && local && (
            <button
              className="text-button"
              disabled={op.busy}
              onClick={() =>
                void op.run(async () => {
                  check(ext.id);
                  update("");
                  try {
                    const result = await request<{ tools: string[] }>("extension.probe", {
                      id: ext.id,
                      projectID: project.id,
                      workspaceID,
                    });
                    update(
                      ext.kind === "skill"
                        ? "技能文件可用"
                        : result.tools?.length
                          ? "已连接 · " + result.tools.join("、")
                          : "已连接，未返回工具。",
                    );
                  } catch (e) {
                    update(reason(e));
                  } finally {
                    check("");
                  }
                })
              }
            >
              {checking === ext.id ? <Spinner /> : ext.kind === "skill" ? "检查技能" : "检查连接"}
            </button>
          )}
          <Switch
            label={"启用 " + ext.name}
            disabled={op.busy}
            value={ext.enabled}
            onChange={() =>
              void op.run(async () => {
                await action("extension.save", { ...ext, enabled: !ext.enabled });
                update("");
              })
            }
          />
          <Pop
            disabled={op.busy}
            label={"管理 " + ext.name}
            title="修改设置或移除"
            align="end"
            className="icon-button"
            noArrow
            width={164}
            items={[
              { label: "修改设置", icon: <Settings2 />, action: () => open({ kind: ext.kind, item: ext }) },
              {
                label: "移除",
                danger: true,
                icon: <Trash2 />,
                action: () => open({ kind: ext.kind, item: ext, remove: true }),
              },
            ]}
          >
            <Ellipsis />
          </Pop>
        </div>
        {report[ext.id] && <p className="ext-result">{report[ext.id]}</p>}
      </div>
    );
  }
  return (
    <div className="fp-general fp-extensions">
      <div className="ext-heading">
        <h3>技能</h3>
        <button className="button secondary" onClick={() => open({ kind: "skill" })}>
          <Plus size={15} />
          添加技能
        </button>
      </div>
      <p className="help">FewPeers 直连 API 时，会把当前范围内全部已启用技能的正文发给回答和评审模型。订阅、外部助手和独立生图不使用这些技能。</p>
      {list.filter((e) => e.kind === "skill").map(row)}
      <div className="ext-heading">
        <h3>工具服务</h3>
        <button className="button secondary" onClick={() => open({ kind: "http" })}>
          <Plus size={15} />
          添加工具
        </button>
      </div>
      <p className="help">
        连接本机或远程工具（MCP）。运行时，仅 FewPeers
        单人对话的「完全访问」可以申请使用，每次连接和调用都需确认。
      </p>
      {list.filter((e) => e.kind !== "skill").map(row)}
      <Warning value={op.error} />
      {!list.length && (
        <Blank icon={<Box />} title="尚未添加技能或工具">
          <p>这些设置只影响 FewPeers，其他平台使用各自的配置。</p>
        </Blank>
      )}
      {edit && (
        <ExtensionDialog
          edit={edit}
          close={() => open(undefined)}
          done={(message) => {
            open(undefined);
            toast(message);
            if (edit?.item) setReport((r) => ({ ...r, [edit.item!.id]: "" }));
          }}
        />
      )}
    </div>
  );
}
function ExtensionDialog({
  edit,
  close,
  done,
}: {
  edit: Edit;
  close: () => void;
  done: (message: string) => void;
}) {
  const { snap, project, workspaceID = "", action } = useShell();
  const op = useOperation();
  const { item, remove } = edit;
  const [kind, setKind] = useState(edit.kind);
  const [name, setName] = useState(item?.name ?? "");
  const [url, setURL] = useState(item?.url ?? "");
  const [path, setPath] = useState(item?.path ?? "");
  const [args, setArgs] = useState(item?.args?.join("\n") ?? "");
  const [key, setKey] = useState("");
  const [clear, forget] = useState(false);
  const outside =
    item?.projectID &&
    (item.projectID !== project.id || (item.workspaceID && item.workspaceID !== workspaceID));
  const [scope, change] = useState(
    outside
      ? "original"
      : item?.projectID
        ? item.workspaceID
          ? "space"
          : "project"
        : item
          ? "all"
          : workspaceID
            ? "space"
            : "project",
  );
  const skill = kind === "skill",
    remote = kind === "http";
  const lockClose = () => {
    if (!op.busy) close();
  };

  const title = remove
    ? "移除" + (skill ? "技能" : "工具")
    : item
      ? "修改设置"
      : skill
        ? "添加技能"
        : "添加工具";
  const [saved, remember] = useState<Extension>();
  async function save() {
    if (remove && item) {
      await action("extension.remove", { id: item.id });
      done("已移除，原文件不变。");
      return;
    }
    const point =
      outside && scope === "original"
        ? { projectID: item?.projectID, workspaceID: item?.workspaceID }
        : scope === "all"
          ? {}
          : { projectID: project.id, workspaceID: scope === "space" ? workspaceID : "" };
    const ext = await action<Extension>("extension.save", {
      ...point,
      id: saved?.id ?? item?.id,
      kind,
      name,
      enabled: item?.enabled ?? false,
      ...(remote
        ? { url: url.trim() }
        : { path, ...(!skill ? { args: args.split("\n").filter(Boolean) } : {}) }),
    });
    remember(ext);
    if (remote && (key || clear)) await action("extension.key", { id: ext.id, key: clear ? "" : key });
    setKey("");
    done(item ? "设置已保存" : "已添加。打开开关后才会生效。");
  }

  return (
    <Dialog title={title} close={lockClose}>
      <form className="form" onSubmit={op.submit(save)}>
        {remove ? (
          <p>从 FewPeers 移除「{item?.name}」并清除临时凭据。磁盘上的文件会保留。</p>
        ) : (
          <>
            {!skill && !item && (
              <div className="tool-types">
                {(["http", "stdio"] as const).map((k) => (
                  <button
                    key={k}
                    type="button"
                    disabled={!!saved}
                    aria-pressed={kind === k}
                    onClick={() => {
                      setKind(k);
                      setKey("");
                      op.setError("");
                    }}
                  >
                    {kinds[k]}
                  </button>
                ))}
              </div>
            )}
            <label>
              {skill ? "技能名称" : "工具名称"}
              <input
                data-focus
                value={name}
                onChange={(e) => setName(e.target.value)}
                maxLength={80}
                placeholder={skill ? "例如，周报整理" : "例如，团队资料库"}
              />
            </label>
            {remote ? (
              <>
                <label>
                  服务地址
                  <input
                    type="url"
                    disabled={!!item || !!saved}
                    placeholder="https://…"
                    value={url}
                    onChange={(e) => setURL(e.target.value)}
                  />
                </label>
                <label>
                  临时访问令牌（可选）
                  <input
                    type="password"
                    autoComplete="off"
                    disabled={clear}
                    value={key}
                    onChange={(e) => setKey(e.target.value)}
                    placeholder={item && snap.extensionKeys?.[item.id] ? "留空保留现有令牌" : "退出应用即清除"}
                  />
                </label>
                {item && snap.extensionKeys?.[item.id] && (
                  <label className="check">
                    <input type="checkbox" checked={clear} onChange={() => forget((v) => !v)} />
                    移除当前令牌
                  </label>
                )}
                <p className="micro">地址中不要填写密钥。仅为这个连接使用令牌，退出时清除。</p>
              </>
            ) : (
              <>
                <div className="field-row">
                  {skill ? "技能文件" : "本机程序"}
                  <button
                    type="button"
                    className="button secondary"
                    disabled={op.busy || !!item || !!saved}
                    onClick={() =>
                      void op.run(async () => {
                        const result = await request<{ path: string }>(
                          skill ? "native.chooseSkill" : "native.extension",
                        );
                        if (result.path) {
                          setPath(result.path);
                          if (!name.trim())
                            setName(
                              tail(skill ? result.path.slice(0, result.path.lastIndexOf("/")) : result.path),
                            );
                        }
                      })
                    }
                  >
                    <FolderOpen size={15} />
                    {skill ? "选择技能" : "选择程序"}
                  </button>
                </div>
                {path && <div className="path-value">{briefPath(path)}</div>}
                {!skill && (
                  <label>
                    启动参数（可选，每行一项）
                    <textarea
                      rows={3}
                      disabled={!!item || !!saved}
                      value={args}
                      onChange={(e) => setArgs(e.target.value)}
                    />
                  </label>
                )}
                <p className="help">
                  {skill
                    ? "启用后，匹配范围内的每次直连问答和评审都会附加 SKILL.md 正文。不会运行附带脚本。"
                    : "仅选择信任的程序。检查连接会启动程序，它可能访问文件和网络。请勿在参数中填密钥。"}
                </p>
              </>
            )}
            <label>
              使用范围
              <select value={scope} onChange={(e) => change(e.target.value)}>
                {outside && <option value="original">保持原有范围</option>}
                {workspaceID && (
                  <option value="space">仅当前工作区 · {locationFor(project, workspaceID)?.name}</option>
                )}
                <option value="project">当前项目 · {project.name}</option>
                <option value="all">所有项目</option>
              </select>
            </label>
          </>
        )}
        {saved && op.error && <p className="micro">配置已保存，令牌未更新。请检查后重试。</p>}
        <Warning value={op.error} />
        <FormActions
          submit={remove ? "确认移除" : item ? "保存更改" : "添加"}
          cancel={lockClose}
          busy={op.busy}
          danger={remove}
          disabled={!remove && (!name.trim() || !(remote ? url.trim() : path))}
        />
      </form>
    </Dialog>
  );
}
