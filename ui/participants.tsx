import { useMemo, useEffect, useRef, useLayoutEffect } from "react";
import {
  Check,
  Eye,
  Zap,
  RefreshCw,
  Settings2,
  ShieldCheck,
  ShieldAlert,
  FilePenLine,
  UserPlus,
  X,
} from "lucide-react";
import { Avatar, Logo, IconButton, Spinner } from "./kit";
import {
  accountsFor,
  pickerSelection,
  listedModel,
  invalidateCatalog,
  rememberDisplayedChoice,
  cachedCatalog,
  checkModelMedia,
  chooseModel,
  defaultChoice,
  modelNames,
  useCatalog,
  useOtherCatalogs,
  warmCatalogs,
  pendingCatalog,
  resolveRule,
  withModel,
} from "./catalog";
import {
  accountLabel,
  connectionFor,
  platformName,
  platformFor,
  platforms,
  sameAccount,
  sources,
  targetFor,
  type Material,
  type ModelInfo,
  type Permission,
  type Platform,
  type Target,
  type Snapshot,
} from "./model";
import { useShell } from "./shell";
import { accountSlot, linkedAccounts } from "./agent-links";
import { Pop, type Item } from "./pop";
import "./participants.css";

const effortNames: Record<string, string> = {
  none: "关闭",
  off: "关闭",
  enabled: "开启",
  minimal: "最低",
  low: "低",
  medium: "中",
  high: "高",
  xhigh: "很高",
  max: "最高",
  ultra: "超高",
  auto: "自动",
  default: "默认",
};
export function effortLabel(code?: string) {
  return code ? (effortNames[code] ?? code) : "默认";
}
export function Mark({ platform, size = 18 }: { platform: Platform; size?: number }) {
  return platform === "fewpeers" ? <Logo size={size + 2} /> : <Avatar route={platform} size={size} />;
}
export function billing(snap: Snapshot, t: Target, long = false) {
  const source = sources[t.route];
  const namedLogin = t.loginID && snap.workspace.accounts?.some(a =>
    a.target.route === t.route && a.target.accountID === t.loginID);
  const label = t.accountID || namedLogin || (long && t.loginID) ? accountLabel(snap, t) : "";
  if (source.api) return [source.name, label, "API"].filter(Boolean).join(" · ");
  if (t.executor === "fewpeers") return [source.name + " 订阅", label].filter(Boolean).join(" · ");
  if (t.route === "pi") return "按 Pi 设置";
  const slot = t.route === "cursor" || t.route === "grok" ? "原账号" : "订阅";
  return [label || (long ? source.account : ""), label || !long ? slot : ""].filter(Boolean).join(" · ");
}
function modelSource(snap: Snapshot, target: Target) {
  const source = target.route === "codex" ? "ChatGPT 订阅"
    : target.route === "antigravity" ? "Google 订阅" : sources[target.route].name + " API";
  return target.accountID ? source + " · " + accountLabel(snap, target) : source;
}

export const scopes: { value: Permission; name: string; explain: string }[] = [
  { value: "readonly", name: "只读", explain: "查阅资料、生成草稿，不写文件。" },
  { value: "ask", name: "工作区读写 · 逐次询问", explain: "写入前每次都询问。" },
  { value: "smart", name: "工作区读写 · 智能判断", explain: "可新建普通文档，覆盖或其他改动前询问。" },
  { value: "auto", name: "工作区读写 · 无需询问", explain: "仅可在工作区和关联目录直接写入。" },
  { value: "full", name: "完全访问", explain: "仅本次，可申请访问工作区外的文件和工具。" },
];
export function PermissionPick({
  value,
  change,
  limit,
}: {
  value: Permission;
  change: (v: Permission) => void;
  limit?: string;
}) {
  const selected = scopes.find((i) => i.value === (limit ? "readonly" : value)) ?? scopes[0];
  const Icon =
    selected.value === "readonly"
      ? Eye
      : selected.value === "full"
        ? ShieldAlert
        : selected.value === "smart"
          ? ShieldCheck
          : FilePenLine;
  if (limit)
    return (
      <span className="permission-pick limited" title={limit}>
        <Icon size={14} />
        只读
      </span>
    );
  return (
    <Pop
      label="对话权限"
      className={"permission-pick " + selected.value}
      title={selected.explain}
      width={306}
      selector
      items={scopes.map((s) => ({
        label: s.name,
        detail: s.explain,
        active: s === selected,
        action: () => change(s.value),
        danger: s.value === "full",
      }))}
    >
      <Icon size={14} />
      <span>{selected.name}</span>
    </Pop>
  );
}
export function readOnlyReason(targets: Target[], origin = false) {
  if (targets.length > 1) return "独立回答互不影响，所有回答者只能阅读。";
  if (origin) return "续接原客户端时只读。";
  if (targets[0].route === "antigravity") return "通过 Antigravity 登录使用订阅时仅允许只读。";
  const platform = platformFor(targets[0]);
  return platform === "fewpeers" || platform === "codex"
    ? undefined
    : platformName(platform) + " 当前只开放只读操作。";
}

// The displayed selection belongs to one editor. Refreshing the provider's
// catalogue on submit may invalidate it but must never select a new default.
export function useDisplayedModels(pin?: (target: Target, loginID: string) => void) {
  const { snap, project, workspaceID = "" } = useShell();
  const visible = useRef(new WeakMap<Target, Target>()).current;
  async function resolve(target: Target, locked = false, files: Material[] = []) {
    if (!linkedAccounts(snap, platformFor(target), [target]).length)
      throw Error("当前 Agent 未关联这个账号，请先调整设置。");
    // An original external thread is bound by its native session. It may
    // predate explicit model choices or store a provider-local short name.
    if (locked && !sources[target.route].api && target.executor !== "fewpeers") {
      const catalog = cachedCatalog(project.id, workspaceID, target);
      if (catalog && !catalog.fromCache) checkModelMedia(listedModel(catalog.models, target), files);
      return target;
    }
    const choice = visible.get(target);
    if (!choice) {
      // Never submit the first unseen default, even if a lookup started by the
      // editor finishes successfully after the click. A new click confirms it.
      const pending = pendingCatalog(project.id, workspaceID, target);
      if (pending) {
        const catalog = await pending;
        if (catalog.billingNotice && !catalog.confirmBilling) throw Error(catalog.billingNotice);
        if (!target.model || listedModel(catalog.models, target))
          throw Error("模型列表已更新，请核对型号后再发送。");
      }
      if (target.model) throw Error("所选型号当前不可用，请刷新模型列表后再发送。");
      throw Error("还没有可用的模型，请等列表加载完成或刷新后再发送。");
    }
    return withModel(snap, choice, project.id, workspaceID, files);
  }
  return { visible, resolve, pin };
}
export type DisplayedModels = ReturnType<typeof useDisplayedModels>;

type MemberProps = {
  selection: DisplayedModels;
  locked?: boolean;
  value: Target;
  choose: (t: Target) => void;
  remove?: () => void;
  index: number;
  kind?: "回答" | "评审" | "接手";
  numbered?: boolean;
  native?: boolean;
};
export function Participant({
  selection,
  locked = false,
  value: t,
  choose,
  remove,
  index,
  kind = "回答",
  numbered = false,
  native = false,
}: MemberProps) {
  const { snap, project, workspaceID = "", show, catalogEpoch } = useShell();
  const platform = platformFor(t);
  const role = kind === "评审" ? "评审" : "";
  const ordinal = role + (index + 1);
  const listed = accountsFor(snap, platform);
  const linked = linkedAccounts(snap, platform, [t]).length > 0;
  const configured = linked && connectionFor(snap, t).available;
  const { catalog, error, waiting, loading, reload } = useCatalog(
    project.id, workspaceID, t, !native && configured, catalogEpoch,
  );
  const others = !native && platform === "fewpeers"
    ? listed.filter(account => !sameAccount(account, t) && connectionFor(snap, account).available) : [];
  const extra = useOtherCatalogs(project.id, workspaceID, others, catalogEpoch);
  const combined = others.length > 0;
  const names = useMemo(() => modelNames(catalog?.models ?? [], t.route), [catalog?.models, t.route]);
  const warm = kind === "回答" && index === 0 && !native;
  useEffect(() => {
    if (warm) return warmCatalogs(snap, project.id, workspaceID, t);
  }, [warm, project.id, workspaceID, catalogEpoch, t.route, t.accountID, t.executor]);
  const rule = resolveRule(snap, t, project.id, workspaceID);
  const legacy = locked && !t.model;
  const { models, model, target: modelTarget } = useMemo(
    () => pickerSelection(t, catalog, rule, locked), [t, catalog?.models, catalog?.loginID, rule, locked],
  );
  const effort = modelTarget.effort;
  // A draft or transfer must retain the first verified login through
  // remounts and account changes. Only empty pickers follow the live slot.
  useLayoutEffect(() => {
    if (!locked && !native && !t.accountID && !t.loginID && catalog?.loginID)
      selection.pin?.(t, catalog.loginID);
  }, [selection.pin, t, catalog?.loginID, locked, native]);
  useLayoutEffect(() => {
    if (!model || native || legacy) return;
    const visible = selection.visible;
    visible.set(t, modelTarget);
    if (!locked) rememberDisplayedChoice(project.id, workspaceID, t, modelTarget);
    return () => {
      if (visible.get(t) === modelTarget) visible.delete(t);
    };
  }, [selection.visible, project.id, workspaceID, t, modelTarget, model, native, legacy, locked]);
  const label =
    (model && names.get(model.id)) || t.model || (native || legacy ? "原会话型号" : waiting ? "获取模型…" : "选择模型");
  const configure = (target: Target) =>
    show({ type: "settings", route: target.route, accountID: target.accountID, tab: "accounts" });
  function selectAccount(target: Target) {
    const next = defaultChoice(snap, target, project.id, workspaceID);
    choose(sameAccount(t, target) && platformFor(target) === platform ? { ...next, loginID: modelTarget.loginID } : next);
  }
  function setPlatform(p: Platform) {
    const accounts = accountsFor(snap, p);
    if (p === platform && accounts.some(a => sameAccount(a, t)) && configured) return;
    const linked = snap.workspace.agentLinks?.[p];
    const usable = accounts.filter(a => connectionFor(snap, a).available);
    const saved = snap.workspace.default;
    // Preserve an explicit platform default, then the configured account
    // order. Never implicitly route a native agent to an API key.
    const preferred = saved && platformFor(saved) === p && accounts.some(a => sameAccount(a, saved))
      ? saved : undefined;
    const next = preferred ?? (linked && usable[0]) ??
      (p === "fewpeers" ? usable.find(a => a.executor === "fewpeers") ?? usable[0] : usable.find(a => !a.executor));
    if (next) {
      selectAccount(next);
      return;
    }
    if (p === "fewpeers" || linked) {
      const target: Target = p === "fewpeers"
        ? { route: "codex", executor: "fewpeers", model: "" } : targetFor(snap, p);
      show({ type: "settings", tab: "agents", target });
    } else configure(targetFor(snap, p));
  }
  const accountRows: Item[] = listed.map((a) => ({
    label: billing(snap, a, true),
    icon: <Avatar route={a.route} size={18} />,
    detail: !connectionFor(snap, a).available
      ? "需要连接"
      : sources[a.route].api
        ? "通过 API 按量计费"
        : a.executor === "fewpeers"
          ? "通过 " + sources[a.route].name + " 使用" + (a.accountID ? "已绑定的订阅" : "本机当前订阅")
          : a.accountID ? "已绑定身份" : "本机当前登录",
    active: sameAccount(a, t),
    action: () => selectAccount(a),
  }));
  if (t.loginID && linked && configured) {
    accountRows.push({
      label: "改用本机当前登录",
      detail: locked ? "核对后如账号不同，将另开对话" : "保留草稿，重新核对接收账号",
      icon: <RefreshCw size={15} />,
      action: () => {
        invalidateCatalog(project.id, t.route, "");
        choose({ ...t, loginID: undefined });
      },
    });
  }
  const message =
    error ||
    (!catalog?.confirmBilling && catalog?.billingNotice) ||
    (!linked ? "当前 Agent 未关联这个账号，请重新选择或调整设置。" :
      !configured ? "请先连接账号" : catalog && !model && !legacy ? "未找到所选型号，请重新选择。" : "");
  const pickList: Item[] = [];
  function appendModels(target: Target, options: ModelInfo[], labels: Map<string, string>) {
    const source = combined ? modelSource(snap, target) : "";
    for (const option of options) {
      const media = option.imageOutput ? "生成图片" : option.imageInput === false ? "仅文字" : "";
      pickList.push({
        label: labels.get(option.id) || option.id,
        key: accountSlot(target) + "|" + option.id,
        keywords: [option.id, sources[target.route].name].join(" "),
        title: source ? option.id + " · " + source : option.id,
        detail: [source, media].filter(Boolean).join(" · ") || undefined,
        active: sameAccount(t, target) && option.id === model?.id,
        action: () => choose(chooseModel(target, option)),
      });
    }
  }
  appendModels(modelTarget, models, names);
  for (const row of extra.rows) {
    const target = row.target;
    const { models: options, target: recipient } = pickerSelection(
      target, row.catalog, resolveRule(snap, target, project.id, workspaceID),
    );
    if (options.length) appendModels(recipient, options, modelNames(options, target.route));
    if (row.error || !options.length) {
      pickList.push({
        label: modelSource(snap, target),
        detail: row.error || (row.catalog ? "没有可见模型" : "获取模型…"),
        disabled: true,
        action: () => {},
      });
    }
  }
  if (!native)
    pickList.push(
      {
        label: "刷新列表", section: "模型", icon: <RefreshCw size={15} />,
        action: () => { if (configured) reload(); extra.reload(); },
        keepOpen: combined, disabled: loading || extra.loading,
      },
      {
        label: "管理可见模型",
        icon: <Settings2 size={15} />,
        action: () => show({ type: "settings", tab: "models", target: t }),
      },
    );
  return (
    <div className="member-block">
      <div className="participant" data-member={kind}>
        {numbered && (
          <span className={"member-index" + (kind === "评审" ? " judging" : "")}>
            {kind === "回答" ? String.fromCharCode(65 + index) : kind + (index + 1)}
          </span>
        )}
        <Pop
          selector
          className="platform-pick"
          label={"选择" + kind + "平台 " + (index + 1)}
          width={198}
          items={platforms.map((p) => ({
            label: platformName(p),
            active: p === platform,
            icon: <Mark platform={p} />,
            action: () => setPlatform(p),
          }))}
        >
          <Mark platform={platform} />
          <span>{platformName(platform)}</span>
        </Pop>
        <Pop
          selector
          className={"model-pick" + (t.route === "pi" ? " with-provider" : "")}
          label={"选择模型 " + ordinal}
          title={model?.id || label}
          width={combined ? 336 : t.route === "pi" ? 318 : 268}
          search={combined || models.length > 6}
          onOpenChange={combined ? extra.setOpen : undefined}
          items={pickList}
          disabled={native || (waiting && !combined)}
        >
          {(waiting || loading) && <Spinner />}
          <span className="ellipsis">{label}</span>
        </Pop>
        {!!model?.efforts?.length && (
          <Pop
            selector
            width={157}
            label={"思考程度 " + ordinal}
            title="思考程度"
            className="effort-pick"
            items={model.efforts.map((v) => ({
              label: effortLabel(v),
              active: v === effort,
              action: () => choose({ ...modelTarget, model: model.id, effort: v }),
            }))}
          >
            思考 · {effortLabel(effort)}
          </Pop>
        )}
        {model?.fastTier && (
          <button
            type="button"
            className="fast-pick"
            aria-label={"快速模式 " + ordinal}
            title="快速模式，可能消耗更多额度"
            aria-pressed={!!modelTarget.serviceTier}
            onClick={() =>
              choose({ ...modelTarget, model: model.id, effort, serviceTier: modelTarget.serviceTier ? undefined : model.fastTier })
            }
          >
            <Zap size={13} fill={modelTarget.serviceTier ? "currentColor" : "none"} />
            Fast
          </button>
        )}
        <span className="grow" />
        <Pop
          selector
          align="end"
          width={246}
          className={"billing-pick" + (sources[t.route].api ? " by-api" : "")}
          label={"选择账号 " + ordinal}
          title={billing(snap, t, true) + " · " + (t.executor === "fewpeers"
            ? "FewPeers 通过本机 " + sources[t.route].name + " 使用此订阅" : sources[t.route].note)}
          items={[
            ...accountRows,
            { label: "管理账号", section: "账号", icon: <UserPlus size={15} />, action: () => configure(t) },
          ]}
        >
          <span className="ellipsis">{billing(snap, t)}</span>
        </Pop>
        {remove && (
          <IconButton label={"移除" + kind + "者 " + (index + 1)} className="drop-member" onClick={remove}>
            <X />
          </IconButton>
        )}
      </div>
      {!message && catalog?.confirmBilling && !native && (
        <div className="member-note">
          <span>{catalog.billingNotice}</span>
          <button type="button" onClick={() => configure(t)}>查看账号</button>
        </div>
      )}
      {message && !native && (
        <div className="member-alert">
          <span>{message}</span>
          {configured && (
            <button type="button" onClick={reload}>
              重试
            </button>
          )}
          <button type="button" onClick={() => linked ? configure(t) : show({ type: "settings", tab: "agents", target: t })}>
            {linked ? "检查账号" : "配置 Agent"}
          </button>
        </div>
      )}
    </div>
  );
}
export function Switch({
  value,
  onChange,
  label,
  disabled,
}: {
  value: boolean;
  onChange: () => void;
  label: string;
  disabled?: boolean;
}) {
  return (
    <button
      type="button"
      className="fp-switch"
      role="switch"
      disabled={disabled}
      aria-checked={value}
      aria-label={label}
      title={label}
      onClick={onChange}
    >
      <span>{value && <Check size={10} />}</span>
    </button>
  );
}
