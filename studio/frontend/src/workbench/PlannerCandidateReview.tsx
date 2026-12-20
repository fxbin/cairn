/**
 * [INPUT]: 当前计划基线和由同一审阅面板暂存的有限 JSON 输入。
 * [OUTPUT]: 独立对照只读候选，不改变原计划。
 * [POS]: 没有调用模型、保存候选或开始任务的动作。
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 * Author: fxbin
 */
import { useRef, useState } from "react";
import { desktop } from "../desktop/client";
import type { TaskPlannerCandidateView } from "../desktop/types";

interface Props {
  workspace: string;
  taskId: string;
  revision: number;
  baseline: string;
  raw: string;
  onRawChange: (raw: string) => void;
}

const phases: Record<string, string> = {
  analysis: "分析",
  work: "处理",
  verification: "验证",
  review: "复核",
};

/** 只读复核，响应必须匹配当前 Task 和已展示的基线。 */
export default function PlannerCandidateReview({ workspace, taskId, revision, baseline, raw, onRawChange }: Props) {
  const [busy, setBusy] = useState(false);
  const [failed, setFailed] = useState(false);
  const [view, setView] = useState<TaskPlannerCandidateView | null>(null);
  const inFlight = useRef(false);

  async function preview() {
    if (!raw.trim() || inFlight.current) return;
    inFlight.current = true;
    setBusy(true);
    setView(null);
    setFailed(false);
    try {
      const result = await desktop.previewPlannerCandidate({
        workspace, task_id: taskId, task_revision: revision, baseline_digest: baseline, proposal: raw,
      });
      if (result.task_id !== taskId || result.task_revision !== revision ||
          result.baseline_digest !== baseline || !result.review_only) throw new Error("candidate scope mismatch");
      setView(result);
    } catch {
      setFailed(true);
    } finally {
      inFlight.current = false;
      setBusy(false);
    }
  }

  return (
    <details>
      <summary>审阅离线规划建议</summary>
      <p>建议只用于和当前计划对照。它不会替换原计划、调用模型或开始运行。</p>
      <label>
        规划建议（JSON）
        <textarea rows={5} maxLength={8192} value={raw} disabled={busy}
          placeholder={'{"suggestions":[{"phase":"analysis","goal":"核对需求","checkpoint":"确认验收标准"}]}'}
          onChange={(event) => { onRawChange(event.target.value); setView(null); setFailed(false); }} />
      </label>
      <button type="button" disabled={busy || !raw.trim()} onClick={() => void preview()}>核对建议</button>
      {failed && <p role="alert">无法核验候选。请检查格式，或重新打开计划预览查看最新版本。</p>}
      {view && (
        <ol aria-label="已核验的只读规划建议">
          {view.suggestions.map((step, index) => (
            <li key={index}>
              <strong>{phases[step.phase] ?? "建议"}：{step.goal}</strong>
              <p>检查点：{step.checkpoint}</p>
            </li>
          ))}
        </ol>
      )}
    </details>
  );
}
