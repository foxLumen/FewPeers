import { useEffect, useState, type RefObject } from "react";
import { createPortal } from "react-dom";
import { Quote } from "lucide-react";
import { useShell } from "./shell";

type Scope = RefObject<HTMLElement | null>;
type Excerpt = { text: string; left: number; top: number };

function readSelection(root: HTMLElement | null, floating = false): Excerpt | undefined {
  const selection = window.getSelection();
  if (!root || !selection || selection.isCollapsed || selection.rangeCount !== 1) return;
  const range = selection.getRangeAt(0);
  const common = range.commonAncestorContainer;
  const element = common instanceof Element ? common : common.parentElement;
  // Do not capture buttons, credentials, draft text, or adjacent messages
  // when the user drags past the edge of a reply.
  const message = element?.closest(".bubble, .markdown, .history-excerpt");
  if (!message || !root.contains(message)) return;
  const text = selection.toString();
  if (!text.trim()) return;
  // Late image layout and programmatic scrolling can fire scroll while
  // the selection remains visible. Follow a visible line, never a stale one.
  const bounds = root.getBoundingClientRect();
  const anchor = floating
    ? Array.from(range.getClientRects()).find(r =>
        r.bottom > Math.max(0, bounds.top) && r.top < Math.min(innerHeight, bounds.bottom) &&
        r.right > Math.max(0, bounds.left) && r.left < Math.min(innerWidth, bounds.right))
    : range.getBoundingClientRect();
  if (!anchor) return;
  return {
    text,
    left: Math.max(8, Math.min(innerWidth - 88, anchor.left + anchor.width / 2 - 36)),
    top: anchor.top > 44 ? anchor.top - 40 : Math.min(innerHeight - 40, Math.max(8, anchor.bottom + 6)),
  };
}

export function useMessageSelection(scope: Scope, floating = false) {
  const [excerpt, setExcerpt] = useState<Excerpt>();
  useEffect(() => {
    const refresh = () => setExcerpt(readSelection(scope.current, floating));
    const root = scope.current;
    document.addEventListener("selectionchange", refresh);
    if (floating) {
      window.addEventListener("resize", refresh);
      root?.addEventListener("scroll", refresh);
    }
    return () => {
      document.removeEventListener("selectionchange", refresh);
      window.removeEventListener("resize", refresh);
      root?.removeEventListener("scroll", refresh);
    };
  }, [scope, floating]);
  return excerpt;
}

export function QuoteSelection({ scope }: { scope: Scope }) {
  const { draft, setDraft, toast } = useShell();
  const excerpt = useMessageSelection(scope, true);
  useEffect(() => {
    if (!excerpt) return;
    const clear = () => window.getSelection()?.removeAllRanges();
    const dismiss = (event: KeyboardEvent) => {
      if (event.key === "Escape") clear();
    };
    document.addEventListener("keydown", dismiss);
    return () => document.removeEventListener("keydown", dismiss);
  }, [excerpt]);
  if (!excerpt || draft.submitting) return null;

  function addQuote(text: string) {
    if (readSelection(scope.current, true)?.text !== text) return;
    const files = draft.files;
    if (files.length >= 6) return toast("一次最多添加 6 份资料，请先移除一份。");
    const size = Array.from(text).length;
    if (size > 80000 || files.reduce((total, f) => total + Array.from(f.text ?? "").length, size) > 140000)
      return toast("引用内容过长，请缩短选段或移除其他资料。");
    const sample = Array.from(text.replace(/[\\/:\s\u0000-\u001f\u007f-\u009f]+/g, " ").trim());
    const label = sample.slice(0, 18).join("") + (sample.length > 18 ? "…" : "");
    const name = label ? "引用 · " + label : "引用选段";
    setDraft({ files: [...files, { name, text }] });
    window.getSelection()?.removeAllRanges();
    scope.current
      ?.closest(".conversation")
      ?.querySelector<HTMLTextAreaElement>(".question-input")
      ?.focus({ preventScroll: true });
  }

  return createPortal(
    <button
      type="button"
      className="selection-quote"
      style={{ top: excerpt.top, left: excerpt.left }}
      aria-label="引用选中文字"
      title="引用到输入框"
      onMouseDown={(event) => event.preventDefault()}
      onClick={() => addQuote(excerpt.text)}
    >
      <Quote size={14} />
      引用
    </button>,
    document.body,
  );
}
