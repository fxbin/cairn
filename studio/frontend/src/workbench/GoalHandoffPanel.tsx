/**
 * [INPUT]: 当前工作区及用户主动选取的目标交接文件。
 * [OUTPUT]: 宿主核验的任务进度、待对账运行定位、标准覆盖、原生只读续批草案和后续计划锚点核对及其等待、完成提示，不从文件直接渲染进度。
 * [POS]: 只读任务中心面板，核验反馈不移动键盘焦点，无自动读取、轮询、保存或执行。
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 * Author: fxbin
 */
import { useEffect, useRef, useState } from "react";
import { desktop } from "../desktop/client";
import type { GoalBatchDraftView, GoalHandoffInspection, GoalHandoffRemainingView } from "../desktop/types";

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

// 只展示宿主明确给出的人工复查线索，不从阶段名推导动作。
const reviewHints = new Map<string, string>([
  ["inspect_task_acceptance", "工作流已结束。核对验证记录，再单独验收子任务。"],
  ["inspect_workflow_result", "查看工作流的结果记录。工作流结束不等于子任务已验收。"],
  ["inspect_pending_reconcile", "先核对原操作是否已生效，不要重试。"],
  ["inspect_workflow_pause", "先查看工作流的暂停记录。"],
  ["inspect_pending_tool_approval", "查看此运行待审批的工具调用。工具审批不等于任务验收。"],
  ["inspect_workflow_acceptance", "先查看工作流人工验收步骤的证据。子任务仍需单独验收。"],
  ["inspect_failed_step", "查看失败步骤的记录，再决定如何恢复。"],
  ["locate_prepared_start", "首个步骤尚未派发。使用原交接文件定位已准备的工作流，不要另建。"],
]);

const remainingObservations = new Map<string, string>([
  ["anchor_matches", "冻结计划锚点相符"],
  ["task_revision_changed", "任务修订已改变"],
  ["definition_revision_changed", "计划定义修订已改变"],
  ["plan_drift", "计划摘要已变化"],
  ["task_missing", "任务缺失"],
  ["plan_missing", "尚无已保存计划"],
  ["existing_task_work", "已有准备或执行记录"],
  ["task_not_active", "任务不再活动"],
  ["external_issue_task", "此项来自外部议题"],
  ["plan_invalid", "已保存计划不符合预期"],
  ["unavailable", "暂无法核对"],
]);

/** 只消费同一交接已知后续行的检查结果，不从缺失行或位置推断任何状态。 */
function remainingMatches(inspection: GoalHandoffInspection, current: GoalHandoffRemainingView): boolean {
  const { preview, items } = inspection.progress;
  const offset = preview.accepted_prefix + 1;
  const tail = items.slice(offset);
  return current.sequence_digest === preview.sequence_digest && current.current_task_id === preview.task_id &&
    current.current_status === preview.status && current.total === preview.total && current.accepted_prefix === preview.accepted_prefix &&
    Array.isArray(current.remaining_plan_checks) && tail.length === preview.total - offset &&
    current.remaining_plan_checks.length === tail.length && current.remaining_plan_checks.every((row, i) => {
      const item = tail[i];
      return row.position === offset + i + 1 && item.position === row.position && item.status === "not_evaluated" &&
        item.task_id === row.task_id && item.criterion_id === row.criterion_id && remainingObservations.has(row.observation);
    });
}

/** 宿主已核验的当前待对账项，只用于定位任务详情。 */
export interface GoalReconcileTarget {
  taskId: string;
  workflowId: string;
  stepId: string;
  runId: string;
}

/** 选取文件后仅在用户确认时读取。换文件或工作区后作废此前请求。 */
export default function GoalHandoffPanel({ workspace, onInspectReconcile, onResetReconcile }: {
  workspace: string;
  onInspectReconcile?: (target: GoalReconcileTarget) => void;
  onResetReconcile?: () => void;
}) {
  const [file, setFile] = useState<File | null>(null);
  const [view, setView] = useState<GoalHandoffInspection | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [verification, setVerification] = useState<{ workspace: string; handoff: string } | null>(null);
  const verifiedHandoff = verification?.workspace === workspace ? verification.handoff : "";
  const [remaining, setRemaining] = useState<GoalHandoffRemainingView["remaining_plan_checks"] | null>(null);
  const [remainingError, setRemainingError] = useState("");
  const [remainingBusy, setRemainingBusy] = useState(false);
  const [budget, setBudget] = useState("");
  const [draft, setDraft] = useState<GoalBatchDraftView | null>(null);
  const [draftError, setDraftError] = useState("");
  const [draftBusy, setDraftBusy] = useState(false);
  const generation = useRef(0);
  useEffect(() => () => { generation.current++; }, [workspace]);

  function clearDraft() {
    setDraft(null);
    setDraftError("");
    setDraftBusy(false);
  }

  function clearRemaining() {
    setRemaining(null);
    setRemainingError("");
    setRemainingBusy(false);
  }

  function select(next: File | null) {
    generation.current++;
    onResetReconcile?.();
    setView(null);
    setBusy(false);
    setVerification(null);
    setBudget("");
    clearDraft();
    clearRemaining();
    const invalid = next !== null && (next.size === 0 || next.size > maxHandoffBytes);
    setError(invalid ? "交接文件必须是非空 JSON，且不超过 16 KiB。" : "");
    setFile(invalid ? null : next);
  }

  async function inspect() {
    if (!file || !workspace || busy) return;
    const id = ++generation.current;
    onResetReconcile?.();
    setBusy(true);
    setView(null);
    setError("");
    setVerification(null);
    setBudget("");
    clearDraft();
    clearRemaining();
    try {
      const handoff = new TextDecoder("utf-8", { fatal: true }).decode(await file.arrayBuffer());
      if (id !== generation.current) return;
      const result = await desktop.inspectGoalHandoff({ workspace, handoff });
      if (id === generation.current) {
        setVerification({ workspace, handoff });
        setView(result);
      }
    } catch {
      if (id === generation.current) setError("未能核验。请确认文件由当前工作区和状态目录导出、任务修订仍有效，并已连接真实 Studio 后端。");
    } finally {
      if (id === generation.current) setBusy(false);
    }
  }

  const preview = view?.progress.preview;
  const canCheckRemaining = desktop.nativeGoalRemainingCheckAvailable?.() === true && verifiedHandoff !== "" &&
    preview?.review_only === true && !!preview.sequence_digest && !!preview.task_id &&
    (preview.status === "review_required" || preview.status === "blocked") && preview.total > preview.accepted_prefix + 1 &&
    view?.progress.items[preview.accepted_prefix]?.blocker?.reason !== "request_budget_requires_no_async_delegation";
  const canDraft = desktop.nativeGoalDraftAvailable() && verifiedHandoff !== "" &&
    preview?.status === "listed_tasks_accepted" && (view?.coverage.uncovered_required_criteria ?? 0) > 0;
  const validBudget = /^[1-9][0-9]{0,19}$/.test(budget) && (budget.length < 20 || budget <= "18446744073709551615");

  async function inspectDraft() {
    if (!canDraft || !validBudget || draftBusy || busy) return;
    const id = ++generation.current;
    setDraft(null);
    setDraftError("");
    setDraftBusy(true);
    try {
      const result = await desktop.previewGoalBatchDraft({ workspace, handoff: verifiedHandoff, proposed_max_model_requests: budget });
      if (id !== generation.current) return;
      if (result.review_only !== true) {
        setDraftError("后端未返回可验证的只读草案。");
        return;
      }
      setDraft(result);
    } catch {
      if (id === generation.current) setDraftError("未能生成草案。请重新核验同一工作区的交接或检查运行环境。");
    } finally {
      if (id === generation.current) setDraftBusy(false);
    }
  }

  async function inspectRemaining() {
    if (!view || !canCheckRemaining || busy || remainingBusy) return;
    const id = ++generation.current;
    setRemaining(null);
    setRemainingError("");
    setRemainingBusy(true);
    const discard = () => {
      setView(null);
      setVerification(null);
      onResetReconcile?.();
      setRemainingError("无法按上次进度核对后续计划，请先重新读取交接。");
    };
    try {
      const checked = await desktop.checkGoalHandoffRemaining({ workspace, handoff: verifiedHandoff });
      if (id !== generation.current) return;
      if (!remainingMatches(view, checked)) {
        discard();
        return;
      }
      setRemaining(checked.remaining_plan_checks);
    } catch {
      if (id === generation.current) discard();
    } finally {
      if (id === generation.current) setRemainingBusy(false);
    }
  }

  return (
    <details className="wb-wf-history-record">
      <summary>目标任务与验收标准</summary>
      <p>选取由 <code>cairn task export-goal-handoff</code> 导出的 JSON。只核验当前工作区的记录，不启动或批准任务。</p>
      <label>目标交接文件 <input type="file" accept=".json,application/json" onChange={(event) => select(event.currentTarget.files?.[0] ?? null)} /></label>
      <button type="button" disabled={!file || !workspace} aria-disabled={busy || undefined} onClick={() => void inspect()}>{busy ? "正在核验…" : view ? "重新核验" : "读取进度"}</button>
      <p role="status" aria-atomic="true" className={preview ? undefined : "wb-sr-only"}>
        {busy ? "正在核验目标交接文件。" : preview ? `${statuses[preview.status] ?? preview.status}；连续已验收 ${preview.accepted_prefix}/${preview.total} 项。不代表目标已验收。` : ""}
      </p>
      {error && <p role="alert">{error}</p>}
      {view && <GoalFacts view={view} onInspectReconcile={onInspectReconcile} />}
      {canCheckRemaining && <section aria-label="后续计划锚点">
        <button type="button" disabled={remainingBusy || busy} onClick={() => void inspectRemaining()}>
          {remainingBusy ? "正在核对后续计划…" : "核对后续冻结计划"}
        </button>
        <p role="status" aria-atomic="true" className={remainingBusy || remaining ? undefined : "wb-sr-only"}>
          {remainingBusy ? "正在核对后续冻结计划。" : remaining ? `本次核对返回 ${remaining.length} 项后续计划锚点。` : ""}
        </p>
        {remaining && <>
          <p>仅核对本次读取的后续计划；不表示可运行、任务已验收或整批状态同时有效。</p>
          <ol start={remaining[0]?.position}>{remaining.map((item) => <li key={item.position}>
            <code>{item.task_id}</code> · {item.criterion_id} · {remainingObservations.get(item.observation)}
          </li>)}</ol>
        </>}
      </section>}
      {remainingError && <p role="alert">{remainingError}</p>}
      {canDraft && <section className="wb-wf-history-record" aria-label="下一批任务草案">
        <h3>下一批任务草案</h3>
        <p>最多列出 8 个未覆盖的必需标准。预算仅作建议，不会创建任务、批准或执行。</p>
        <label>每项建议请求上限 <input type="text" inputMode="numeric" maxLength={20} value={budget} disabled={draftBusy}
          onChange={(event) => { setBudget(event.currentTarget.value); clearDraft(); }} /></label>
        <button type="button" disabled={!validBudget || draftBusy} onClick={() => void inspectDraft()}>
          {draftBusy ? "正在核验…" : "生成只读草案"}
        </button>
        <p role="status" aria-atomic="true" className={draftBusy || draft ? undefined : "wb-sr-only"}>
          {draftBusy ? "正在重验交接。" : draft ? (draft.items.length > 0 ? "已核验前 " + draft.accepted_prefix + " 项；" + draft.items.length + " 条草案待人工复核。" : "没有需要续批的必需标准。") : ""}
        </p>
        {draftError && <p role="alert">{draftError}</p>}
        {draft && draft.items.length > 0 && <ol>{draft.items.map((item) => <li key={item.criterion_id}>
          <strong>{item.criterion_id}：{item.statement}</strong>
          <dl>
            <dt>任务</dt><dd>{item.goal}</dd>
            <dt>交付证据</dt><dd>{item.deliverable}</dd>
            <dt>停止条件</dt><dd>{item.stop_condition}</dd>
            <dt>建议请求上限</dt><dd>{item.proposed_max_model_requests}</dd>
          </dl>
          {item.missing_checks && item.missing_checks.length > 0 && <p>未配置检查：{item.missing_checks.join("、")}。请先核对配置。</p>}
        </li>)}</ol>}
      </section>}
    </details>
  );
}

/** 清单子任务验收不等于整个目标达成；不对后续未读取项推断状态。 */
export function GoalFacts({ view: { progress, coverage }, onInspectReconcile }: {
  view: GoalHandoffInspection;
  onInspectReconcile?: (target: GoalReconcileTarget) => void;
}) {
  const p = progress.preview;
  const current = p.review_only === true && p.status === "blocked" && p.task_id
    ? progress.items.find((item) => item.position === p.accepted_prefix + 1 && item.task_id === p.task_id && item.status === "blocked")
    : undefined;
  const blocker = current?.blocker;
  const pending = blocker?.next_review;
  const target = current && blocker?.reason === "workflow_requires_follow_up" && blocker.workflow_id &&
    pending?.kind === "inspect_pending_reconcile" && pending.step_id && pending.run_id
    ? { taskId: current.task_id, workflowId: blocker.workflow_id, stepId: pending.step_id, runId: pending.run_id }
    : undefined;
  return (
    <section aria-label="目标核验结果">
      <h3>目标 <code>{p.goal_task_id}</code> · 修订 {p.goal_revision}</h3>
      <ol aria-label="有序子任务">
        {progress.items.map((item) => <li key={item.position}>
          <code>{item.task_id}</code> · {item.criterion_id} · {statuses[item.status] ?? item.status}
          {item.blocker && <div>{reasons[item.blocker.reason] ?? item.blocker.reason}（任务状态：{item.blocker.task_state}）
            {item.blocker.workflow_id && <> · 工作流 <code>{item.blocker.workflow_id}</code></>}
            {item.status === "blocked" && item.blocker.next_review && reviewHints.has(item.blocker.next_review.kind) && <p>
              <strong>下一步复查：</strong>{reviewHints.get(item.blocker.next_review.kind)}
              {item.blocker.next_review.step_id && <> 步骤：<code>{item.blocker.next_review.step_id}</code>。</>}
              {item.blocker.next_review.run_id && <> 运行：<code>{item.blocker.next_review.run_id}</code>。</>}
            </p>}
            {item === current && target && onInspectReconcile && (
              <button type="button" className="wb-ghost" onClick={() => onInspectReconcile(target)}>查看关联运行当前记录</button>
            )}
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
