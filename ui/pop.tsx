import { useEffect, useLayoutEffect, useRef, useState, useId } from "react";
import type { ReactNode, KeyboardEvent } from "react";
import { Check, ChevronDown, Search } from "lucide-react";
import { createPortal } from "react-dom";
import "./pop.css";

export type Item = {
  label: string;
  key?: string;
  detail?: string;
  icon?: ReactNode;
  active?: boolean;
  disabled?: boolean;
  action: () => void;
  danger?: boolean;
  section?: string;
  keepOpen?: boolean;
  keywords?: string;
  title?: string;
};
type Props = {
  label: string;
  title?: string;
  items: Item[];
  className?: string;
  children: ReactNode;
  selector?: boolean;
  search?: boolean;
  disabled?: boolean;
  align?: "start" | "end";
  width?: number;
  noArrow?: boolean;
  onOpenChange?: (open: boolean) => void;
  block?: boolean;
  empty?: string;
};

// Anchor menus to the actual button. Keep menus inside a native dialog's
// focus ring when used in review and handoff editors, free of scroll clipping.
export function Pop({
  label,
  title,
  items,
  className = "",
  children,
  selector = false,
  search = false,
  disabled = false,
  align = "start",
  width = 226,
  noArrow = false,
  onOpenChange,
  block = false,
  empty = "没有匹配的选项",
}: Props) {
  const [open, setOpen] = useState(false);
  const [filter, setFilter] = useState("");
  const button = useRef<HTMLButtonElement>(null);
  const pane = useRef<HTMLDivElement>(null);
  const id = useId();
  const visible = items.filter((i) =>
    [i.label, i.detail, i.keywords].join(" ").toLocaleLowerCase().includes(filter.trim().toLocaleLowerCase()),
  );
  const expand = () => {
    onOpenChange?.(true);
    setOpen(true);
  };
  const close = () => {
    onOpenChange?.(false);
    setOpen(false);
    setFilter("");
  };
  const mount = button.current?.closest("dialog") ?? document.body;
  const move = () => {
    if (!button.current || !pane.current) return;
    const r = button.current.getBoundingClientRect();
    const box = pane.current;
    const usable = Math.min(width, window.innerWidth - 22);
    box.style.width = usable + "px";
    const below = window.innerHeight - r.bottom - 13,
      above = r.top - 13;
    const up = below < Math.min(345, box.scrollHeight + 6) && above > below;
    box.style.maxHeight = Math.max(110, Math.min(385, up ? above : below)) + "px";
    box.style.top =
      Math.max(
        8,
        Math.min(window.innerHeight - box.offsetHeight - 8, up ? r.top - 6 - box.offsetHeight : r.bottom + 6),
      ) + "px";
    box.style.left =
      Math.max(8, Math.min(window.innerWidth - usable - 8, align === "start" ? r.left : r.right - usable)) +
      "px";
  };
  useLayoutEffect(() => {
    if (!open) return;
    move();
    const node = pane.current;
    const focus =
      node?.querySelector<HTMLElement>('input,button[aria-selected="true"]:not(:disabled)') ??
      node?.querySelector<HTMLElement>("button:not(:disabled)");
    focus?.focus({ preventScroll: true });
    if (focus?.tagName === "BUTTON") focus.scrollIntoView({ block: "nearest" });
    const outside = (e: Event) => {
      if (!button.current?.contains(e.target as Node) && !pane.current?.contains(e.target as Node)) close();
    };
    const scroll = (e: Event) => {
      if (!pane.current?.contains(e.target as Node)) move();
    };
    const key = (e: globalThis.KeyboardEvent) => {
      if (e.key === "Escape" && !e.isComposing) {
        e.preventDefault();
        e.stopPropagation();
        close();
        button.current?.focus({ preventScroll: true });
      }
    };
    document.addEventListener("pointerdown", outside, true);
    document.addEventListener("focusin", outside);
    document.addEventListener("keydown", key, true);
    window.addEventListener("scroll", scroll, true);
    window.addEventListener("resize", move);
    return () => {
      document.removeEventListener("pointerdown", outside, true);
      document.removeEventListener("focusin", outside);
      document.removeEventListener("keydown", key, true);
      window.removeEventListener("scroll", scroll, true);
      window.removeEventListener("resize", move);
    };
  }, [open]);
  useLayoutEffect(() => {
    if (open) move();
  }, [open, visible.length]);
  useEffect(() => {
    if (disabled) close();
  }, [disabled]);
  function keys(e: KeyboardEvent) {
    if (e.nativeEvent.isComposing) return;
    const choices = Array.from(
      pane.current?.querySelectorAll<HTMLButtonElement>("button:not(:disabled)") ?? [],
    );
    const current = choices.indexOf(document.activeElement as HTMLButtonElement);
    // Enter in a menu search belongs to the menu, even when it has no
    // choices. Never let the enclosing review or handoff form submit.
    if (e.key === "Enter" && current < 0) {
      e.preventDefault();
      e.stopPropagation();
      if (!e.repeat) choices[0]?.click();
      return;
    }
    if (!choices.length) return;
    if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault();
      choices[
        current < 0
          ? e.key === "ArrowDown"
            ? 0
            : choices.length - 1
          : (current + (e.key === "ArrowDown" ? 1 : -1) + choices.length) % choices.length
      ].focus();
    }
  }
  return (
    <>
      <button
        ref={button}
        type="button"
        title={title ?? label}
        disabled={disabled}
        className={"fp-trigger " + className + (block ? " fp-block" : "")}
        aria-label={label}
        aria-expanded={open}
        aria-haspopup={selector ? "listbox" : true}
        aria-controls={open ? id : undefined}
        onClick={() => {
          if (open) close();
          else expand();
        }}
        onKeyDown={(e) => {
          if (e.key === "ArrowDown" && !open) {
            e.preventDefault();
            expand();
          }
        }}
      >
        {children}
        {!noArrow && <ChevronDown className="down-icon" size={13} />}
      </button>
      {open &&
        createPortal(
          <div className="fp-pop" id={id} ref={pane} onKeyDown={keys} onClick={(e) => e.stopPropagation()}>
            {search && (
              <label className="fp-search">
                <Search size={14} />
                <input
                  placeholder="搜索…"
                  autoComplete="off"
                  form={id + "-search"}
                  aria-label="搜索选项"
                  value={filter}
                  onChange={(e) => setFilter(e.target.value)}
                />
              </label>
            )}
            <div className="fp-scroll" role={selector ? "listbox" : undefined} aria-label={label}>
              {visible.map((item, i) => (
                <div key={item.key ?? item.label + "-" + i}>
                  {item.section && item.section !== visible[i - 1]?.section && (
                    <div className="fp-section">{item.section}</div>
                  )}
                  <button
                    type="button"
                    role={selector ? "option" : undefined}
                    aria-selected={selector ? !!item.active : undefined}
                    aria-label={item.label}
                    aria-description={item.detail}
                    title={item.title ?? item.detail ?? item.label}
                    disabled={item.disabled}
                    className={item.danger ? "danger-text" : ""}
                    onClick={() => {
                      if (!item.keepOpen) {
                        close();
                        button.current?.focus({ preventScroll: true });
                      }
                      item.action();
                    }}
                  >
                    {item.icon}
                    <span className="fp-option">
                      <span>{item.label}</span>
                      {item.detail && <small>{item.detail}</small>}
                    </span>
                    {item.active && <Check className="fp-check" size={15} />}
                  </button>
                </div>
              ))}
              {!visible.length && <p className="fp-empty">{empty}</p>}
            </div>
          </div>,
          mount,
        )}
    </>
  );
}
