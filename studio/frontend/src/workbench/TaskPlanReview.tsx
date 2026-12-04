/**
 * [INPUT]: 任务中心已确认的工作区、Task ID 和修订。
 * [OUTPUT]: 展示确定性计划与验收项，允许用户显式保存已审阅草案。
 * [POS]: 保存仅写草案，不调用 Provider、不启动运行。
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 * Author: fxbin
 */
import { useEffect, useRef, useState } from "react";
import PlannerCandidateReview from "./PlannerCandidateReview";
import type { RecurringTaskTarget } from "./RecurringAutomationPanel";
import SavedTaskPlanReview from "./SavedTaskPlanReview";
import { desktop } from "../desktop/client";
import type { TaskPlanPreviewView } from "../desktop/types";

const stepLabels: Record<string, string> = {
  execute: "执行任务",
  verify: "程序验证",
  review: "独立复核",
  accept: "人工验收",
};

interface TaskPlanReviewProps {
  workspace: string;
  taskId: string;
  revision: number;
  onOpenRecurringTask: (target: RecurringTaskTarget) => void;
}

/** 只有用户展开时才读取计划，任务切换后丢弃旧读取。 */
export default function TaskPlanReview(props: TaskPlanReviewProps) {
  const [open, setOpen] = useState(false);
  return (
    <details onToggle={(event) => setOpen(event.currentTarget.open)}>
      <summary>审阅任务计划预览</summary>
      {open && <Preview {...props} />}
    </details>
  );
}

/** 读取已观察修订的预览，明确区分提议步骤和验收结果。 */
function Preview({ workspace, taskId, revision, onOpenRecurringTask }: TaskPlanReviewProps) {
  const [plan, setPlan] = useState<TaskPlanPreviewView | null>(null);
  const [failed, setFailed] = useState(false);
  const [saveStatus, setSaveStatus] = useState<"idle" | "pending" | "saved" | "unknown">("idle");
  const submission = useRef(false);
  const visible = useRef(false);
  useEffect(() => {
    let current = true;
    visible.current = true;
    void desktop.previewTaskPlan({ workspace, task_id: taskId, task_revision: revision }).then(
      (result) => {
        if (!current) return;
        if (result.task_id !== taskId || result.task_revision !== revision) setFailed(true);
        else setPlan(result);
      },
      () => { if (current) setFailed(true); },
    );
    return () => { current = false; visible.current = false; };
  }, [workspace, taskId, revision]);

  if (failed) return <p role="alert">无法预览当前任务计划。请刷新任务后重试。</p>;
  if (!plan) return <p role="status">正在生成计划预览…</p>;

  const saveReviewed = async () => {
    if (submission.current || saveStatus !== "idle") return;
    submission.current = true;
    setSaveStatus("pending");
    try {
      const receipt = await desktop.saveReviewedTaskPlan({
        workspace, task_id: taskId, task_revision: plan.task_revision,
        expected_definition_revision: plan.expected_definition_revision, digest: plan.digest,
      });
      if (visible.current) {
        setSaveStatus(receipt.task_id === taskId && receipt.definition_revision === plan.definition.revision ? "saved" : "unknown");
      }
    } catch {
      if (visible.current) setSaveStatus("unknown");
    }
  };

  const criteria = plan.definition.verification?.criteria ?? [];
  const savedRevision = saveStatus === "saved" ? plan.definition.revision : plan.expected_definition_revision;
  return (
    <section aria-label="任务计划审阅">
      <p>查看预览不会写入。保存只记录草案，不会调用模型或开始执行。</p>
      <p>任务修订 {plan.task_revision} · 已保存模板修订 {plan.expected_definition_revision || "无"} · 提议修订 {plan.definition.revision}</p>
      <ol aria-label="计划步骤">
        {plan.definition.nodes.map((step) => (
          <li key={step.id}>
            <strong>{stepLabels[step.kind] ?? step.kind}</strong>
            {step.inputs?.length ? <p>依赖步骤：{step.inputs.join("、")}</p> : null}
            {step.prompt && <p style={{ whiteSpace: "pre-wrap" }}>{step.prompt}</p>}
          </li>
        ))}
      </ol>
      {criteria.length > 0
        ? <ul aria-label="程序验收条件">{criteria.map((criterion) => (
            <li key={criterion.id}>{criterion.statement}（{criterion.required ? "必需" : "可选"}{criterion.checks?.length ? `；检查：${criterion.checks.join("、")}` : ""}）</li>
          ))}</ul>
        : <p>此任务没有结构化程序检查，仍需人工验收。</p>}
      {saveStatus === "idle" && (
        <PlannerCandidateReview key={plan.digest} workspace={workspace} taskId={taskId} revision={revision} baseline={plan.digest} />
      )}
      {saveStatus === "saved" ? <p role="status">已保存草案修订 {plan.definition.revision}，未启动任务。</p>
        : saveStatus === "unknown" ? <p role="alert">保存未获确认。请合上并重新打开审阅，核对最新已保存修订后再决定是否保存。</p>
          : <button type="button" className="wb-secondary" disabled={saveStatus === "pending"}
              onClick={() => void saveReviewed()}>
              {saveStatus === "pending" ? "正在保存草案…" : "保存此审阅草案"}
            </button>}
      {savedRevision > 0 && saveStatus !== "pending" && saveStatus !== "unknown" && (
        <SavedTaskPlanReview key={savedRevision} workspace={workspace} taskId={taskId} taskRevision={revision} definitionRevision={savedRevision} onOpenRecurringTask={onOpenRecurringTask} />
      )}
    </section>
  );
}
