import { useMemo, useState } from "react";
import type { FormEvent } from "react";
import { ArrowUpRight } from "lucide-react";
import type { Target } from "./model";
import { estimateRows, isModelPrice, maxRate, moneyRange, priceBookStorageKey, pricingKey, readPriceBook } from "./usage-estimates";
import type { Currency, ModelPrice, PriceBook } from "./usage-estimates";
import type { UsageAttempt, UsageRow } from "./usage-math";
import { request } from "./transport";
import { priceReferences } from "./usage-price-references";

export function loadPriceBook(): PriceBook {
  try {
    return readPriceBook(localStorage.getItem(priceBookStorageKey));
  } catch {
    return new Map();
  }
}

type Props = {
  attempts: UsageAttempt[];
  rows: UsageRow[];
  prices: PriceBook;
  onChange: (prices: PriceBook) => void;
  accountName: (target: Target) => string;
};

export function UsagePricing({ attempts, rows, prices, onChange, accountName }: Props) {
  const [open, setOpen] = useState(false);
  const [key, setKey] = useState("");
  const options = useMemo(() => {
    const choices = new Map<string, UsageAttempt>();
    for (const row of attempts) {
      const id = pricingKey(row);
      if (id) choices.set(id, row);
    }
    return choices;
  }, [attempts]);
  const { amounts, eligible, covered, complete } = estimateRows(rows, prices);
  const suggested = rows.find((row): row is UsageAttempt =>
    row.status !== "question" && pricingKey(row) !== undefined);
  const mixedOnly = !suggested && rows.some(row => row.status !== "question" && row.metrics.mixedModel);
  const choice = options.get(key) ?? suggested ?? options.values().next().value;
  const selected = choice && pricingKey(choice);
  function save(price?: ModelPrice) {
    if (!selected) return false;
    const next = new Map(prices);
    if (price) next.set(selected, price);
    else next.delete(selected);
    try {
      localStorage.setItem(priceBookStorageKey, JSON.stringify([...next]));
    } catch {
      return false;
    }
    onChange(next);
    return true;
  }
  return (
    <section className="usage-pricing" aria-label="Token 参考成本">
      <div className="usage-price-summary">
        <div>
          <h3>Token 参考成本</h3>
          {covered > 0 ? (
            <div className="usage-price-report">
              {[...amounts].map(([currency, range]) => <strong key={currency}>{moneyRange(range, currency)}</strong>)}
              <span>
                可估 {covered} / {eligible} 次
                {complete < covered && (complete === 0 ? " · 仅含已知部分" : " · 完整 " + complete + " 次，其余为小计")}
              </span>
            </div>
          ) : <span>{mixedOnly ? "本次用量涉及多种型号，无法按单一价格估算。" :
            eligible ? "暂无可估成本。缺少参考价时可设置单价。" : "当前筛选暂无可估用量"}</span>}
          {covered > 0 && <p className="usage-price-basis">按当前公开价重算可见记录，自定义单价优先。实际费用以账单为准。</p>}
        </div>
        {selected && <button className="text-button" aria-expanded={open} onClick={() => setOpen(!open)}>
          {open ? "收起单价" : "设置单价"}
        </button>}
      </div>
      {open && selected && choice && (
        <div className="usage-price-editor">
          <label className="usage-price-model">计价模型
            <select value={selected} onChange={event => setKey(event.target.value)}>
              {[...options].map(([id, row]) =>
                <option key={id} value={id}>{row.model} · {accountName(row.target)}{row.target.serviceTier && " · " + row.target.serviceTier}</option>)}
            </select>
          </label>
          <PriceForm key={selected} row={choice} saved={prices.get(selected)} onSave={save} />
        </div>
      )}
    </section>
  );
}

const priceFields = [
  ["input", "普通输入"], ["read", "缓存读取"], ["write", "缓存写入"], ["output", "输出"],
] as const;
type Draft = Record<(typeof priceFields)[number][0], string> & { currency: Currency };

function initialDraft(row: UsageAttempt, saved?: ModelPrice): Draft {
  return {
    currency: saved?.currency ?? (row.target.route === "glm" || row.target.route === "deepseek" ? "CNY" : "USD"),
    input: saved?.input.toString() ?? "",
    read: saved?.read?.toString() ?? "",
    write: saved?.write?.toString() ?? "",
    output: saved?.output.toString() ?? "",
  };
}

function PriceForm({ row, saved, onSave }: {
  row: UsageAttempt;
  saved?: ModelPrice;
  onSave: (price?: ModelPrice) => boolean;
}) {
  const [draft, setDraft] = useState(() => initialDraft(row, saved));
  const [reference, setReference] = useState("");
  const [notice, setNotice] = useState("");
  const [error, setError] = useState("");
  const { url, options } = priceReferences(row);
  function update(next: Draft, chosen = "") {
    setDraft(next);
    setReference(chosen);
    setNotice("");
    setError("");
  }
  function fillReference(label: string) {
    const chosen = options.find(option => option.label === label);
    if (chosen) update(initialDraft(row, chosen.price), chosen.label);
    else setReference("");
  }
  function save(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const price = {
      currency: draft.currency,
      input: draft.input === "" ? undefined : Number(draft.input),
      output: draft.output === "" ? undefined : Number(draft.output),
      read: draft.read === "" ? undefined : Number(draft.read),
      write: draft.write === "" ? undefined : Number(draft.write),
    };
    if (!isModelPrice(price)) {
      setError("请填写有效的普通输入和输出单价。");
      return;
    }
    if (onSave(price)) {
      setNotice("单价已保存");
      setError("");
    } else {
      setError("无法保存单价。");
    }
  }
  function clear() {
    if (onSave()) {
      update(initialDraft(row));
      setNotice(options.length ? "已恢复公开参考价" : "单价已清除");
    } else {
      setError("无法清除单价。");
    }
  }
  return (
    <form className="usage-price-form" onSubmit={save}>
      <p>每百万 Token 单价。缓存项留空时使用普通输入价。</p>
      {options.length > 1 && (
        <label className="usage-price-reference">官方参考档位
          <select value={reference} title="单价核对日期 2026-12-29" onChange={event => fillReference(event.target.value)}>
            <option value="" disabled>选择后填入可编辑单价</option>
            {options.map(option => <option key={option.label} value={option.label}>{option.label}</option>)}
          </select>
        </label>
      )}
      <div className="usage-price-fields">
        <label>币种
          <select value={draft.currency} onChange={event => update({ ...draft, currency: event.target.value as Currency })}>
            <option value="USD">美元 USD</option>
            <option value="CNY">人民币 CNY</option>
          </select>
        </label>
        {priceFields.map(([key, label]) => (
          <label key={key}>{label}
            <input type="number" min="0" max={maxRate} step="any" value={draft[key]}
              required={key === "input" || key === "output"}
              placeholder={key === "read" || key === "write" ? "同输入价" : undefined}
              onChange={event => update({ ...draft, [key]: event.target.value })} />
          </label>
        ))}
      </div>
      <div className="usage-price-actions">
        <button className="button secondary" type="submit">保存单价</button>
        {saved && <button className="text-button" type="button" onClick={clear}>清除单价</button>}
        <span className="grow" />
        {options.length === 1 && (
          <button className="text-button" type="button" title="单价核对日期 2026-12-29"
            onClick={() => fillReference(options[0].label)}>填入{options[0].label}</button>
        )}
        {url && (
          <button type="button" className="text-button"
            onClick={() => void request("native.link", { url }).catch(() => setError("无法打开定价页。"))}>
            官方定价<ArrowUpRight size={13} />
          </button>
        )}
      </div>
      {notice && <small role="status">{notice}</small>}
      {error && <small className="danger-text" role="alert">{error}</small>}
    </form>
  );
}
