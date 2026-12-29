import type { Material, Draft, PickLocation, Workspace } from "./model";
import { locationFor, permissionAfterMove } from "./locations";
import { request } from "./transport";

// Draft bookkeeping only. The host and core independently verify each
// grant, and this marker never becomes part of a renderer request.
const workspacePicks = new WeakMap<Material, PickLocation>();
export function workspacePick(file: Material, location: PickLocation) {
  workspacePicks.set(file, location);
  return [file];
}
export function portableFiles(files: Material[]) {
  return files.filter((file) => !workspacePicks.has(file));
}
export function clearExpiredPicks(drafts: Record<string, Draft>, workspace: Workspace) {
  function valid(pick?: PickLocation) {
    if (!pick) return true;
    const { projectID, workspaceID, chatID, roots } = pick;
    if (chatID && !workspace.chats.some(c => c.id === chatID && !c.archived &&
      c.projectID === projectID && (c.workspaceID ?? "") === workspaceID)) return false;
    const project = workspace.projects.find(p => p.id === projectID && !p.archived);
    if (!project) return false;
    const folder = locationFor(project, workspaceID)?.folder;
    const current = [folder, ...(project.related ?? []).filter(r => r !== folder)];
    return current.length === roots.length && roots.every((root, i) => root === current[i]);
  }
  const keep = (file: Material) => valid(workspacePicks.get(file));
  let next = drafts;
  for (const [key, draft] of Object.entries(drafts)) {
    const reset = !valid(draft.permissionLocation);
    if (!reset && draft.files.every(keep)) continue;
    if (next === drafts) next = { ...drafts };
    next[key] = { ...draft, files: draft.files.filter(keep),
      ...(reset ? { permission: permissionAfterMove(draft.permission), permissionLocation: undefined } : {}),
    };
  }
  return next;
}

const maxImage = 4 * 1024 * 1024;

export function imageFormat(src: string | undefined) {
  if (!src || src.length > Math.ceil(maxImage / 3) * 4 + 24) return;
  return /^data:image\/(png|jpeg|gif);base64,[A-Za-z0-9+/]+={0,2}$/.exec(src)?.[1];
}

// Share the decoder, dimension limits and format checks used for sending.
// A syntactically valid data URL is not enough to render or export a picture.
export async function validatePicture(image?: string) {
  if (!imageFormat(image) || !(await request<{ok: boolean}>("pictures.validate", {image}))?.ok)
    throw Error("图片损坏或过大，请使用 PNG、JPEG 或 GIF。");
}

export function checkMaterials(files: Material[]) {
  if (files.length > 6) throw Error("一次最多添加 6 份资料。");
  let total = 0;
  let chars = 0;
  for (const f of files) {
    chars += Array.from(f.text).length;
    if (f.kind !== "image") continue;
    const url = f.image;
    if (!url || !imageFormat(url)) throw Error("请使用 PNG、JPEG 或 GIF 图片，每张最多 4 MB。");
    const padding = url.endsWith("==") ? 2 : url.endsWith("=") ? 1 : 0;
    const size = ((url.length - url.indexOf(",") - 1) * 3) / 4 - padding;
    if (size > maxImage || (total += size) > 2 * maxImage)
      throw Error("图片每张最多 4 MB，合计最多 8 MB。");
  }
  if (chars > 140000) throw Error("资料合计超过 14 万字，请拆分添加。");
}

export function pastedPictures(files: File[]): Promise<Material[]> {
  if (files.length > 6 || files.some(f => f.size > maxImage) ||
      files.reduce((n, f) => n + f.size, 0) > 2 * maxImage)
    return Promise.reject(Error("最多 6 张图片，每张最多 4 MB，合计最多 8 MB。"));
  return Promise.all(files.map((file, i) => new Promise<Material>((resolve, reject) => {
    const reader = new FileReader();
    reader.onerror = () => reject(Error("无法读取剪贴板里的图片，请重新复制。"));
    reader.onload = () => {
      const image = String(reader.result);
      const format = imageFormat(image);
      if (!format) return reject(Error("请使用 PNG、JPEG 或 GIF 图片。"));
      const name = file.name && file.name !== "image.png" ? file.name : "截图 " + (i + 1) + "." + format;
      resolve({ name, text: "", kind: "image", image });
    };
    reader.readAsDataURL(file);
  })));
}
