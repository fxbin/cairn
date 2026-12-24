/**
 * [INPUT]: 用户选择的已保存计划及 Task 修订。
 * [OUTPUT]: 实际保存的草案、精确冻结限额及当前执行前置检查；折叠时保留准备回执。
 * [POS]: 只读核验后可显式准备；准备不启动执行。
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 * Author: fxbin
 */
import { useEffect, useRef, useState } from "react";
import { desktop } from "../desktop/client";
import RecurringAutomationPanel, { type RecurringTaskTarget } from "./RecurringAutomationPanel";
import type { SavedTaskPlanReviewView } from "../desktop/types";

export type PlanReviewOperation = "save" | "prepare";
export interface PlanReviewGate {
  pending: PlanReviewOperation | null;
  preparationSettled: boolean;
  begin: (kind: PlanReviewOperation) => symbol | null;
  finish: (token: symbol) => void;
}

interface SavedPlanProps {
  gate: PlanReviewGate;
  workspace: string;
  taskId: string;
  taskRevision: number;
  definitionRevision: number;
  onOpenRecurringTask: (target: RecurringTaskTarget) => void;
}

/** 展开查询确切修订；关闭不丢失已发送的准备操作或待任务回读的回执。 */
export default function SavedTaskPlanReview(props: SavedPlanProps) {
  const [open, setOpen] = useState(false);
  return (
    <details onToggle={(event) => setOpen(event.currentTarget.open)}>
      <summary>核对已保存草案及执行前置条件</summary>
      {(open || props.gate.pending === "prepare" || props.gate.preparationSettled) && <SavedPlanFacts {...props} />}
    </details>
  );
}

/** 展示已验证草案的实际内容，前置检查只反映读取时的状态。 */
function SavedPlanFacts({ workspace, taskId, taskRevision, definitionRevision, onOpenRecurringTask, gate }: SavedPlanProps) {
  const [view, setView] = useState<SavedTaskPlanReviewView | null>(null);
  const [failed, setFailed] = useState(false);
  const [prepare, setPrepare] = useState<"idle" | "submitting" | "recorded" | "unconfirmed">("idle");
  const submission = useRef(false);
  const visible = useRef(false);
  useEffect(() => {
    let current = true;
    visible.current = true;
    void desktop.readSavedTaskPlanReview({
      workspace, task_id: taskId, task_revision: taskRevision, definition_revision: definitionRevision,
    }).then(
      (response) => {
        if (!current) return;
        if (response.plan.task_id !== taskId || response.plan.task_revision !== taskRevision ||
            response.plan.definition.revision !== definitionRevision) setFailed(true);
        else setView(response);
      },
      () => { if (current) setFailed(true); },
    );
    return () => { current = false; visible.current = false; };
  }, [workspace, taskId, taskRevision, definitionRevision]);

  if (failed) return <p role="alert">无法核验此草案版本。请重新打开计划预览，核对任务和最新已保存修订。</p>;
  if (!view) return <p role="status">正在核对已保存草案…</p>;
  const prepareReviewed = async () => {
    if (!view.ready || !view.config_fingerprint || submission.current || prepare !== "idle") return;
    const token = gate.begin("prepare");
    if (!token) return;
    submission.current = true;
    setPrepare("submitting");
    try {
      const receipt = await desktop.prepareReviewedTaskPlan({
        workspace, task_id: taskId, task_revision: taskRevision, definition_revision: definitionRevision,
        digest: view.plan.digest, config_fingerprint: view.config_fingerprint,
      });
      if (visible.current) setPrepare(receipt.task_id === taskId && receipt.definition_revision === definitionRevision &&
        typeof receipt.workflow_id === "string" && receipt.workflow_id.trim() === receipt.workflow_id && receipt.workflow_id.length > 0 ? "recorded" : "unconfirmed");
    } catch {
      if (visible.current) setPrepare("unconfirmed");
    } finally {
      gate.finish(token);
    }
  };

  return (
    <section aria-label="已保存计划事实">
      <p>已核验草案修订 {definitionRevision}。核验本身不准备或启动任务。</p>
      {view.frozen_limit !== undefined && <p>已冻结请求上限：{view.frozen_limit === "0" ? "无独立请求上限" : `${view.frozen_limit} 次`}。有限计划仍需独立单次审阅流程。</p>}
      <p>{view.ready ? "当前执行前置检查通过。" : view.reason === "structured_acceptance_required" ?
        "执行前还需要结构化验收条件。" : "当前工作区配置或运行前置条件未通过核验。"}</p>
      <ol aria-label="已保存草案步骤">
        {view.plan.definition.nodes.map((node) => (
          <li key={node.id}>
            <strong>{node.id}</strong>
            {node.prompt && <p style={{ whiteSpace: "pre-wrap" }}>{node.prompt}</p>}
          </li>
        ))}
      </ol>
      <RecurringAutomationPanel
        key={JSON.stringify([workspace, taskId, taskRevision, definitionRevision])}
        workspace={workspace} taskId={taskId} taskRevision={taskRevision}
        definitionRevision={definitionRevision} planDigest={view.plan.digest} ready={view.ready && gate.pending === null && !gate.preparationSettled && prepare === "idle"}
        onOpenTask={onOpenRecurringTask}
      />
      {view.ready && view.config_fingerprint && (
        prepare === "recorded" ? <p role="status">已记录准备状态。这一步没有启动任务，请刷新任务核对绑定。</p>
          : prepare === "unconfirmed" ? <p role="alert">准备状态未获确认。请刷新任务，核对是否已记录工作流绑定。</p>
            : <button type="button" className="wb-secondary" disabled={prepare==="submitting" || gate.pending !== null || gate.preparationSettled} onClick={() => void prepareReviewed()}>
                {prepare === "submitting" ? "正在记录准备状态…" : "准备此计划（不启动）"}
              </button>
      )}
    </section>
  );
}
