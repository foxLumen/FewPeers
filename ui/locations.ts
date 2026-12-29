import type { Project, Chat, Permission } from "./model";

// Smart mode can create ordinary text files without prompting. None of
// these write grants should follow a draft or conversation into a new scope.
export function permissionAfterMove(permission?: Permission): Permission {
  return permission === "readonly" ? "readonly" : "ask";
}

export function spaces(project: Project) {
  return [
    { id: "", name: "主工作区", folder: project.folder ?? "" },
    ...(project.workspaces ?? []).filter((w) => !w.archived),
  ];
}
export function locationFor(project: Project, workspaceID = "") {
  return spaces(project).find((w) => w.id === workspaceID);
}
export function activeLocation(projects: Project[], c: Pick<Chat, "projectID" | "workspaceID" | "archived">) {
  const p = projects.find((p) => p.id === c.projectID);
  return !!p && !p.archived && !c.archived && !!locationFor(p, c.workspaceID);
}
export function locationLabel(project: Project, workspaceID = "") {
  return project.name + " / " + (locationFor(project, workspaceID)?.name ?? "已归档");
}
export function briefPath(path: string) {
  return path.replace(/^\/Users\/[^/]+(?=\/|$)/, "~");
}
export function tail(path: string) {
  return path.split("/").filter(Boolean).at(-1) ?? path;
}
