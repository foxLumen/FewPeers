import { useEffect, useRef, useState } from "react";
import type { FormEvent, ReactNode, ButtonHTMLAttributes } from "react";
import { LoaderCircle, X } from "lucide-react";
import type { Material, Route } from "./model";
import { request, reason } from "./transport";

export function IconButton({
  label,
  className = "",
  ...props
}: ButtonHTMLAttributes<HTMLButtonElement> & { label: string }) {
  return (
    <button type="button" aria-label={label} title={label} className={"icon-button " + className} {...props} />
  );
}

export function Logo({ size = 32 }: { size?: number }) {
  return (
    <svg width={size} height={size} viewBox="0 0 42 42" fill="none" aria-hidden="true">
      <path
        d="M19 10C19 6.7 21.7 4 25 4h7c4.4 0 8 3.6 8 8v10.7c0 2.8-2.9 4.1-5 2.5l-3-2.2h-7a6 6 0 0 1-6-6z"
        fill="#ED9664"
      />
      <path
        d="M3 19C3 12.9 7.9 8 14 8h7c6.1 0 11 4.9 11 11v3.5c0 6.1-4.9 11-11 11h-7.6L8 37.2c-2.1 1.5-5-.1-5-2.7z"
        fill="#166958"
        stroke="var(--logo-stroke, white)"
        strokeWidth="2.4"
      />
      <path d="M12.8 18.8v3.1m8-3.1v3.1" stroke="#FEFCF1" strokeWidth="3.2" strokeLinecap="round" />
    </svg>
  );
}

export function Friends() {
  return (
    <svg className="friends" viewBox="0 0 148 90" role="img" aria-label="FewPeers">
      <g transform="rotate(9 97 45)">
        <path
          d="M75 17q21-6 40 2c13 5 17 20 11 33l-1 2 3 13a3 3 0 0 1-4.4 3.3l-13.2-7.1c-11.3 3.7-22.9 2.6-33-1.1C57 55 55 23 75 17"
          fill="#F6AD77"
        />
        <path
          d="M95 35q2.6-4 5.5.1m10.5.7q3-3.8 5.6.5"
          fill="none"
          stroke="#73381E"
          strokeWidth="2.8"
          strokeLinecap="round"
        />
        <path d="M103 42q3 4.6 6.3.7" stroke="#73381E" strokeWidth="2.1" fill="none" strokeLinecap="round" />
      </g>
      <g transform="rotate(-7 54 49)">
        <path
          d="M24 58C15 31 35 19 58 20c22.6.9 37 13 34 31-2.7 16-18 23-38 22l-8-.6L29 80c-2.6 1.1-5.4-.9-4.8-3.8l2.9-12.5z"
          stroke="var(--paper)"
          strokeWidth="7"
          strokeLinejoin="round"
          fill="#217864"
        />
        <path
          d="M24 58C15 31 35 19 58 20c22.6.9 37 13 34 31-2.7 16-18 23-38 22l-8-.6L29 80c-2.6 1.1-5.4-.9-4.8-3.8l2.9-12.5z"
          fill="#217864"
        />
        <path d="M51 42v4m20-4v4" stroke="#FFF9E8" strokeWidth="4.6" strokeLinecap="round" />
        <path d="M57 51q4.2 5.7 8.4 0" fill="none" stroke="#FFF9E8" strokeWidth="2.6" strokeLinecap="round" />
        <path d="M43 51h3m30 .5h3" stroke="#9BCEAE" strokeWidth="3.2" strokeLinecap="round" />
      </g>
      <path d="M25 13l4 6m-14 1 6 4m35-16 1 5" stroke="#438C79" strokeWidth="3" strokeLinecap="round" />
      <path
        d="m133 6 1.8 5.2a3 3 0 0 0 2 2L142 15l-5.2 1.8a3 3 0 0 0-2 2L133 24l-1.8-5.2a3 3 0 0 0-2-2L124 15l5.2-1.8a3 3 0 0 0 2-2z"
        fill="#E8B646"
      />
      <circle cx="11" cy="62" r="2.3" fill="#E8B646" />
    </svg>
  );
}

const initials: Record<Route, [string, string, string]> = {
  codex: ["C", "#263433", "#F3F5F5"],
  antigravity: ["A", "#e8ecff", "#5365bc"],
  grok: ["G", "#303236", "#fff"],
  cursor: ["C", "#e6e9eb", "#333b3a"],
  pi: ["π", "#e2e8eb", "#374a59"],
  gemini: ["✦", "#e7edff", "#456edb"],
  glm: ["智", "#e9eaff", "#565ac0"],
  deepseek: ["D", "#deeaff", "#155cc8"],
};
export function Avatar({ route, size = 24 }: { route: Route; size?: number }) {
  const [label, bg, fg] = initials[route];
  return (
    <span
      aria-hidden="true"
      className={"avatar " + route}
      style={{ width: size, height: size, backgroundColor: bg, color: fg, fontSize: size * 0.52 }}
    >
      {route === "codex" ? (
        <svg width="72%" height="72%" viewBox="0 0 24 24" fill="none">
          <path
            d="m5 7 5 5-5 5m8-1h6"
            stroke="currentColor"
            strokeWidth="2.7"
            strokeLinecap="round"
            strokeLinejoin="round"
          />
        </svg>
      ) : route === "antigravity" ? (
        <svg width="80%" height="80%" viewBox="0 0 24 24" fill="none">
          <path
            d="M4 18Q7 17 10.5 7Q12 3 13.5 7Q17 17 20 18"
            stroke="currentColor"
            strokeWidth="3.4"
            strokeLinecap="round"
          />
          <path d="M4 18Q6 17.2 8 13" stroke="#F48262" strokeWidth="3.4" strokeLinecap="round" />
        </svg>
      ) : (
        label
      )}
    </span>
  );
}
export function Dialog({
  title,
  close,
  children,
  size = "",
  subtitle,
  footer,
}: {
  title: string;
  close: () => void;
  children: ReactNode;
  size?: string;
  subtitle?: ReactNode;
  footer?: ReactNode;
}) {
  const ref = useRef<HTMLDialogElement>(null);
  useEffect(() => {
    const el = ref.current!;
    el.showModal();
    const input = el.querySelector<HTMLInputElement>("[data-focus]");
    if (input) input.focus({ preventScroll: true });
    return () => el.close();
  }, []);
  return (
    <dialog
      aria-label={title}
      className={"dialog " + size}
      ref={ref}
      onCancel={(e) => {
        e.preventDefault();
        close();
      }}
      onMouseDown={(e) => {
        if (e.target === ref.current) close();
      }}
    >
      <div className="dialog-layout">
        <header className="dialog-head">
          <div>
            <h2>{title}</h2>
            {subtitle && <div className="sub">{subtitle}</div>}
          </div>
          <IconButton label="关闭" onClick={close}>
            <X />
          </IconButton>
        </header>
        <div className="dialog-body">{children}</div>
        {footer && <footer className="dialog-foot">{footer}</footer>}
      </div>
    </dialog>
  );
}
export function Blank({ icon, title, children }: { icon: ReactNode; title: string; children?: ReactNode }) {
  return (
    <div className="blank">
      <div className="blank-icon">{icon}</div>
      <strong>{title}</strong>
      {children}
    </div>
  );
}
export function Spinner() {
  return <LoaderCircle className="spin" size={16} />;
}
export function Warning({ value }: { value?: string }) {
  return value ? (
    <p role="alert" className="warning">
      {value}
    </p>
  ) : null;
}

export function useOperation() {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const lock = useRef(false);
  async function run(work: () => Promise<void>) {
    if (lock.current) return;
    lock.current = true;
    setBusy(true);
    setError("");
    try {
      await work();
    } catch (e) {
      setError(reason(e));
    } finally {
      lock.current = false;
      setBusy(false);
    }
  }
  return {
    busy,
    error,
    setError,
    run,
    submit: (work: () => Promise<void>) => (e: FormEvent) => {
      e.preventDefault();
      void run(work);
    },
  };
}
export function FormActions({
  cancel,
  cancelLabel = "取消",
  submit,
  busy,
  disabled,
  danger = false,
}: {
  cancel: () => void;
  cancelLabel?: string;
  submit: string;
  busy: boolean;
  disabled?: boolean;
  danger?: boolean;
}) {
  return (
    <div className="actions">
      <button type="button" className="button secondary" onClick={cancel}>
        {cancelLabel}
      </button>
      <button type="submit" className={"button " + (danger ? "danger" : "primary")} disabled={busy || disabled}>
        {busy && <Spinner />}
        {submit}
      </button>
    </div>
  );
}
export async function copyText(value: string) {
  await request("native.copy", { text: value });
}
export async function saveText(item: Material) {
  return (await request<{ saved: boolean }>("native.save", item)).saved;
}
