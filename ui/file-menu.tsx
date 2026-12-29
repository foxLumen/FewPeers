import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { ChevronLeft, FileText, Folder, Paperclip, X } from "lucide-react";
import { createPortal } from "react-dom";
import { IconButton, Spinner } from "./kit";
import { locationFor, tail } from "./locations";
import { workspacePick } from "./media";
import type { Material } from "./model";
import { useShell } from "./shell";
import { request, reason } from "./transport";

type Entry = { name: string; path: string; directory: boolean };
type Result = { items: Entry[]; more: boolean };
type Props = {
  anchor: HTMLTextAreaElement;
  filter: string;
  close: () => void;
  attach: (pending: Promise<Material[]>) => void;
};
export function FileMenu({ anchor, filter, close, attach }: Props) {
  const { project, workspaceID = "", show, chat } = useShell();
  const folder = locationFor(project, workspaceID)?.folder;
  const roots = [folder ?? "", ...(project.related ?? []).filter((p) => p !== folder)];
  const [root, setRoot] = useState(1);
  const [path, setPath] = useState(".");
  const [prefixes, setPrefixes] = useState<string[]>([]);
  const [index, setIndex] = useState(0);
  const [result, setResult] = useState<Result & {key: string}>();
  const [error, setError] = useState("");
  const popup = useRef<HTMLDivElement>(null);
  const scanning = useRef(Promise.resolve());
  const params = { projectID: project.id, workspaceID, root, path };
  const picked = (file: Material) => workspacePick(file, { projectID: project.id, workspaceID, chatID: chat?.id, roots });
  const prefix = prefixes.at(-1) ?? "";
  const query = filter.startsWith(prefix) ? filter.slice(prefix.length) : filter;
  const key = JSON.stringify([project.id, workspaceID, roots, root, path, query]);
  const items = result?.key === key ? result.items : [];
  useEffect(() => {
    if (!folder) return;
    let active = true;
    setError("");
    setResult(undefined);
    const timer = window.setTimeout(() => {
      // One scan per open menu. Skip obsolete keywords when the directory is slow.
      scanning.current = scanning.current.then(async () => {
        if (!active) return;
        try {
          const response = await request<Result>("files.list", { ...params, query });
          if (active) setResult({ ...response, key });
        } catch (error) {
          if (active) setError(reason(error));
        }
      });
    }, query ? 120 : 0);
    return () => {
      active = false;
      clearTimeout(timer);
    };
  }, [key]);
  function enter(entry: Entry) {
    if (entry.directory) {
      setResult(undefined);
      setPrefixes([...prefixes, filter]);
      setPath(entry.path);
      setIndex(0);
      anchor.focus();
      return;
    }
    attach(request<Material>("files.reference", { ...params, path: entry.path }).then(picked));
  }
  useLayoutEffect(() => {
    const move = () => {
      const r = anchor.getBoundingClientRect();
      const box = popup.current;
      if (!box) return;
      box.style.left = Math.min(innerWidth - 365, Math.max(r.left, 8)) + "px";
      const above = r.top - 10 > innerHeight - r.bottom;
      box.style.top = above ? "auto" : r.bottom + 4 + "px";
      box.style.bottom = above ? innerHeight - r.top + 4 + "px" : "auto";
      box.style.maxHeight = Math.min(327, Math.max(115, (above ? r.top : innerHeight - r.bottom) - 16)) + "px";
    };
    move();
    const outside = (e: Event) => {
      if (e.target !== anchor && !popup.current?.contains(e.target as Node)) close();
    };
    const keys = (e: KeyboardEvent) => {
      if (e.isComposing || e.keyCode === 229) return;
      if (e.key === "Escape") {
        e.preventDefault();
        e.stopPropagation();
        close();
        anchor.focus();
        return;
      }
      if (e.target !== anchor || e.shiftKey || !["ArrowDown", "ArrowUp", "Enter"].includes(e.key)) return;
      e.preventDefault();
      e.stopPropagation();
      if (!items.length) return;
      if (e.key === "Enter") {
        if (!e.repeat) enter(items[index] ?? items[0]);
        return;
      }
      const next = (index + (e.key === "ArrowDown" ? 1 : -1) + items.length) % items.length;
      setIndex(next);
      popup.current?.querySelectorAll(".fm-row")[next]?.scrollIntoView({ block: "nearest" });
    };
    window.addEventListener("pointerdown", outside, true);
    window.addEventListener("focusin", outside, true);
    window.addEventListener("keydown", keys, true);
    window.addEventListener("resize", move);
    window.addEventListener("scroll", move, true);
    return () => {
      window.removeEventListener("pointerdown", outside, true);
      window.removeEventListener("focusin", outside, true);
      window.removeEventListener("keydown", keys, true);
      window.removeEventListener("resize", move);
      window.removeEventListener("scroll", move, true);
    };
  });
  useEffect(() => {
    setIndex(0);
  }, [filter]);
  return createPortal(
    <div className="file-menu" ref={popup} role="group" aria-label="引用工作区文件">
      <header>
        {path !== "." && (
          <IconButton
            label="上一级"
            onClick={() => {
              setResult(undefined);
              setPrefixes(prefixes.slice(0, -1));
              setIndex(0);
              setPath(path.includes("/") ? path.slice(0, path.lastIndexOf("/")) : ".");
              anchor.focus();
            }}
          >
            <ChevronLeft />
          </IconButton>
        )}
        {roots.length > 1 && path === "." ? (
          <select
            aria-label="引用目录"
            value={root}
            onChange={(e) => {
              setResult(undefined);
              setIndex(0);
              setRoot(Number(e.target.value));
              anchor.focus();
            }}
          >
            {roots.map((p, i) => (
              <option key={p} value={i + 1}>
                {i === 0 ? "当前目录" : "关联目录"} · {tail(p)}
              </option>
            ))}
          </select>
        ) : (
          <span className="ellipsis">{!folder ? "引用文件" : path === "." ? tail(folder) : path}</span>
        )}
        <span className="grow" />
        <IconButton
          label="关闭文件列表"
          onClick={() => {
            close();
            anchor.focus();
          }}
        >
          <X />
        </IconButton>
      </header>
      <div className="fm-list">
        {!folder ? (
          <button
            className="fm-row"
            onClick={() => {
              close();
              show({ type: "project", item: project });
            }}
          >
            <Folder />
            为项目选择文件夹
          </button>
        ) : error ? (
          <p>{error}</p>
        ) : result?.key !== key ? (
          <p>
            <Spinner />
          </p>
        ) : !items.length ? (
          <p>这里没有匹配的文件</p>
        ) : (
          items.map((item, i) => (
            <button
              className="fm-row"
              key={item.path}
              title={item.path}
              aria-current={index === i}
              onMouseMove={() => setIndex(i)}
              onClick={() => enter(item)}
            >
              {item.directory ? <Folder /> : <FileText />}
              <span className="ellipsis">{item.name}</span>
              {item.path.includes("/") && query && (
                <small className="ellipsis micro">{item.path.slice(0, item.path.lastIndexOf("/"))}</small>
              )}
            </button>
          ))
        )}
        {result?.more && <p>只显示部分结果，可缩小目录范围或直接选择。</p>}
      </div>
      {path !== "." && (
        <button className="fm-attach" onClick={() => attach(request<Material>("files.reference", params).then(picked))}>
          <Folder size={14} />添加此文件夹
        </button>
      )}
      <button className="fm-attach" onClick={() => attach(request<Material[]>("native.files", { folder }))}>
        <Paperclip size={14} />
        选择文件或文件夹…
      </button>
    </div>,
    document.body,
  );
}
