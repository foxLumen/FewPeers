import { randomUUID } from "node:crypto";
import { lstat, realpath, stat } from "node:fs/promises";
import { basename, dirname, extname, isAbsolute, relative, sep } from "node:path";

export const entry = "fewpeers://desktop/index.html";
export const trustedPage = (url: string) => url === entry;
export const allowedAsset = (url: string) =>
  /^fewpeers:\/\/desktop\/(index\.html|app\.js|app\.css)$/.exec(url)?.[1] ?? null;
export const textExtensions = ["txt", "md", "markdown", "csv", "tsv", "json", "log", "pdf"];
export const operations = new Set([
  "snapshot",
  "key.set",
  "target.save",
  "account.remove",
  "account.validate",
  "account.details",
  "agents.save",
  "project.select",
  "connection.probe",
  "project.save",
  "project.edit",
  "workspace.save",
  "workspace.edit",
  "chat.move",
  "chat.edit",
  "card.save",
  "card.move",
  "card.delete",
  "chat.send",
  "chat.review",
  "chat.retry",
  "chat.stop",
  "chat.savePending",
  "history.list",
  "history.preview",
  "history.open",
  "models.list",
  "models.save",
  "preferences.save",
  "extension.save",
  "extension.remove",
  "extension.probe",
  "extension.key",
  "approval.answer",
  "pictures.read",
  "pictures.validate",
  "files.list",
  "files.read",
  "files.reference",
  "native.worktrees",
  "native.folder",
  "native.folders",
  "native.files",
  "native.drag",
  "native.save",
  "native.saveImage",
  "native.copy",
  "native.link",
  "native.reveal",
  "native.open",
  "native.extension",
  "native.openData",
  "native.cancelLogin",
  "native.chooseSkill",
  "native.login",
]);
export type Json = Record<string, unknown>;
export type Packet = { id: string; method: string; params: Json };
export const isObject = (value: unknown): value is Json =>
  value !== null && typeof value === "object" && !Array.isArray(value);
export function isPacket(value: unknown): value is Packet {
  if (
    !isObject(value) ||
    typeof value.id !== "string" ||
    !/^view-[\w-]{1,85}$/.test(value.id) ||
    typeof value.method !== "string" ||
    !operations.has(value.method) ||
    !isObject(value.params)
  )
    return false;
  // Go's field matching accepts mixed case. Reject alias spellings at
  // this boundary before checking explicit grants or adding confirmation.
  if (Object.keys(value.params).some((k) => !/^[a-z][a-zA-Z0-9]*$/.test(k))) return false;
  if (value.method === "pictures.read")
    return Object.keys(value.params).length === 1 && typeof value.params.id === "string" && /^[a-f0-9]{64}$/u.test(value.params.id);
  if (value.method === "pictures.validate" || value.method === "native.saveImage") {
    const image = value.params.image;
    return Object.keys(value.params).length === 1 && typeof image === "string" &&
      image.length <= Math.ceil(4 * 1024 * 1024 / 3) * 4 + 24 &&
      /^data:image\/(png|jpeg|gif);base64,[A-Za-z0-9+/]+={0,2}$/u.test(image);
  }
  const protectedFields = [
    "expectedLocation",
    "expectedReplies",
    "retryReplyID",
    "selfConfirmed",
    "reassignFrom",
    "projectID",
    "workspaceID",
    "confirmed",
    "fullConfirmed",
    "permission",
    "folder",
    "related",
    "path",
    "files",
    "accountID",
  ];
  if (
    Object.keys(value.params).some((k) =>
      protectedFields.some((f) => k.toLowerCase() === f.toLowerCase() && k !== f),
    )
  )
    return false;
  if (value.method === "chat.review") {
    const { expectedReplies, selfConfirmed } = value.params;
    if (!Array.isArray(expectedReplies) || expectedReplies.length === 0 || expectedReplies.length > 4 ||
      expectedReplies.some((id) => typeof id !== "string" || !id) ||
      (selfConfirmed !== undefined && typeof selfConfirmed !== "boolean")) return false;
  }
  let limit = 4 * 1024 * 1024;
  if (value.method === "chat.send" && value.params.files !== undefined) {
    const list = value.params.files;
    if (!Array.isArray(list) || list.length > 6) return false;
    let bytes = 0;
    for (const file of list) {
      if (!isObject(file) || typeof file.name !== "string" || typeof file.text !== "string") return false;
      if (file.kind === "file" || file.kind === "folder") {
        if (Object.keys(file).some((k) => !["kind", "name", "text", "path", "stamp", "grant"].includes(k)) ||
          file.text !== "" || typeof file.path !== "string" || !isAbsolute(file.path) ||
          typeof file.grant !== "string" || !/^[0-9a-f-]{36}$/.test(file.grant) ||
          typeof file.stamp !== "string" || !file.stamp || file.stamp.length > 128) return false;
      } else if (file.kind === "image") {
        if (Object.keys(file).some((k) => !["kind", "name", "text", "image"].includes(k)) ||
          file.text !== "" || typeof file.image !== "string" ||
          !/^data:image\/(png|jpeg|gif);base64,[A-Za-z0-9+/]+=*$/u.test(file.image)) return false;
        const size = Buffer.byteLength(file.image.slice(file.image.indexOf(",") + 1), "base64");
        if (size > 4 * 1024 * 1024 || (bytes += size) > 8 * 1024 * 1024) return false;
        limit = 14 * 1024 * 1024;
      } else if (Object.keys(file).some((k) => !["path", "name", "text"].includes(k)) ||
        (file.path !== undefined && typeof file.path !== "string")) return false;
    }
  }
  try {
    return Buffer.byteLength(JSON.stringify(value)) <= limit - 2;
  } catch {
    return false;
  }
}
export function validLink(value: unknown): value is string {
  if (typeof value !== "string" || value.length > 4096 || !/^https?:\/\//i.test(value)) return false;
  try {
    const url = new URL(value);
    return !!url.hostname && !url.username && !url.password;
  } catch {
    return false;
  }
}
export function validKeyChange(params: Json) {
  return (
    Object.keys(params).every((k) => ["route", "accountID", "key", "remembered"].includes(k)) &&
    typeof params.route === "string" &&
    ["deepseek", "glm", "gemini"].includes(params.route) &&
    (params.accountID === undefined ||
      params.accountID === "" ||
      (typeof params.accountID === "string" && /^[a-f0-9]{32}$/.test(params.accountID))) &&
    typeof params.key === "string" &&
    /^[!-~]{0,4096}$/.test(params.key) &&
    typeof params.remembered === "boolean"
  );
}
export function textFile(path: string) {
  return textExtensions.includes(extname(path).slice(1).toLowerCase());
}
export class UserIssue extends Error {}
const refused = () => new UserIssue("请通过文件选择窗口重新选择，或检查文件是否已移动。");
function inside(root: string, path: string) {
  const rel = relative(root, path);
  return !isAbsolute(rel) && rel !== ".." && !rel.startsWith(".." + sep);
}

type Pick = { path: string; stamp: string };
type Reference = { name: string; path: string; stamp: string; kind: "file" | "folder"; text: "" };
export function fingerprint(info: import("node:fs").BigIntStats) {
  const key = info.dev + ":" + info.ino;
  return info.isDirectory() ? key : key + ":" + info.size + ":" + info.mtimeNs + ":" + info.ctimeNs;
}

async function reference(input: string): Promise<Reference> {
  if (!isAbsolute(input)) throw refused();
  const info = await lstat(input, { bigint: true });
  if (!info.isDirectory() && !(info.isFile() && info.nlink === 1n))
    throw new UserIssue("请选择普通文件或文件夹，不能添加链接。");
  const path = await realpath(input);
  const name = basename(path);
  if (path === dirname(path) || !name.trim() || name.trim().startsWith(".") ||
    Array.from(name).length > 120 || /[\\:\p{Cc}\p{Cf}]/u.test(name) ||
    /^(credentials(\.json)?|auth\.json|secrets\.json|id_rsa|id_ecdsa|id_ed25519)$/i.test(name.trim()) ||
    /\.(key|pem|p12|pfx|keychain|keychain-db|env)$/i.test(name.trim()))
    throw new UserIssue("请选取具体文件或文件夹，避开隐藏项和密钥文件。");
  return { name, path, stamp: fingerprint(info), kind: info.isDirectory() ? "folder" : "file", text: "" };
}

// Grant roots only from OS selections and existing persisted projects.
// An arbitrary path in renderer text is never a location capability.
export class Grants {
  roots = new Set<string>();
  chosen = new Set<string>();
  files = new Set<string>();
  private references = new Set<string>();
  // Keys identify selections. Two drafts can hold different authorizations
  // for the same file, even with the same filesystem fingerprint.
  private picks = new Map<string, Pick>();
  private archived = new Map<string, string>();
  // OS selections are explicit grants. Workspace picks are only valid for
  // the project, active folder and related roots checked by Go on send.
  private locations = new Map<string, {
    roots: string[];
    revision: number;
    picks: Map<string, Pick & {root: string; revision: number}>;
  }>();
  private location(params: Json) {
    return this.locations.get(JSON.stringify([params.projectID, params.workspaceID ?? ""]));
  }
  // Only call on paths returned by a native dialog or OS drop, never from a renderer packet.
  async selectAttachment(input: string) {
    const file = await reference(input);
    const ext = extname(file.name).toLowerCase();
    if (file.kind === "file" && [".png", ".jpg", ".jpeg", ".gif"].includes(ext)) {
      // The native reader embeds these bytes. No path authorization is
      // needed, even if the file is later rejected as invalid or oversized.
      return { ...file, imageFormat: ext === ".png" ? "png" : ext === ".gif" ? "gif" : "jpeg" };
    }
    const grant = randomUUID();
    this.picks.set(grant, { path: file.path, stamp: file.stamp });
    return { ...file, grant };
  }
  workspaceAttachmentReceiver(params: Json) {
    const location = this.location(params);
    const root = location?.roots[Number(params.root || 1) - 1];
    if (!location || !root) throw refused();
    // restore retains this map only while the complete location is unchanged.
    // A late pick cannot be attributed to the next root at the same index.
    return (file: unknown) => {
      if (this.location(params)?.picks !== location.picks) throw refused();
      if (!isObject(file) || file.kind === "image") return;
      if (typeof file.path !== "string" || typeof file.stamp !== "string" || !inside(root, file.path))
        throw refused();
      const grant = randomUUID();
      location.picks.set(grant, { path: file.path, stamp: file.stamp, root, revision: location.revision });
      file.grant = grant;
    };
  }
  private workspacePick(grant: string, path: string, stamp: string, expected: unknown) {
    if (!isObject(expected) || !Array.isArray(expected.related) ||
        Object.keys(expected).some(k => !["projectID","workspaceID","folder","related"].includes(k))) return;
    const location = this.location(expected);
    const found = location?.picks.get(grant);
    const roots = [expected.folder, ...expected.related];
    if (!found || !location || found.path !== path || found.stamp !== stamp || location.roots.length !== roots.length ||
        !location.roots.every((p, i) => p === roots[i])) return;
    return { projectID: expected.projectID, workspaceID: expected.workspaceID ?? "", folder: location.roots[0], root: found.root, revision: found.revision };
  }
  async verifyAttachment(file: Json, expected?: unknown) {
    const { grant, path, stamp } = file;
    if (typeof path !== "string" || typeof stamp !== "string" || typeof grant !== "string") throw refused();
    const explicit = this.picks.get(grant);
    const source = this.workspacePick(grant, path, stamp, expected);
    if (!source && (explicit?.path !== path || explicit.stamp !== stamp)) throw refused();
    const current = await reference(path);
    if (current.path !== path || current.stamp !== stamp ||
      current.name !== file.name || current.kind !== file.kind || file.text !== "") throw refused();
    if (source && !this.workspacePick(grant, path, stamp, expected)) throw refused();
    return source;
  }
  extensions = new Set<string>();
  async chooseDirectory(input: string) {
    const root = await realpath(input);
    if (!isAbsolute(root) || root === dirname(root) || !(await stat(root)).isDirectory()) throw refused();
    this.roots.add(root);
    this.chosen.add(root);
    return root;
  }
  canSaveProject(params: Json) {
    return (
      (!params.folder || this.roots.has(String(params.folder))) &&
      (!params.related ||
        (Array.isArray(params.related) &&
          params.related.every((p) => typeof p === "string" && this.roots.has(p))))
    );
  }
  // Only a successful backend file read or an existing attachment can
  // grant a non-document path. This never grants default-app execution.
  noteReference(result: unknown) {
    if (
      !isObject(result) ||
      typeof result.path !== "string" ||
      !isAbsolute(result.path) ||
      typeof result.text !== "string" ||
      !result.text ||
      result.name !== basename(result.path)
    )
      return;
    if ([...this.roots].some((root) => inside(root, result.path as string))) this.references.add(result.path);
  }
  restore(state: Json) {
    this.roots = new Set(this.chosen);
    this.archived.clear();
    const previous = this.locations;
    this.locations = new Map();
    const noteLocation = (p: Json, workspace: unknown, folder: unknown) => {
      if (p.archived || !folder || typeof folder !== "string") return;
      const roots = [folder, ...(Array.isArray(p.related) ? p.related.filter(r => r !== folder) : [])];
      if (!roots.every(root => typeof root === "string" && isAbsolute(root) && root !== dirname(root))) return;
      const key = JSON.stringify([p.id, workspace]);
      const old = previous.get(key);
      const same = old && old.roots.length === roots.length && old.roots.every((r, i) => r === roots[i]);
      const revision = typeof state.revision === "number" ? state.revision : 0;
      this.locations.set(key, { roots, revision, picks: same ? old.picks : new Map() });
    };
    const addRoot = (path: unknown) => {
      if (typeof path === "string" && isAbsolute(path) && path !== dirname(path)) this.roots.add(path);
    };
    if (Array.isArray(state.projects))
      for (const p of state.projects) {
        addRoot(p.folder);
        if (Array.isArray(p.related)) p.related.forEach(addRoot);
        noteLocation(p, "", p.folder);
        if (Array.isArray(p.workspaces)) for (const w of p.workspaces) {
          addRoot(w.folder);
          if (w.id && !w.archived) noteLocation(p, w.id, w.folder);
        }
      }
    if (Array.isArray(state.chats))
      for (const c of state.chats)
        for (const turn of c.turns ?? []) {
          for (const file of turn.files ?? []) {
            if (file.source) {
              const loc = this.location(c);
              if (file.source.revoked || !loc || file.source.projectID !== c.projectID ||
                  (file.source.workspaceID ?? "") !== (c.workspaceID ?? "") ||
                  file.source.folder !== loc.roots[0] || !loc.roots.includes(file.source.root)) continue;
            }
            if (typeof file.path === "string" && typeof file.stamp === "string")
              this.archived.set(file.path, file.stamp);
            else if (typeof file.path === "string" && textFile(file.path)) this.files.add(file.path);
            else this.noteReference(file);
          }
        }
    if (Array.isArray(state.extensions))
      for (const ext of state.extensions) if (ext.path) this.extensions.add(ext.path);
  }
  async resolve(input: unknown, purpose: "open" | "reveal" | "attach" = "open") {
    if (typeof input !== "string" || !isAbsolute(input)) throw refused();
    const path = await realpath(input);
    if (path !== input || (await lstat(path)).isSymbolicLink()) throw refused();
    // A workspace selection may be revealed without granting launch rights
    // or turning it into an OS pick valid in a different project.
    if (purpose === "reveal" || purpose === "open" && textFile(path)) {
      const selected = () => [...this.picks.values(), ...[...this.locations.values()]
        .flatMap(loc => [...loc.picks.values()])].filter(pick => pick.path === path);
      if (this.archived.has(path) || selected().length) {
        const safe = await reference(path);
        if (purpose === "open" && safe.kind !== "file") throw refused();
        if (safe.stamp === this.archived.get(path) ||
            selected().some(pick => pick.stamp === safe.stamp)) return path;
        throw refused();
      }
    }
    const scoped = [...this.roots].some((root) => inside(root, path));
    const info = await stat(path);
    if (purpose !== "attach" && info.isDirectory() && scoped) return path;
    if (info.isFile() && purpose !== "open" && this.references.has(path) && scoped) return path;
    if (info.isFile() && textFile(path) && (scoped || this.files.has(path))) return path;
    throw refused();
  }
}
