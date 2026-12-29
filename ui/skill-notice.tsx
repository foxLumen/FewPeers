import { accountLabel, platformFor, sources, type Target } from "./model";
import { useShell } from "./shell";

// Use the same project/workspace predicate as the dispatcher. No skill file
// is read here. The core rechecks authorization and reads it at dispatch.
export function SkillNotice({
  answers = [],
  reviews = [],
}: {
  answers?: Target[];
  reviews?: Target[];
}) {
  const { snap, project, workspaceID = "" } = useShell();
  const skills = (snap.workspace.extensions ?? []).filter(
    (skill) =>
      skill.enabled &&
      skill.kind === "skill" &&
      (!skill.projectID || skill.projectID === project.id) &&
      (!skill.workspaceID || skill.workspaceID === workspaceID),
  );
  if (!skills.length) return null;
  function recipients(targets: Target[], role: string) {
    return targets
      .filter((t) => platformFor(t) === "fewpeers" && sources[t.route].api)
      .map((t) => role + " · " + sources[t.route].name + (t.accountID ? " / " + accountLabel(snap, t) : ""));
  }
  const people = [...recipients(answers, "回答"), ...recipients(reviews, "评审")];
  if (!people.length)
    return [...answers, ...reviews].some((t) => platformFor(t) === "fewpeers") ? (
      <p className="skill-notice">订阅通道不附加 FewPeers 技能。</p>
    ) : null;
  return (
    <details className="skill-notice">
      <summary>直连 API 的文字请求将附带 {skills.length} 项技能</summary>
      <p>技能正文会发给{[...new Set(people)].join("、")}，计入输入用量。订阅和独立生图不附带。</p>
      <p>{skills.map((s) => s.name).join("、")}</p>
      <p>可在「设置 → 技能与工具」停用或调整范围。</p>
    </details>
  );
}
