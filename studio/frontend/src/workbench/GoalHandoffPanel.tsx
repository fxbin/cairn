/**
 * [INPUT]: 当前工作区及用户主动选取的目标交接文件。
 * [OUTPUT]: 宿主核验的任务次序、本次阻塞原因和标准覆盖，不从文件直接渲染进度。
 * [POS]: 只读任务中心面板，无自动读取、轮询、保存或执行。
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 * Author: fxbin
 */
import { useEffect, useRef, useState } from "react";
import { desktop } from "../desktop/client";
import type { GoalHandoffInspection } from "../desktop/types";

// 与 App 的 GoalHandoffMaxBytes 一致；宿主再次独立校验。
const maxHandoffBytes = 16 * 1024;
const statuses: Record<string, string> = {
  accepted: "子任务已验收", review_required: "待人工复核", blocked: "当前受阻",
  not_evaluated: "尚未核验", listed_tasks_accepted: "清单子任务均已验收",
};
const reasons: Record<string, string> = {
  external_issue_task: "此项来自外部议题", completion_not_verified_for_reviewed_plan: "完成记录与审阅计划不匹配",
  task_not_active: "任务不在活动状态", workflow_not_attached: "工作流尚未附加",
  workflow_requires_follow_up: "现有工作流需要跟进", existing_run_assignment: "已有运行分配", unknown: "阻塞原因待核实",
};

/** 选取文件后仅在用户确认时读取。换文件或工作区后作废此前请求。 */
export default function GoalHandoffPanel({ workspace }: { workspace: string }) {
  const [file, setFile] = useState<File | null>(null);
  const [view, setView] = useState<GoalHandoffInspection | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const generation = useRef(0);
  useEffect(() => () => { generation.current++; }, []);

  function select(next: File | null) {
    generation.current++;
    setView(null);
    setBusy(false);
    const invalid = next !== null && (next.size === 0 || next.size > maxHandoffBytes);
    setError(invalid ? "交接文件必须是非空 JSON，且不超过 16 KiB。" : "");
    setFile(invalid ? null : next);
  }

  async function inspect() {
    if (!file || !workspace || busy) return;
    const id = ++generation.current;
    setBusy(true);
    setView(null);
    setError("");
    try {
      const handoff = new TextDecoder("utf-8", { fatal: true }).decode(await file.arrayBuffer());
      if (id !== generation.current) return;
      const result = await desktop.inspectGoalHandoff({ workspace, handoff });
      if (id === generation.current) setView(result);
    } catch {
      if (id === generation.current) setError("未能核验。请确认文件由当前工作区和状态目录导出、任务修订仍有效，并已连接真实 Studio 后端。");
    } finally {
      if (id === generation.current) setBusy(false);
    }
  }

  return (
    <details className="wb-wf-history-record">
      <summary>目标任务与验收标准</summary>
      <p>选取由 <code>cairn task export-goal-handoff</code> 导出的 JSON。只核验当前工作区的记录，不启动或批准任务。</p>
      <label>目标交接文件 <input type="file" accept=".json,application/json" onChange={(event) => select(event.currentTarget.files?.[0] ?? null)} /></label>
      <button type="button" disabled={!file || !workspace || busy} onClick={() => void inspect()}>{busy ? "正在核验…" : view ? "重新核验" : "读取进度"}</button>
      {error && <p role="alert">{error}</p>}
      {view && <GoalFacts view={view} />}
    </details>
  );
}

/** 清单子任务验收不等于整个目标达成；不对后续未读取项推断状态。 */
function GoalFacts({ view: { progress, coverage } }: { view: GoalHandoffInspection }) {
  const p = progress.preview;
  return (
    <section aria-label="目标核验结果">
      <h3>目标 <code>{p.goal_task_id}</code> · 修订 {p.goal_revision}</h3>
      <p role="status">{statuses[p.status] ?? p.status}；连续已验收 {p.accepted_prefix}/{p.total} 项。不代表目标已验收。</p>
      <ol aria-label="有序子任务">
        {progress.items.map((item) => <li key={item.position}>
          <code>{item.task_id}</code> · {item.criterion_id} · {statuses[item.status] ?? item.status}
          {item.blocker && <div>{reasons[item.blocker.reason] ?? item.blocker.reason}（任务状态：{item.blocker.task_state}）
            {item.blocker.workflow_id && <> · 工作流 <code>{item.blocker.workflow_id}</code></>}
          </div>}
        </li>)}
      </ol>
      <h4>验收标准覆盖</h4>
      <p>{coverage.uncovered_criteria} 条标准没有列入清单。以下为关联子任务计数，不是标准评分。</p>
      <ul>{coverage.criteria.map((row) => <li key={row.criterion_id}>
        <strong>{row.criterion_id}</strong>：{row.statement} · {row.uncovered ? "未覆盖" : `相关子任务已验收 ${row.verified_accepted}/${row.listed}`}
      </li>)}</ul>
    </section>
  );
}
