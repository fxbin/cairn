/**
 * [INPUT]: 窗口内按上下文选择的旁路问题文本，以及现有宿主动作回执。
 * [OUTPUT]: 有界的本窗口未发送草稿，完成时仅清同一未变快照。
 * [POS]: 不写存储、不启动任务；关窗口后丢弃。
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 * Author: fxbin
 */
import type { RunHistoryView, SideDiscussionJob } from "../desktop/types";

export const sideQuestionDraftLimit = 8;

export interface SideQuestionSnapshot {
  readonly text: string;
}

export interface SideQuestionDelivery {
  workspace: string;
  jobId: string;
  action: "start" | "continue";
  sideSessionId: string;
  sideRunId: string;
}

/** 仅处理精确动作的终态，不把启动 ACK 或缓存为空当作发送成功。 */
export function settledSideQuestion(delivery: SideQuestionDelivery, workspace: string, job: SideDiscussionJob) {
  return delivery.workspace === workspace && delivery.jobId === job.id && delivery.action === job.action &&
    (job.status === "finished" || job.status === "failed");
}

export interface SideQuestionRun {
  sessionId: string;
  runId: string;
}

/** finished 也可能是取消；这里只定位候选 Run，不当作已发送成功。 */
export function locateSideQuestionRun(delivery: SideQuestionDelivery, job: SideDiscussionJob): SideQuestionRun | null {
  if (job.status !== "finished" || !job.side_session_id || !job.side_run_id ||
    (delivery.sideSessionId && delivery.sideSessionId !== job.side_session_id) ||
    delivery.sideRunId === job.side_run_id) return null;
  return { sessionId: job.side_session_id, runId: job.side_run_id };
}

/** 只有已读取的同一持久 Run 的 completed 终态才能消费草稿。 */
export function completedSideQuestionRun(candidate: SideQuestionRun, sessionId: string, runs: RunHistoryView[]) {
  return candidate.sessionId === sessionId && runs.some((run) =>
    run.session_id === sessionId && run.run_id === candidate.runId && run.state === "completed",
  );
}

type Entry = { snapshot: SideQuestionSnapshot; pending?: SideQuestionDelivery; candidate?: SideQuestionRun };

/** 在 App 窗口存放有上限的精确草稿，不逐出任何未发送草稿。 */
export function createSideQuestionDrafts() {
  const entries = new Map<string, Entry>();
  const listeners = new Set<() => void>();
  const emit = () => listeners.forEach((listener) => listener());
  const canEdit = (key: string) => entries.has(key) || entries.size < sideQuestionDraftLimit;
  return {
    subscribe(listener: () => void) {
      listeners.add(listener);
      return () => { listeners.delete(listener); };
    },
    get(key: string) { return entries.get(key)?.snapshot ?? null; },
    canEdit,
    edit(key: string, text: string) {
      if (!text) {
        if (entries.delete(key)) emit();
        return true;
      }
      if (!canEdit(key)) return false;
      if (entries.get(key)?.snapshot.text !== text) {
        entries.set(key, { snapshot: { text } });
        emit();
      }
      return true;
    },
    track(key: string, snapshot: SideQuestionSnapshot, delivery: SideQuestionDelivery) {
      const entry = entries.get(key);
      if (entry?.snapshot === snapshot) {
        entry.pending = delivery;
        entry.candidate = undefined;
      }
    },
    observe(workspace: string, job: SideDiscussionJob) {
      for (const entry of entries.values()) {
        const pending = entry.pending;
        if (!pending || !settledSideQuestion(pending, workspace, job)) continue;
        entry.candidate = locateSideQuestionRun(pending, job) ?? undefined;
        if (!entry.candidate) entry.pending = undefined;
        return;
      }
    },
    observeHistory(workspace: string, sessionId: string, runs: RunHistoryView[]) {
      let changed = false;
      for (const [key, entry] of entries) {
        if (entry.pending?.workspace !== workspace || !entry.candidate ||
          !completedSideQuestionRun(entry.candidate, sessionId, runs)) continue;
        entries.delete(key);
        changed = true;
      }
      if (changed) emit();
    },
  };
}

export type SideQuestionDrafts = ReturnType<typeof createSideQuestionDrafts>;
