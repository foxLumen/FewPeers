import { useState } from "react";
import { Check, ChevronRight, RotateCcw } from "lucide-react";
import { accountSlot } from "./agent-links";
import { accountsFor, unfilteredAccountsFor } from "./catalog";
import { Avatar, Spinner, Warning, useOperation } from "./kit";
import {
  accountLabel, connectionFor, platformFor, platformName, platforms, sources,
  type Platform, type Target,
} from "./model";
import { Mark } from "./participants";
import { useShell } from "./shell";
import "./agent-settings.css";

const info: Record<Platform, string> = {
  fewpeers: "由 FewPeers 管理对话。API 直接连接服务商，订阅通过已登录的本机客户端使用。",
  codex: "使用 Codex 的 ChatGPT 登录，或选择已配置的兼容 API。继续原会话时沿用原登录。",
  antigravity: "使用 Antigravity 的 Google 登录，或单独选择 Gemini API。此连接只读。",
  cursor: "沿用 Cursor Agent 的登录和计费设置。使用前请核对原应用的额外用量设置。",
  grok: "沿用 Grok Build 的登录和额度。请在原应用检查订阅及额外用量设置。",
  pi: "模型、登录和 API 由 Pi 管理。FewPeers 读取 Pi 已配置的模型，可在「模型」选择要显示的型号。",
};
const programs = { codex: "codex", antigravity: "agy", grok: "grok", cursor: "cursor-agent", pi: "pi" };

type Props = {
  initial?: Target;
  onAccounts: () => void;
  onModels: (target: Target) => void;
};

export function AgentSettings({ initial, onAccounts, onModels }: Props) {
  const { snap } = useShell();
  const [platform, select] = useState<Platform>(initial ? platformFor(initial) : "fewpeers");
  return (
    <div className="agent-settings">
      <div className="agent-list" aria-label="选择 Agent">
        {platforms.map((key) => {
          const count = accountsFor(snap, key).filter(t => connectionFor(snap, t).available).length;
          return (
            <button key={key} type="button" aria-pressed={key === platform}
              aria-label={"配置 " + platformName(key)} onClick={() => select(key)}>
              <Mark platform={key} size={19} />
              <span>{platformName(key)}</span>
              <small>{key !== "fewpeers" && !snap.connections[key].available ? "未安装" :
                !count ? "未连接" : count + " 个连接"}</small>
            </button>
          );
        })}
      </div>
      <AgentConnections key={platform + JSON.stringify(snap.workspace.agentLinks?.[platform])}
        platform={platform} onAccounts={onAccounts} onModels={onModels} />
    </div>
  );
}

function AgentConnections({ platform, onAccounts, onModels }: Omit<Props,"initial"> & { platform: Platform }) {
  const { snap, action, toast } = useShell();
  const op = useOperation();
  const installed = platform === "fewpeers" || snap.connections[platform].available;
  const auto = snap.workspace.agentLinks?.[platform] === undefined;
  const all = unfilteredAccountsFor(snap, platform);
  const enabled = accountsFor(snap, platform).map(accountSlot);
  const [edited, setSlots] = useState<string[]>();
  const slots = edited ?? enabled;
  const changed = JSON.stringify(slots) !== JSON.stringify(enabled);
  const fallback = snap.workspace.default;
  const defaultSlot = fallback && platformFor(fallback) === platform ? accountSlot(fallback) : undefined;
  const clearsDefault = defaultSlot && !slots.includes(defaultSlot);
  function connectionName(t: Target) {
    const meta = sources[t.route];
    return (meta.api ? meta.name + " API" : meta.account) + (t.accountID ? " · " + accountLabel(snap, t) : "");
  }
  function save(reset = false) {
    void op.run(async () => {
      await action("agents.save", reset ? { platform, reset } : { platform, accounts: slots });
      toast(reset ? "已恢复自动连接。" : platformName(platform) + " 的连接已保存。");
    });
  }
  function moveFirst(slot: string) {
    setSlots([slot, ...slots.filter(id => id !== slot)]);
  }

  return (
    <section className="agent-connections" aria-label={platformName(platform) + " 的连接"}>
      <div className="row">
        <h3 className="grow">{platformName(platform)}</h3>
        <span className="micro">{platform === "fewpeers" ? "内置" :
          (installed ? "已检测到 " : "未检测到 ") + programs[platform]}</span>
      </div>
      <p className="help">{info[platform]}</p>
      <div className="fp-settings-line">
        <strong>可用账号</strong>
        <button type="button" className="text-button" onClick={onAccounts}>管理账号<ChevronRight size={13} /></button>
      </div>
      {!installed ? <p className="help">请安装对应的命令行工具并重新打开 FewPeers。</p> :
        !all.length ? <p className="help">还没有兼容的账号。先添加登录或 API 密钥。</p> :
        all.map(t => {
          const slot = accountSlot(t);
          const selected = slots.includes(slot);
          const meta = sources[t.route];
          const name = connectionName(t);
          const ready = connectionFor(snap,t).available;
          const detail = !ready ? (meta.api ? "需要补充密钥" : "未安装客户端") :
            meta.api ? "按量计费" : t.route === "pi" ? "可能产生 API 费用" :
            (t.accountID ? "已绑定身份" : "当前登录") + " · 经 " + meta.name;
          return (
            <div className="agent-option" key={slot}>
              <label className="grow">
                <input type="checkbox" aria-label={"使用 " + name} disabled={op.busy}
                  checked={selected} onChange={event =>
                    setSlots(event.target.checked ? [...slots,slot] : slots.filter(k => k !== slot))} />
                <Avatar route={t.route} size={19} />
                <span><strong>{name}</strong><small>{detail}</small></span>
              </label>
              {selected && slots.length > 1 && (ready || !auto || changed) && (slots[0] === slot ?
                <span className="agent-first"><Check size={12}/>首选</span> :
                <button type="button" className="text-button" disabled={op.busy}
                  aria-label={"优先使用 " + name} onClick={() => moveFirst(slot)}>设为首选</button>)}
              {selected && ready && (
                <button type="button" className="text-button" disabled={changed || op.busy}
                  aria-label={"配置 " + name + " 的模型"} onClick={() => onModels(t)}>模型<ChevronRight size={13}/></button>
              )}
            </div>
          );
        })}
      {installed && (!!all.length || !auto) && <>
        {fallback && defaultSlot && !clearsDefault && defaultSlot !== slots[0] &&
          <p className="micro">新对话优先使用「模型」中设置的默认连接“{connectionName(fallback)}”。</p>}
        <p className="micro">
          {clearsDefault ? "保存后会清除当前默认连接，原对话和草稿会保留。" :
            !slots.length ? "未选账号。保存后这个 Agent 将暂停使用。" :
            !changed && auto ? "自动使用兼容账号。保存选择后，新增账号需在这里勾选。" :
            "仅启用勾选的账号。已有对话保留原账号，新对话的默认连接在「模型」中设置。"}
        </p>
        <Warning value={op.error}/>
        <div className="actions">
          {!auto && <button type="button" className="flat-action" disabled={op.busy}
            onClick={() => save(true)}><RotateCcw size={13}/>自动使用兼容账号</button>}
          {changed && <button type="button" className="button secondary" onClick={() => setSlots(undefined)}>撤销</button>}
          <button type="button" className="button primary" disabled={op.busy || (!changed && !auto)}
            onClick={() => save()}>{op.busy && <Spinner/>}保存连接</button>
        </div>
      </>}
    </section>
  );
}
