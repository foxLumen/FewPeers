import { contextBridge, ipcRenderer, webUtils } from "electron";

// No generic invoke, filesystem primitive, IPC event or dropped path is
// exposed to the DOM. Only OS File objects are accepted for drag and drop.
contextBridge.exposeInMainWorld("fewpeers", {
  postMessage: (packet: unknown) => ipcRenderer.send("fp:call", packet),
  receive: (fn: (packet: unknown) => void) => {
    ipcRenderer.on("fp:response", (_event, packet) => fn(packet));
    ipcRenderer.send("fp:ready");
  },
  drop: (files: File[]) =>
    ipcRenderer.invoke(
      "fp:drop",
      files.map((f) => webUtils.getPathForFile(f)),
    ),
});
ipcRenderer.on("fp:menu", (_event, detail: string) =>
  window.dispatchEvent(new CustomEvent("fewpeers-command", { detail })),
);
