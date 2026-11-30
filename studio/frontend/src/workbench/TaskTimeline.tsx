/**
 * [INPUT]: Task Center 的工作区、任务标识和 Wails 时间线分页。
 * [OUTPUT]: 显示事件、来源缺口及原始运行与验证入口。
 * [POS]: 展开后只读查询。翻页保留旧记录并忽略失效请求。
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 * Author: fxbin
 */
import { useEffect, useState } from "react";
import { desktop } from "../desktop/client";
import { runTimelineLabel } from "../desktop/timeline";
import type { TaskTimelinePage } from "../desktop/types";

const labels: Record<string, string> = {
  task_created: "创建任务",
  task_assigned: "分配运行",
  task_accepted: "验收任务",
  workflow_run_created: "冻结工作流计划",
  workflow_step_started: "开始步骤尝试",
  workflow_step_finished: "记录步骤结果",
  workflow_gate_decided: "人工门决定",
  workflow_paused: "暂停工作流",
  workflow_continued: "继续工作流",
  workflow_retry_authorized: "授权返工或重试",
  workflow_run_finished: "结束工作流",
};

const states: Record<string, string> = {
  succeeded: "成功",
  failed: "失败",
  uncertain: "结果未知",
  cancelled: "取消",
  completed: "完成",
  passed: "通过",
  approve: "通过",
  reject: "拒绝",
};

const sources = { task: "任务", workflow: "工作流", run: "运行" };

const gapLabels: Record<string, string> = {
  binding_not_attached: "工作流尚未挂接",
  binding_mismatch: "绑定身份不匹配",
  workflow_missing: "工作流未找到",
  workflow_chain_invalid: "工作流事件链无法核验",
  definition_mismatch: "冻结定义无法核验",
  journal_unavailable: "运行日志不可用",
  journal_chain_invalid: "运行日志无法核验",
  run_missing: "尚未找到绑定运行",
  completion_anchor_mismatch: "验收证据无法核验",
};

interface TaskTimelineProps {
  workspace: string;
  taskId: string;
  onOpenRun: (runId: string) => void;
  onOpenEvidence: (runId: string) => void;
}

/** 通过同一工作区和任务身份续读时间线。刷新时从最新记录重新开始。 */
export function TaskTimeline({ workspace, taskId, onOpenRun, onOpenEvidence }: TaskTimelineProps) {
  const [open, setOpen] = useState(false);
  const [page, setPage] = useState<TaskTimelinePage | null>(null);
  const [request, setRequest] = useState({ cursor: "", version: 0 });
  const [busy, setBusy] = useState(true);
  const [readError, setReadError] = useState(false);

  useEffect(() => {
    if (!open) return;
    let live = true;
    setBusy(true);
    setReadError(false);
    void desktop.taskTimeline({ workspace, task_id: taskId, cursor: request.cursor }).then(
      (value) => {
        if (!live) return;
        setPage((prior) => {
          if (!request.cursor || !prior) return value;
          const blocked = new Set(value.gaps.map(({ source }) => source));
          const kept = prior.entries.filter((entry) =>
            !(entry.run_id && blocked.has(entry.run_id)) &&
            !(entry.source === "run" && blocked.has("run_journal")) &&
            !(entry.workflow_id && blocked.has(entry.workflow_id)) &&
            !(entry.kind === "task_accepted" && blocked.has(taskId)));
          const seen = new Set(kept.map((entry) => entry.id));
          return { ...value, entries: [...kept, ...value.entries.filter((entry) => !seen.has(entry.id))] };
        });
        setBusy(false);
      },
      () => { if (live) { setPage(null); setReadError(true); setBusy(false); } },
    );
    return () => { live = false; };
  }, [open, workspace, taskId, request]);

  const read = (cursor = "") => {
    setBusy(true);
    setReadError(false);
    if (!cursor) setPage(null);
    setRequest((previous) => ({ cursor, version: previous.version + 1 }));
  };

  return (
    <details open={open} onToggle={(event) => {
      const expanded = event.currentTarget.open;
      if (expanded && !open) read();
      setOpen(expanded);
    }}>
      <summary>任务时间线</summary>
      {open && busy && <p role="status">正在读取任务时间线</p>}
      {open && readError && <p role="alert">无法读取任务时间线。请从最新记录重新读取。</p>}
      {open && page && (
        <>
          {page.gaps.length > 0 && (
            <div role="status">
              <p>部分来源暂不可核验。</p>
              <ul>{page.gaps.map(({ source, reason }) => (
                <li key={source + ":" + reason}>{gapLabels[reason] ?? reason} · <code>{source}</code></li>
              ))}</ul>
            </div>
          )}
          <ol aria-label="任务事件" style={{ overflowWrap: "anywhere" }}>
            {page.entries.map((entry) => (
              <li key={entry.id}>
                <div>
                  <strong>{entry.source === "run" ? runTimelineLabel(entry.kind) : (labels[entry.kind] ?? entry.kind)}</strong>
                  {" · "}<time dateTime={entry.at}>{new Date(entry.at).toLocaleString()}</time>
                  {" · "}{sources[entry.source]} #{entry.sequence}
                  {entry.step && <> · {entry.step}{entry.attempt ? " #" + entry.attempt : ""}</>}
                  {entry.state && <> · {entry.kind === "verification_finished" && "回执记录"}{states[entry.state] ?? entry.state}</>}
                </div>
                {entry.workflow_id && entry.kind === "workflow_run_created" && <div>工作流 <code>{entry.workflow_id}</code></div>}
                {entry.session_id && <div>会话 <code>{entry.session_id}</code></div>}
                {entry.operation_id && <div>操作 <code>{entry.operation_id}</code></div>}
                {entry.artifact_sha256 && <div>制品引用 <code>{entry.artifact_sha256}</code></div>}
                {entry.run_id && (
                  <button type="button" className="wb-ghost" onClick={() => onOpenRun(entry.run_id!)}>
                    查看运行 · {entry.run_id}
                  </button>
                )}
                {entry.run_id && (entry.kind === "verification_finished" || entry.kind === "task_accepted") && (
                  <button type="button" className="wb-ghost" onClick={() => onOpenEvidence(entry.run_id!)}>
                    {entry.kind === "task_accepted" ? "查看原验收运行的证据" : "查看运行验证证据"}
                  </button>
                )}
              </li>
            ))}
          </ol>
        </>
      )}
      {open && (
        <div className="wb-wf-history-actions">
          <button type="button" disabled={busy} onClick={() => read()}>重新读取</button>
          {page?.next_cursor && !readError && (
            <button type="button" disabled={busy} onClick={() => read(page.next_cursor)}>读取更早记录</button>
          )}
        </div>
      )}
    </details>
  );
}
