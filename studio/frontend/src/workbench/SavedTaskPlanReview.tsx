/**
 * [INPUT]: 用户选择的已保存计划及 Task 修订。
 * [OUTPUT]: 实际保存的草案，以及是否满足当前执行前置检查。
 * [POS]: 只读核验，不准备工作流或发起执行。
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 * Author: fxbin
 */
import { useEffect, useState } from "react";
import { desktop } from "../desktop/client";
import type { SavedTaskPlanReviewView } from "../desktop/types";

interface SavedPlanProps {
  workspace: string;
  taskId: string;
  taskRevision: number;
  definitionRevision: number;
}

/** 展开时查询已保存的准确修订，关闭后不再接收结果。 */
export default function SavedTaskPlanReview(props: SavedPlanProps) {
  const [open, setOpen] = useState(false);
  return (
    <details onToggle={(event) => setOpen(event.currentTarget.open)}>
      <summary>核对已保存草案及执行前置条件</summary>
      {open && <SavedPlanFacts {...props} />}
    </details>
  );
}

/** 展示已验证草案的实际内容，前置检查只反映读取时的状态。 */
function SavedPlanFacts({ workspace, taskId, taskRevision, definitionRevision }: SavedPlanProps) {
  const [view, setView] = useState<SavedTaskPlanReviewView | null>(null);
  const [failed, setFailed] = useState(false);
  useEffect(() => {
    let current = true;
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
    return () => { current = false; };
  }, [workspace, taskId, taskRevision, definitionRevision]);

  if (failed) return <p role="alert">无法核验此草案版本。请重新打开计划预览，核对任务和最新已保存修订。</p>;
  if (!view) return <p role="status">正在核对已保存草案…</p>;
  return (
    <section aria-label="已保存计划事实">
      <p>已核验草案修订 {definitionRevision}，仍未准备或启动任务。</p>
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
    </section>
  );
}
