/**
 * [INPUT]: 工作区、Task ID 和同一 App 的只读任务上下文。
 * [OUTPUT]: 展开时读取摘要，并将已核验 Run 链接到原会话。
 * [POS]: 工作流任务卡或 Task Center 的复用面板。
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 * Author: fxbin
 */
import { useEffect, useState } from "react";
import { desktop } from "../desktop/client";
import type { TaskContextResponse } from "../desktop/types";

interface TaskContextPanelProps {
  workspace: string;
  taskId: string;
  onOpenRun?: (runId: string) => void;
}

type ContextState = { view: TaskContextResponse } | { error: string } | null;

/** 显式展开后才读取，并忽略已离开工作区或任务后的回执。 */
export function TaskContextPanel({ workspace, taskId, onOpenRun }: TaskContextPanelProps) {
  const [open, setOpen] = useState(false);
  const [state, setState] = useState<ContextState>(null);
  const [retry, setRetry] = useState(0);
  useEffect(() => {
    if (!open) return;
    let live = true;
    setState(null);
    void desktop.taskContext({ workspace, task_id: taskId }).then(
      (view) => { if (live) setState({ view }); },
      (error: unknown) => {
        if (live) setState({ error: error instanceof Error ? error.message : String(error) });
      },
    );
    return () => { live = false; };
  }, [open, retry, taskId, workspace]);

  const view = state && "view" in state ? state.view : null;
  const runs = view?.context.runs;
  return (
    <details open={open} onToggle={(event) => setOpen(event.currentTarget.open)}>
      <summary>任务上下文</summary>
      {open && !state && <p role="status">正在读取任务上下文</p>}
      {open && state && "error" in state && <p role="alert">{state.error}</p>}
      {open && view && (
        <>
          <pre style={{ whiteSpace: "pre-wrap", overflowWrap: "anywhere" }}>{view.summary}</pre>
          {onOpenRun && runs?.status === "known" && runs.value?.map((run) => (
            <button key={run.run_id} type="button" className="wb-secondary" onClick={() => onOpenRun(run.run_id)}>
              查看 {run.role} · {run.run_id}
            </button>
          ))}
        </>
      )}
      {open && state && <button type="button" className="wb-secondary" onClick={() => setRetry((value) => value + 1)}>重新读取</button>}
    </details>
  );
}
