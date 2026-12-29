import type { Live } from "./model";

type Envelope = { id: string; method: string; params: unknown };
type Response = { id?: string; event?: Live; result?: unknown; error?: string };
type Waiting = { success: (data: unknown) => void; fail: (error: Error) => void; timeout?: number };
declare global {
  interface Window {
    fewpeers?: {
      postMessage: (packet: Envelope) => void;
      receive: (callback: (packet: Response) => void) => void;
      drop: (files: File[]) => Promise<{ files?: import("./model").Material[]; error?: string }>;
    };
    webkit?: { messageHandlers?: { fewpeers?: { postMessage: (packet: Envelope) => void } } };
    fewpeersReceive: (packet: Response) => void;
  }
}
// The host can restore credentials before React mounts the workspace.
let pendingNotice = "";
let noticeReceiver: ((message: string) => void) | undefined;
export function onNotice(callback: (message: string) => void) {
  noticeReceiver = callback;
  if (pendingNotice) {
    callback(pendingNotice);
    pendingNotice = "";
  }
  return () => {
    if (noticeReceiver === callback) noticeReceiver = undefined;
  };
}
const pending = new Map<string, Waiting>();
const listeners = new Set<(event: Live) => void>();
// A WebKit process can reload while the original native request is still pending.
const viewID = Array.from(crypto.getRandomValues(new Uint32Array(3)), (part) => part.toString(36)).join("-");
let serial = 0;
let stopped = "";
export function listen(listener: (event: Live) => void) {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}
window.fewpeersReceive = (packet) => {
  if (packet.event) {
    if (packet.event.kind === "error") {
      const message = packet.event.error || "未能保存本次操作";
      if (noticeReceiver) noticeReceiver(message);
      else pendingNotice = message;
    }
    if (packet.event.kind === "fatal") {
      stopped = packet.event.error || "本地引擎已关闭，请重新打开应用";
      for (const waiter of pending.values()) {
        clearTimeout(waiter.timeout);
        waiter.fail(new Error(stopped));
      }
      pending.clear();
    }
    for (const listener of listeners) listener(packet.event);
    return;
  }
  if (!packet.id) return;
  const item = pending.get(packet.id);
  if (!item) return;
  pending.delete(packet.id);
  clearTimeout(item.timeout);
  if (packet.error) item.fail(new Error(packet.error));
  else item.success(packet.result);
};
window.fewpeers?.receive(window.fewpeersReceive);
export async function request<T = { ok: boolean }>(method: string, params: unknown = {}): Promise<T> {
  const pipe = window.fewpeers ?? window.webkit?.messageHandlers?.fewpeers;
  if (!pipe) throw new Error("请在 FewPeers 桌面应用里打开工作台。");
  if (stopped) throw new Error(stopped);
  const id = "view-" + viewID + "-" + ++serial;
  return new Promise((resolve, reject) => {
    // Electron owns operation deadlines. A native account prompt or file
    // picker may be open indefinitely. Expiring only the renderer promise
    // would unlock the composer before the host can acknowledge the action.
    const timeout = window.fewpeers
      ? undefined
      : window.setTimeout(
          () => {
            pending.delete(id);
            reject(new Error("等待时间较长，请检查原应用。没有自动重发。"));
          },
          method.startsWith("native.") ? 600000 : 55000,
        );
    pending.set(id, { success: (value) => resolve(value as T), fail: reject, timeout });
    try {
      pipe.postMessage({ id, method, params });
    } catch {
      clearTimeout(timeout);
      pending.delete(id);
      reject(new Error("未能连接到本地引擎"));
    }
  });
}
export function reason(error: unknown) {
  return error instanceof Error ? error.message : "操作未完成，请稍后重试";
}
