import { clipboard, dialog, shell, type BrowserWindow } from "electron";
import { basename, extname, join } from "node:path";
import { lstat, open, realpath } from "node:fs/promises";
import { constants } from "node:fs";
import { Grants, UserIssue, fingerprint, validLink, type Json } from "./policy";
import { Login, loginPlan } from "./login";
import { SystemHelpers } from "./core";
import { folderStart, projectWorktrees } from "./worktrees";

const ok = { ok: true };
export class Native {
  readonly login = new Login();
  readonly grants = new Grants();
  readonly system: SystemHelpers;
  constructor(dir: string) {
    this.system = new SystemHelpers(join(dir, "FewPeersSystem"));
  }
  async read(paths: unknown) {
    this.system.assertOpen();
    if (!Array.isArray(paths) || paths.length > 6 || paths.some((path) => typeof path !== "string"))
      throw new UserIssue("一次最多添加 6 个文件或文件夹。");
    const files = [];
    let total = 0;
    for (const path of paths) {
      const file = await this.grants.selectAttachment(path);
      if (!("imageFormat" in file)) {
        files.push(file);
        continue;
      }
      const stream = await open(file.path, constants.O_RDONLY | constants.O_NOFOLLOW | constants.O_NONBLOCK);
      try {
        const info = await stream.stat({ bigint: true });
        if (!info.isFile() || info.nlink !== 1n || fingerprint(info) !== file.stamp)
          throw new UserIssue("图片已更改，请重新选择。");
        const size = Number(info.size);
        if (size > 4 * 1024 * 1024 || (total += size) > 8 * 1024 * 1024)
          throw new UserIssue("图片每张最多 4 MB，合计最多 8 MB。");
        const bytes = Buffer.alloc(size);
        if ((await stream.read(bytes, 0, size, 0)).bytesRead !== size ||
          fingerprint(await stream.stat({ bigint: true })) !== file.stamp)
          throw new UserIssue("图片已更改，请重新选择。");
        files.push({ name: file.name, kind: "image", text: "", image: "data:image/" + file.imageFormat + ";base64," + bytes.toString("base64") });
      } finally {
        await stream.close();
      }
    }
    this.system.assertOpen();
    return files;
  }
  async dispatch(window: BrowserWindow, method: string, params: Json) {
    this.system.assertOpen();
    switch (method) {
      case "native.login": {
        if (!loginPlan(params.route)) throw new UserIssue("请从账号设置选择支持登录的平台。");
        try {
          await this.login.run(params.route);
        } catch {
          throw new UserIssue("登录未完成。请确认已安装原应用，在浏览器完成登录后重新检查。");
        }
        return ok;
      }
      case "native.cancelLogin":
        this.login.cancel();
        return ok;
      case "native.drag":
        return ok;
      case "native.copy":
        if (typeof params.text === "string") {
          clipboard.writeText(params.text);
          return ok;
        }
        break;
      case "native.worktrees":
        return { items: await projectWorktrees(this.grants.roots, params.folder) };
      case "native.folder":
      case "native.folders": {
        const multiple = method === "native.folders";
        const defaultPath = multiple ? undefined : await folderStart(this.grants.roots, params.folder, params.worktree);
        this.system.assertOpen();
        const box = await dialog.showOpenDialog(window, {
          defaultPath,
          title: multiple ? "选择项目文件夹" : "选择工作区",
          buttonLabel: "选取",
          message: multiple ? "首个文件夹用作主工作区，其他文件夹将作为关联目录。" : "选择一个信任的工作目录。",
          properties: multiple
            ? ["openDirectory", "multiSelections", "createDirectory"]
            : ["openDirectory", "createDirectory"],
        });
        this.system.assertOpen();
        const paths = await Promise.all(box.filePaths.map((p) => this.grants.chooseDirectory(p)));
        return { folder: paths[0] ?? "", folders: paths };
      }
      case "native.files": {
        const box = await dialog.showOpenDialog(window, {
          title: "添加文件或文件夹",
          buttonLabel: "添加",
          defaultPath: typeof params.folder === "string" && this.grants.roots.has(params.folder)
            ? params.folder : undefined,
          properties: ["openFile", "openDirectory", "multiSelections", "noResolveAliases"],
        });
        return this.read(box.filePaths);
      }
      case "native.extension":
      case "native.chooseSkill": {
        const skill = method === "native.chooseSkill";
        const box = await dialog.showOpenDialog(window, {
          title: skill ? "选择 SKILL.md 或技能文件夹" : "选择本地工具程序",
          properties: skill ? ["openDirectory", "openFile"] : ["openFile"],
        });
        this.system.assertOpen();
        if (box.canceled) return { path: "" };
        let path = await realpath(box.filePaths[0]);
        if (skill && (await lstat(path)).isDirectory()) path = join(path, "SKILL.md");
        if (!(await lstat(path)).isFile() || (skill && basename(path).toLowerCase() !== "skill.md"))
          throw new UserIssue("请选择有效的文件。");
        this.grants.extensions.add(path);
        return { path };
      }
      case "native.saveImage": {
        const url = typeof params.image === "string" ? params.image : "";
        const matched = /^data:image\/(png|jpeg|gif);base64,([A-Za-z0-9+/]+={0,2})$/.exec(url);
        if (!matched) throw new UserIssue("不支持这种图片格式。");
        const bytes = Buffer.from(matched[2], "base64");
        const format = matched[1];
        const magic = format === "png" ? "89504e470d0a1a0a" : format === "jpeg" ? "ffd8ff" : "47494638";
        if (bytes.length > 4 * 1024 * 1024 || !bytes.subarray(0, 8).toString("hex").startsWith(magic))
          throw new UserIssue("图片损坏或超过 4 MB。");
        const box = await dialog.showSaveDialog(window, {
          title: "另存图片",
          defaultPath: "图片." + format,
          filters: [{ name: "图片", extensions: format === "jpeg" ? ["jpeg", "jpg"] : [format] }],
          properties: ["createDirectory"],
        });
        if (box.canceled || !box.filePath) return { saved: false };
        this.system.assertOpen();
        const ext = extname(box.filePath).slice(1).toLowerCase();
        if (ext !== format && !(ext === "jpg" && format === "jpeg"))
          throw new UserIssue("请保留图片原有的扩展名。");
        const file = await open(box.filePath, "wx", 0o600).catch(() => {
          throw new UserIssue("无法新建图片，请选用未占用的文件名或更换目录。");
        });
        try {
          await file.writeFile(bytes);
        } finally {
          await file.close();
        }
        return { saved: true };
      }
      case "native.save": {
        const { name, text } = params;
        if (
          typeof name !== "string" ||
          typeof text !== "string" ||
          name.length > 240 ||
          !/^([^.\\/:\s][^\\/:\x00-\x1F]*)\.(md|txt)$/i.test(name)
        )
          throw new UserIssue("请选择普通的 .md 或 .txt 文件名。");
        const box = await dialog.showSaveDialog(window, {
          title: "另存文档",
          defaultPath: name,
          filters: [{ name: "文档", extensions: [extname(name).slice(1), "txt", "md"] }],
          properties: ["createDirectory", "showOverwriteConfirmation"],
        });
        if (box.canceled || !box.filePath) return { saved: false };
        return this.system.call({ method: "write", path: box.filePath, text });
      }
      case "native.open":
      case "native.reveal": {
        const path = await this.grants.resolve(params.path, method === "native.reveal" ? "reveal" : "open");
        this.system.assertOpen();
        if (method === "native.reveal") shell.showItemInFolder(path);
        else if (await shell.openPath(path)) throw new UserIssue("无法打开这个文件或目录。");
        return ok;
      }
      case "native.openData": {
        const path = join(process.env.HOME ?? "", "Library", "Application Support", "FewPeers");
        if (await shell.openPath(path)) throw new UserIssue("未找到工作台数据目录。");
        return ok;
      }
      case "native.link": {
        if (!validLink(params.url)) throw new UserIssue("不支持此链接。");
        const { response } = await dialog.showMessageBox(window, {
          type: "question",
          message: "用默认浏览器打开链接？",
          detail: params.url,
          buttons: ["取消", "打开"],
          cancelId: 0,
          defaultId: 0,
        });
        this.system.assertOpen();
        if (response === 1) await shell.openExternal(params.url);
        return ok;
      }
    }
    throw new UserIssue("无法执行这项操作。");
  }
}
