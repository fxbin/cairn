/**
 * [INPUT]: 工作区、Task ID 和同一 App 的只读任务上下文。
 * [OUTPUT]: 显式展开时读取同一任务摘要，并将已核验 Run 链接到原会话。
 * [POS]: 工作流任务卡或 Task Center 的复用面板。
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 * Author: fxbin
 */
import { useEffect, useRef, useState } from "react";
import { desktop } from "../desktop/client";
import type { TaskContextResponse } from "../desktop/types";

interface TaskContextPanelProps {
  workspace: string;
  taskId: string;
  onOpenRun?: (runId: string) => void;
}

type ContextState = { view: TaskContextResponse } | { error: string } | null;

/** 显式展开后才读取，并忽略已离开工作区或任务后的回执。 */
export function TaskContextPanel(props: TaskContextPanelProps) {
  return <ScopedTaskContext key={JSON.stringify([props.workspace, props.taskId])} {...props} />;
}

/** 任务或工作区变化后保持折叠，只有明确展开才读取新上下文。 */
function ScopedTaskContext({ workspace, taskId, onOpenRun }: TaskContextPanelProps) {
  const [open, setOpen] = useState(false);
  const [state, setState] = useState<ContextState>(null);
  const [retry, setRetry] = useState(0);
  const readEpoch = useRef(0);
  useEffect(() => {
    if (!open) return;
    let live = true;
    const epoch = readEpoch.current;
    const current = () => live && readEpoch.current === epoch;
    setState(null);
    void desktop.taskContext({ workspace, task_id: taskId }).then(
      (view) => {
        if (!current()) return;
        if (!view?.context || !("task_id" in view.context) || view.context.task_id !== taskId || typeof view.summary !== "string") {
          setState({ error: "无法核对任务上下文的身份。请重新读取。" });
          return;
        }
        setState({ view });
      },
      (error: unknown) => {
        if (current()) setState({ error: error instanceof Error ? error.message : String(error) });
      },
    );
    return () => { live = false; };
  }, [open, retry, taskId, workspace]);

  const view = state && "view" in state ? state.view : null;
  const runs = view?.context.runs;
  const verifiedRuns = runs?.status === "known" && Array.isArray(runs.value)
    ? runs.value.filter((run) => run && typeof run.run_id === "string" && run.run_id.trim() === run.run_id &&
        run.run_id.length > 0 && typeof run.role === "string" && run.role.trim().length > 0)
    : [];
  return (
    <details open={open} onToggle={(event) => {
      const nextOpen = event.currentTarget.open;
      if (nextOpen === open) return;
      readEpoch.current += 1;
      setState(null);
      setOpen(nextOpen);
    }}>
      <summary>任务上下文</summary>
      {open && !state && <p role="status">正在读取任务上下文</p>}
      {open && state && "error" in state && <p role="alert">{state.error}</p>}
      {open && view && (
        <>
          <pre style={{ whiteSpace: "pre-wrap", overflowWrap: "anywhere" }}>{view.summary}</pre>
          {onOpenRun && verifiedRuns.map((run) => (
            <button key={run.run_id} type="button" className="wb-secondary" onClick={() => onOpenRun(run.run_id)}>
              查看 {run.role} · {run.run_id}
            </button>
          ))}
        </>
      )}
      {open && state && <button type="button" className="wb-secondary" onClick={() => { readEpoch.current += 1; setState(null); setRetry((value) => value + 1); }}>重新读取</button>}
    </details>
  );
}
