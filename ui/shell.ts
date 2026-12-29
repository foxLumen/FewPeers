import { createContext, useContext } from "react";
import type {
  Card,
  Chat,
  Draft,
  Material,
  Project,
  Subspace,
  Reply,
  Route,
  Snapshot,
  Stage,
  Target,
  Turn,
} from "./model";

export type Discovered = { key: string; title: string; updated: number; route: Route; chatID?: string };
export type SettingTab = "general" | "accounts" | "agents" | "models" | "tools";
export type Panel =
  | { type: "archive" | "example" }
  | { type: "search"; selected?: Discovered }
  | { type: "project"; item?: Project; carryDraft?: boolean }
  | { type: "workspace"; projectID?: string; item?: Subspace; carryDraft?: boolean }
  | { type: "scope"; project: Project; workspace?: Subspace; action: "delete" | "archive" }
  | { type: "settings"; route?: Route; accountID?: string; tab?: SettingTab; target?: Target }
  | {
      type: "card";
      projectID?: string;
      workspaceID?: string;
      card?: Card;
      remove?: boolean;
      stage?: Stage;
      chatID?: string;
      title?: string;
      detail?: string;
    }
  | { type: "chat"; item: Chat; action: "rename" | "delete" | "move" }
  | { type: "judge"; turn?: Turn; reply?: Reply }
  | { type: "transfer"; from?: Chat; turn?: Turn; reply?: Reply; context?: string; targets?: Target[] }
  | { type: "text"; item: Material; save?: boolean };

export type Page = "chat" | "board" | "usage" | "settings";
export type Question = Pick<Draft, "prompt" | "targets" | "sourceID" | "context" | "review" | "permission"> & {
  projectID: string;
  workspaceID?: string;
  chatID?: string;
  cardID?: string;
  files?: Material[];
};
export type Shell = {
  catalogEpoch?: number;
  snap: Snapshot;
  project: Project;
  workspaceID?: string;
  chat?: Chat;
  task?: Card;
  page: Page;
  draft: Draft;
  setDraft: (change: Partial<Draft> | ((draft: Draft) => Partial<Draft> | undefined)) => void;
  submitQuestion: (params: Question) => Promise<string | undefined>;
  finishSend: (id?: string) => void;
  select: (projectID: string, chatID?: string, page?: Page, cardID?: string, workspaceID?: string) => void;
  moveDraft: (projectID: string, workspaceID?: string) => void;
  newChat: () => void;
  show: (panel?: Panel) => void;
  toast: (value: string) => void;
  refresh: () => Promise<Snapshot>;
  action: <T = { ok: boolean }>(method: string, params: unknown) => Promise<T>;
};
export const ShellContext = createContext<Shell | null>(null);
export function useShell() {
  const shell = useContext(ShellContext);
  if (!shell) throw new Error("缺少工作台");
  return shell;
}
