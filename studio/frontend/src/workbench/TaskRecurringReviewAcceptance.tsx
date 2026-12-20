/**
 * [INPUT]: 当前原生 Task、系列和后台已有确认验收动作；提示选项初始关闭。
 * [OUTPUT]: 同一次成功验收的一条限时只读提醒，离开作用域或关闭试点后丢弃。
 * [POS]: 只在本面板内存启用，验收后最多一次独立只读，不轮询、派发或转交授权。
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 *
 * Author: fxbin
 */
import { useEffect, useLayoutEffect, useRef, useState } from "react";
import type { TaskDetail, TaskListItem, TaskRecurringReviewHint, TaskRecurringReviewReadAck, TaskRecurringReviewReadRequest,
  WorkflowInstanceView } from "../desktop/types";

const maxFutureWindowMs = 24 * 60 * 60 * 1000;

function futureHintDelay(at: string) {
  const remaining = Date.parse(at) - Date.now();
  return remaining > 0 && remaining <= maxFutureWindowMs ? remaining : 0;
}

interface Basis {
  key: string;
  active: boolean;
}

/** 已绑定的详情与目录必须同属权威实例；只有完全活跃、同修订的视图能新开启提示。 */
export function taskRecurringReviewBasis(item: TaskListItem, detail: TaskDetail,
  instance: WorkflowInstanceView | undefined, acceptanceRun?: string): Basis | undefined {
  const binding = detail.workflow_binding;
  const copied = detail.workflow;
  if (item.source_state !== "known" || item.id !== detail.id || !binding?.attached ||
    !binding.recurring_series_id || !binding.recurring_slot_index || item.workflow_id !== binding.workflow_id ||
    !instance || instance.task_id !== detail.id || instance.workflow_id !== binding.workflow_id ||
    !copied || copied.task_id !== detail.id || copied.workflow_id !== binding.workflow_id || !detail.workspace_hash ||
    instance.workspace_hash !== detail.workspace_hash || copied.workspace_hash !== detail.workspace_hash ||
    !instance.sequence || !Number.isSafeInteger(instance.sequence) || copied.sequence !== instance.sequence ||
    !Number.isSafeInteger(detail.revision) || !Number.isSafeInteger(item.revision)) return;
  if ([instance, copied].some((workflow) => !workflow.finished || workflow.finish_state !== "completed" || workflow.paused ||
      Boolean(workflow.operation_liveness || workflow.pending_approval || workflow.pending_reconcile))) return;
  const run = instance.verification?.review_run_id;
  if (!run || instance.verification?.evaluation.verdict !== "passed" ||
    copied.verification?.review_run_id !== run || copied.verification?.evaluation.verdict !== "passed") return;
  const states = [item.state, detail.state, instance.task_state, copied.task_state];
  if (states.some((value) => value !== "active" && value !== "completed")) return;
  const allActive = states.every((value) => value === "active");
  if (allActive && (acceptanceRun !== run || item.revision !== detail.revision)) return;
  if (!allActive && (Math.abs((item.revision ?? 0) - detail.revision) > 1 ||
    (item.revision ?? 0) > detail.revision && item.state !== "completed" ||
    detail.revision > (item.revision ?? 0) && detail.state !== "completed")) return;
  return {
    key: JSON.stringify([detail.workspace_hash, binding.workflow_id, binding.recurring_series_id, binding.recurring_slot_index, instance.sequence, run]),
    active: allActive,
  };
}

interface Props {
  workspace: string;
  taskId: string;
  workflowId: string;
  seriesId: string;
  revision: number;
  completed: boolean;
  basis?: Basis;
  available: boolean;
  disabled: boolean;
  accept: (seriesId?: string) => Promise<string | undefined>;
  inspect: (request: TaskRecurringReviewReadRequest) => Promise<TaskRecurringReviewReadAck>;
}

interface Pin {
  revision: number;
  basisKey: string;
}
interface Current {
  revision: number;
  completed: boolean;
  basis?: Basis;
}
type ReviewRequest = { pin?: Pin };

function sameReading(pin: Pin, current: Current) {
  if (current.basis?.key !== pin.basisKey) return false;
  return current.revision === pin.revision || current.completed && current.revision === pin.revision + 1;
}

export default function TaskRecurringReviewAcceptance({
  workspace, taskId, workflowId, seriesId, revision, completed, basis, available, disabled, accept, inspect,
}: Props) {
  const [enabled, setEnabled] = useState(false);
  const [hint, setHint] = useState<{ receipt: TaskRecurringReviewHint; pin: Pin }>();
  const [pending, setPending] = useState(false);
  const optIn = useRef<Pin>();
  const generation = useRef(0);
  const active = useRef<ReviewRequest | null>(null);
  const lastShown = useRef("");
  const latest = useRef<Current>({ revision, completed, basis });
  useLayoutEffect(() => {
    latest.current = { revision, completed, basis };
    const chosen = optIn.current;
    if (chosen && (!sameReading(chosen, latest.current) || !basis?.active && !active.current?.pin && !hint)) {
      generation.current++;
      optIn.current = undefined;
      setEnabled(false);
      setHint(undefined);
    }
  }, [revision, completed, basis?.key, basis?.active, hint]);
  useLayoutEffect(() => {
    optIn.current = undefined;
    active.current = null;
    lastShown.current = "";
    setEnabled(false);
    setHint(undefined);
    setPending(false);
    return () => { generation.current++; active.current = null; };
  }, [workspace, taskId, workflowId, seriesId]);

  useEffect(() => {
    if (!hint) return;
    const remaining = futureHintDelay(hint.receipt.at);
    const timer = window.setTimeout(() => setHint((shown) => shown === hint ? undefined : shown), remaining);
    return () => window.clearTimeout(timer);
  }, [hint]);

  const canEnable = available && !disabled && Boolean(basis?.active) && Number.isSafeInteger(revision + 1);

  async function complete() {
    if (!available || disabled || active.current) return;
    const chosen = optIn.current;
    const pin = chosen && basis?.active && chosen.revision === revision && chosen.basisKey === basis.key ? chosen : undefined;
    const token = { pin };
    active.current = token;
    setPending(true);
    const pinnedGeneration = generation.current;
    const stillCurrent = () => pin && pinnedGeneration === generation.current && optIn.current === pin &&
      active.current === token && sameReading(pin, latest.current);
    try {
      // 原验收先完成并刷新；只在这次操作仍被明确选中时单独发一次有界只读。
      const observation = await accept(pin ? seriesId : undefined);
      if (!pin || !observation || !stillCurrent()) return;
      const committedRevision = (pin.revision + 1).toString();
      const result = await inspect({ workspace, task_id: taskId, series_id: seriesId,
        accepted_revision: committedRevision, observation_id: observation });
      const currentHint = result.hint;
      if (!stillCurrent() || !currentHint || !currentHint.review_only || currentHint.task_id !== taskId ||
        currentHint.workflow_id !== workflowId || currentHint.series_id !== seriesId || currentHint.accepted_revision !== committedRevision ||
        !currentHint.event_key || currentHint.event_key === lastShown.current || !Number.isSafeInteger(currentHint.slot_index) ||
        currentHint.slot_index < 2 || !futureHintDelay(currentHint.at)) return;
      lastShown.current = currentHint.event_key;
      setHint({ receipt: currentHint, pin });
    } catch {
      // 可选观察失败不改写验收回执，不重试。
    } finally {
      if (active.current === token) {
        active.current = null;
        setPending(false);
      }
    }
  }

  return <>
    {(canEnable || enabled) &&
      <label>
        <input type="checkbox" disabled={!canEnable && !enabled} checked={enabled} onChange={(event) => {
          const next = event.target.checked;
          if (next && (!canEnable || !basis?.active)) return;
          generation.current++;
          optIn.current = next && basis ? { revision, basisKey: basis.key } : undefined;
          setEnabled(next);
          setHint(undefined);
        }} />
        本任务验收后提示系列 <code>{seriesId}</code> 的下一期（默认关闭，仅本页）
      </label>}
    {available && <button type="button" disabled={disabled || pending} onClick={() => void complete()}>确认任务验收</button>}
    {hint && sameReading(hint.pin, { revision, completed, basis }) && futureHintDelay(hint.receipt.at) > 0 &&
      <p role="status">同系列第 {hint.receipt.slot_index} 期仍有未来审阅窗口（{new Date(hint.receipt.at).toLocaleString()}）。仅供复核，未领取或启动。</p>}
  </>;
}
