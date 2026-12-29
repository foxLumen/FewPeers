import type { Snapshot, Platform, Target } from "./model";

export function accountSlot(t: Target) {
  return t.accountID ? t.route + "/" + t.accountID : t.route;
}

// An absent configuration follows available connections. An explicitly
// empty list hides this agent until the user selects an account again.
export function linkedAccounts(snap: Snapshot, platform: Platform, accounts: Target[]) {
  const slots = snap.workspace.agentLinks?.[platform];
  if (!slots) return accounts;
  return slots.flatMap(slot => accounts.filter(t => accountSlot(t) === slot));
}
