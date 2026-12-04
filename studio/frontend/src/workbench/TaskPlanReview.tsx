/**
 * [INPUT]: 任务中心已确认的工作区、Task ID 和修订。
 * [OUTPUT]: 展示确定性计划与验收项，提醒仅为未保存的预览。
 * [POS]: 只读交互，无 Provider、保存、启动或审批动作。
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 * Author: fxbin
 */
import { useEffect, useState } from "react";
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
function Preview({ workspace, taskId, revision }: TaskPlanReviewProps) {
  const [plan, setPlan] = useState<TaskPlanPreviewView | null>(null);
  const [failed, setFailed] = useState(false);
  useEffect(() => {
    let current = true;
    void desktop.previewTaskPlan({ workspace, task_id: taskId, task_revision: revision }).then(
      (result) => {
        if (!current) return;
        if (result.task_id !== taskId || result.task_revision !== revision) setFailed(true);
        else setPlan(result);
      },
      () => { if (current) setFailed(true); },
    );
    return () => { current = false; };
  }, [workspace, taskId, revision]);

  if (failed) return <p role="alert">无法预览当前任务计划。请刷新任务后重试。</p>;
  if (!plan) return <p role="status">正在生成计划预览…</p>;

  const criteria = plan.definition.verification?.criteria ?? [];
  return (
    <section aria-label="只读计划预览">
      <p>此预览由当前任务生成，不调用模型、不保存，也不会开始执行。</p>
      <p>任务修订 {plan.task_revision} · 提议模板修订 {plan.definition.revision}</p>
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
    </section>
  );
}
