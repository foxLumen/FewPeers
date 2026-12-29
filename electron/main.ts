import {
  app,
  BrowserWindow,
  Menu,
  protocol,
  ipcMain,
  session,
  shell,
  dialog,
  type IpcMainEvent,
  type IpcMainInvokeEvent,
} from "electron";
import { join, dirname } from "node:path";
import { readFile } from "node:fs/promises";
import { CorePipe } from "./core";
import { Native } from "./native";
import {
  allowedAsset,
  entry,
  isObject,
  isPacket,
  trustedPage,
  validKeyChange,
  UserIssue,
  type Json,
  type Packet,
} from "./policy";

app.setName("FewPeers");
app.setPath("userData", join(app.getPath("appData"), "FewPeers", "Shell"));
app.commandLine.appendSwitch("disable-background-networking");
protocol.registerSchemesAsPrivileged([{ scheme: "fewpeers", privileges: { standard: true, secure: true } }]);
let win: BrowserWindow | undefined, core: CorePipe | undefined;
let stopping = false,
  closed = false;
let ready = false;
let generation = 0;
const pendingCalls = new Set<string>();
const early: Json[] = [];
const dir = app.isPackaged ? dirname(process.execPath) : join(__dirname, "..");
const native = new Native(dir);
function deliver(packet: Json) {
  if (!ready || !win || win.isDestroyed()) {
    if (isObject(packet.event) && (packet.event.kind === "fatal" || packet.event.kind === "error"))
      early.push(packet);
    return;
  }
  win.webContents.send("fp:response", packet);
}
function trusted(ev: IpcMainEvent | IpcMainInvokeEvent) {
  return (
    win &&
    !win.isDestroyed() &&
    ev.sender === win.webContents &&
    ev.senderFrame === win.webContents.mainFrame &&
    trustedPage(ev.senderFrame.url)
  );
}
function friendly(error: unknown) {
  return error instanceof UserIssue ? error.message : "操作没有完成，请检查所选内容和访问权限。";
}
function alert(message: string) {
  deliver({ event: { kind: "error", error: message } });
}
async function restore() {
  if (!app.isPackaged) return;
  const { items, partial } = await native.system.call({ method: "load" });
  if (Array.isArray(items))
    for (const item of items) {
      if (stopping) return;
      if (validKeyChange(item)) await core?.call("key.set", item);
    }
  if (partial) throw new UserIssue("部分密钥无法读取，请在设置中检查账号。");
}
async function handle(
  window: BrowserWindow,
  engine: CorePipe,
  { method, params }: Packet,
  current: () => boolean,
) {
  if (!current()) throw new UserIssue("窗口已关闭，操作已取消。");
  if (method === "native.saveImage") {
    const result = await engine.call("pictures.validate", params);
    if (!current() || stopping || !isObject(result) || result.ok !== true) throw new UserIssue("图片无法保存。");
  }
  if (method.startsWith("native.")) return native.dispatch(window, method, params);
  if (method === "key.set") {
    if (!validKeyChange(params)) throw new UserIssue("请检查账号和密钥。");
    if (app.isPackaged) await native.system.call({ method: "key", change: params });
    else if (params.remembered) throw new UserIssue("开发窗口不保存密钥。");
  }
  if (["project.save", "workspace.save"].includes(method) && !native.grants.canSaveProject(params))
    throw new UserIssue("请通过系统面板选择工作目录。");
  if (
    ["extension.save", "extension.probe"].includes(method) &&
    params.path &&
    !native.grants.extensions.has(String(params.path))
  )
    throw new UserIssue("请用选择按钮指定本机工具或技能。");
  if (method === "extension.probe") {
    const status = await engine.call("snapshot", {});
    const saved =
      isObject(status) && isObject(status.workspace) && Array.isArray(status.workspace.extensions)
        ? status.workspace.extensions.find((e) => e.id === params.id)
        : null;
    if (!saved?.enabled) throw new UserIssue("请先启用这项技能或工具。");
    delete params.confirmed;
    if (saved.kind !== "skill") {
      const local = saved.kind === "stdio";
      const detail = local
        ? [
            saved.name,
            saved.path,
            JSON.stringify(saved.args ?? []),
            "启动本机程序可能修改文件或访问网络。请只检查信任的程序。",
          ].join("\n")
        : [saved.name, saved.url, "服务会收到连接请求和你为它提供的访问令牌。"].join("\n");
      const { response } = await dialog.showMessageBox(window, {
        type: "warning",
        message: local ? "启动这个程序并检查工具？" : "连接远程工具？",
        detail,
        buttons: ["取消", "检查连接"],
        defaultId: 0,
        cancelId: 0,
      });
      if (response !== 1) throw new UserIssue("已取消连接。");
      params.confirmed = true;
    }
  }
  if (method === "chat.send") {
    if (params.permission === "full") {
      const { response } = await dialog.showMessageBox(window, {
        type: "warning",
        message: "仅为这次任务打开完全访问？",
        detail: "助手可能读写工作区外的文件。请确认输入内容和工具值得信任。",
        buttons: ["取消", "允许本次"],
        defaultId: 0,
        cancelId: 0,
      });
      if (response !== 1) throw new UserIssue("已取消，问题没有发送。");
      params.fullConfirmed = true;
    } else delete params.fullConfirmed;
    if (Array.isArray(params.files))
      for (const file of params.files) {
        if (file?.stamp) {
          // isPacket refuses source from the renderer. Only the host can
          // distinguish an OS grant from the selected workspace root.
          const source = await native.grants.verifyAttachment(file, params.expectedLocation);
          delete file.grant;
          if (source) file.source = source;
        } else if (file?.path) await native.grants.resolve(file.path, "attach");
      }
  }
  if (stopping || (!current() && method !== "key.set")) throw new UserIssue("窗口已关闭，操作已取消。");
  const acceptFile = method === "files.reference" ? native.grants.workspaceAttachmentReceiver(params) : undefined;
  const result = await engine.call(method, params);
  if (method === "files.read") native.grants.noteReference(result);
  acceptFile?.(result);
  if (method === "snapshot" && isObject(result) && isObject(result.workspace))
    native.grants.restore(result.workspace);
  return result;
}

function menu() {
  const send = (name: string) => () => win?.webContents.send("fp:menu", name);
  Menu.setApplicationMenu(
    Menu.buildFromTemplate([
      {
        label: "FewPeers",
        submenu: [
          { label: "关于 FewPeers", role: "about" },
          {
            label: "开源许可",
            click: () => {
              void shell.openPath(join(__dirname, "ui", "NOTICES.txt"));
            },
          },
          { type: "separator" },
          { label: "设置…", accelerator: "CmdOrCtrl+,", click: send("settings") },
          { type: "separator" },
          { label: "隐藏 FewPeers", role: "hide" },
          { label: "退出 FewPeers", role: "quit" },
        ],
      },
      {
        label: "文件",
        submenu: [
          { label: "新对话", accelerator: "CmdOrCtrl+N", click: send("new") },
          { label: "搜索对话", accelerator: "CmdOrCtrl+K", click: send("search") },
          { type: "separator" },
          { label: "关闭窗口", role: "close" },
        ],
      },
      {
        label: "编辑",
        submenu: [
          { label: "撤销", role: "undo" },
          { label: "重做", role: "redo" },
          { type: "separator" },
          { label: "剪切", role: "cut" },
          { label: "复制", role: "copy" },
          { label: "粘贴", role: "paste" },
          { label: "全选", role: "selectAll" },
        ],
      },
      {
        label: "窗口",
        submenu: [
          { label: "最小化", role: "minimize" },
          { label: "缩放", role: "zoom" },
          { label: "切换全屏", role: "togglefullscreen" },
        ],
      },
    ]),
  );
}
async function launch() {
  const base = app.isPackaged ? join(__dirname, "ui") : join(__dirname, "..", "ui");
  protocol.handle("fewpeers", async (request) => {
    const name = allowedAsset(request.url);
    if (request.method !== "GET" || !name) return new Response(null, { status: 404 });
    const type = name === "index.html" ? "text/html" : name === "app.js" ? "text/javascript" : "text/css";
    return new Response(new Uint8Array(await readFile(join(base, name))), {
      headers: {
        "Content-Type": type + "; charset=UTF-8",
        "Cache-Control": "no-store",
        "X-Content-Type-Options": "nosniff",
      },
    });
  });
  session.defaultSession.setPermissionRequestHandler((_w, _permission, callback) => callback(false));
  session.defaultSession.setPermissionCheckHandler(() => false);
  session.defaultSession.on("will-download", (event) => event.preventDefault());
  const window = (win = new BrowserWindow({
    title: "FewPeers",
    width: 1240,
    height: 818,
    minWidth: 900,
    minHeight: 620,
    show: false,
    backgroundColor: "#fcfcfa",
    titleBarStyle: "hiddenInset",
    trafficLightPosition: { x: 18, y: 20 },
    webPreferences: {
      preload: join(__dirname, "preload.cjs"),
      sandbox: true,
      contextIsolation: true,
      nodeIntegration: false,
      devTools: !app.isPackaged,
      webSecurity: true,
      webviewTag: false,
      spellcheck: false,
      disableDialogs: true,
    },
  }));
  window.webContents.on("will-navigate", (ev) => ev.preventDefault());
  window.webContents.setWindowOpenHandler(() => ({ action: "deny" }));
  window.webContents.on("will-attach-webview", (ev) => ev.preventDefault());
  window.webContents.on("render-process-gone", () => {
    if (!stopping) {
      generation++;
      ready = false;
      window.webContents.reload();
    }
  });
  window.on("closed", () => {
    win = undefined;
    app.quit();
  });
  menu();
  const engine = (core = new CorePipe(dir, (event) => deliver({ event })));
  const restoring = restore().catch(() => alert("有已记住的密钥无法读取，请在设置中检查账号。"));
  ipcMain.on("fp:ready", (event) => {
    if (!trusted(event)) return;
    ready = true;
    for (const packet of early.splice(0)) deliver(packet);
  });
  ipcMain.handle("fp:drop", async (event, paths) => {
    if (stopping || !trusted(event)) return { error: "不支持此操作。" };
    try {
      return { files: await native.read(paths) };
    } catch (error) {
      return { error: friendly(error) };
    }
  });
  ipcMain.on("fp:call", async (event, packet) => {
    if (stopping || !trusted(event)) return;
    if (!isPacket(packet)) {
      if (typeof packet?.id === "string") deliver({ id: packet.id, error: "不支持这项操作或内容过长。" });
      return;
    }
    if (pendingCalls.has(packet.id)) return;
    pendingCalls.add(packet.id);
    const origin = generation;
    const current = () => !stopping && origin === generation && !!trusted(event);
    try {
      await restoring;
      const result = await handle(window, engine, packet, current);
      if (current()) deliver({ id: packet.id, result });
    } catch (error) {
      if (current()) deliver({ id: packet.id, error: friendly(error) });
    } finally {
      pendingCalls.delete(packet.id);
    }
  });
  window.once("ready-to-show", () => window.show());
  await window.loadURL(entry);
}
app.on("before-quit", (ev) => {
  if (!core || closed) return;
  ev.preventDefault();
  if (stopping) return;
  stopping = true;
  void Promise.allSettled([native.system.close(), native.login.close(), core.close()]).then(() => {
    closed = true;
    app.quit();
  });
});
app.on("window-all-closed", () => app.quit());
if (!app.requestSingleInstanceLock()) app.quit();
else {
  app.on("second-instance", () => {
    win?.show();
    win?.focus();
  });
  app.on("activate", () => win?.show());
  void app
    .whenReady()
    .then(launch)
    .catch(() => {
      dialog.showErrorBox("FewPeers 无法启动", "未找到界面或本地组件，请检查应用是否完整。");
      app.quit();
    });
}
