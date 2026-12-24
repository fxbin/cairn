/**
 * [INPUT]: Task Center 的工作区、任务标识和 Wails 时间线分页。
 * [OUTPUT]: 显示事件、来源缺口及原始运行与验证入口。
 * [POS]: 展开后只读查询。续页失败保留上次成功记录；来源恢复时须从最新重读，避免漏掉较新事件。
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
  onOpenEvidence: (runId: string, keyboard: boolean) => void;
}

/** 按工作区与任务身份隔离时间线及其只读请求。 */
export function TaskTimeline(props: TaskTimelineProps) {
  return <TaskTimelineReader key={JSON.stringify([props.workspace, props.taskId])} {...props} />;
}

/** 续页使用已读取的原游标；手动刷新时从最新记录重新开始。 */
function TaskTimelineReader({ workspace, taskId, onOpenRun, onOpenEvidence }: TaskTimelineProps) {
  const [open, setOpen] = useState(false);
  const [page, setPage] = useState<TaskTimelinePage | null>(null);
  const [request, setRequest] = useState({ cursor: "", version: 0, gaps: [] as string[] });
  const [busy, setBusy] = useState(true);
  const [readError, setReadError] = useState<"latest" | "older" | "prefix" | null>(null);

  useEffect(() => {
    if (!open) return;
    let live = true;
    setBusy(true);
    void desktop.taskTimeline({ workspace, task_id: taskId, cursor: request.cursor }).then(
      (value) => {
        if (!live) return;
        const blocked = new Set(value.gaps.map(({ source }) => source));
        // 恢复的来源可能含有先前游标之前的事件，不能仅合并更早记录。
        if (request.cursor && request.gaps.some((source) => !blocked.has(source))) {
          setReadError("prefix");
          setBusy(false);
          return;
        }
        setPage((prior) => {
          if (!request.cursor || !prior) return value;
          const kept = prior.entries.filter((entry) =>
            !(entry.run_id && blocked.has(entry.run_id)) &&
            !(entry.source === "run" && blocked.has("run_journal")) &&
            !(entry.workflow_id && blocked.has(entry.workflow_id)) &&
            !(entry.kind === "task_accepted" && blocked.has(taskId)));
          const seen = new Set(kept.map((entry) => entry.id));
          return { ...value, entries: [...kept, ...value.entries.filter((entry) => !seen.has(entry.id))] };
        });
        setReadError(null);
        setBusy(false);
      },
      () => {
        if (!live) return;
        // 锚点无法核验或其他读取失败时，旧页只作上次成功的记录，不代表本次查证结果。
        if (!request.cursor) setPage(null);
        setReadError(request.cursor ? "older" : "latest");
        setBusy(false);
      },
    );
    return () => { live = false; };
  }, [open, workspace, taskId, request]);

  const read = (cursor = "") => {
    setBusy(true);
    if (!cursor) {
      setPage(null);
      setReadError(null);
    }
    setRequest((previous) => ({ cursor, version: previous.version + 1, gaps: cursor ? (page?.gaps.map(({ source }) => source) ?? []) : [] }));
  };

  return (
    <details open={open} onToggle={(event) => {
      const expanded = event.currentTarget.open;
      if (expanded && !open) read();
      setOpen(expanded);
    }}>
      <summary>任务时间线</summary>
      {open && busy && <p role="status">{request.cursor ? "正在读取更早记录" : "正在读取任务时间线"}</p>}
      {open && readError === "latest" && <p role="alert">无法读取任务时间线。请从最新记录重新读取。</p>}
      {open && readError === "older" && (
        <p role="alert">未能读取更早记录。以下保留上次成功读取的记录，本次未重新核验。</p>
      )}
      {open && readError === "prefix" && <p role="alert">来源缺口已变化，较新记录可能未补齐。以下保留上次成功读取的记录，请从最新记录重新读取。</p>}
      {open && page && (
        <>
          {page.gaps.length > 0 && (
            <div role="status">
              <p>{readError ? "上次读取的来源缺口：" : "部分来源暂不可核验。"}</p>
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
                {/* 运行证据仍可独立查阅；过时的任务验收锚点不能借原运行证明。 */}
                {entry.run_id && (entry.kind === "verification_finished" ||
                  (entry.kind === "task_accepted" && !readError)) && (
                  <button type="button" className="wb-ghost" onClick={(event) => onOpenEvidence(entry.run_id!, event.detail === 0)}>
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
          <button type="button" disabled={busy} onClick={() => read()}>
            {readError === "older" || readError === "prefix" ? "从最新记录重新读取" : "重新读取"}
          </button>
          {readError === "older" && request.cursor && (
            <button type="button" disabled={busy} onClick={() => read(request.cursor)}>重试读取更早记录</button>
          )}
          {page?.next_cursor && !readError && (
            <button type="button" disabled={busy} onClick={() => read(page.next_cursor)}>读取更早记录</button>
          )}
        </div>
      )}
    </details>
  );
}
