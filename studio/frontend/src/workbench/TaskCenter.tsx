/**
 * [INPUT]: 持久 Task 目录、Run 历史、Workflow 实例和已有控制门面。
 * [OUTPUT]: 持续读取当前工作区任务目录，展示关注、只读目标交接与冻结工作流、证据、时间线与显式控制。
 * [POS]: Task 是导航入口。运行与审批复用原有执行边界。
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 * Author: fxbin
 */
import { useEffect, useRef, useState } from "react";
import { desktop } from "../desktop/client";
import type {
  RunHistoryView,
  TaskControlRequest,
  TaskDetail,
  TaskListItem,
  WorkflowControlRequest,
  WorkflowInstanceView,
} from "../desktop/types";
import type { RecurringTaskTarget } from "./RecurringAutomationPanel";
import GoalHandoffPanel from "./GoalHandoffPanel";
import PreparedTaskBindingPanel from "./PreparedTaskBindingPanel";
import TaskPlanReview from "./TaskPlanReview";
import { TaskTimeline } from "./TaskTimeline";
import { TaskContextPanel } from "./TaskContextPanel";
import { WorkflowInstanceControls, type WorkflowControl } from "./WorkflowInstanceControls";
import { WorkflowVerificationSummary } from "./WorkflowVerificationSummary";
import { workflowPhaseLabel } from "./workflowConversation";

const catalogRefreshMs = 5_000;

const filters = [
  ["all", "全部"],
  ["active", "进行中"],
  ["attention", "待关注"],
  ["completed", "已验收"],
] as const;
type Filter = typeof filters[number][0];

const taskLabels = { active: "进行中", paused: "任务已暂停", completed: "已验收", cancelled: "任务已取消" };
const terminal = new Set(["completed", "failed", "cancelled"]);
const errorMessage = (error: unknown) => error instanceof Error ? error.message : String(error);

interface TaskCenterProps {
  workspace: string;
  runs: RunHistoryView[];
  instances: WorkflowInstanceView[];
  historyError: string;
  approvalsInFlight: readonly WorkflowControlRequest[];
  onControlWorkflow: WorkflowControl;
  onOpenRun: (id: string) => void;
  onOpenEvidence: (id: string) => void;
}

function stopLabel(view: RunHistoryView | WorkflowInstanceView | undefined): string {
  if (!view) return "";
  const workflow = "workflow_id" in view;
  if (workflow ? view.pending_approval || view.phase === "waiting_human" : view.waiting_approval) {
    return "等待人工决定";
  }
  if (view.operation_liveness === "in_flight") return "正在执行";
  if (workflow ? view.pending_reconcile : view.waiting_reconcile) {
    return view.operation_liveness === "unknown" ? "执行状况未知" : "待对账";
  }
  return "";
}

function taskAttention(item: TaskListItem, instance?: WorkflowInstanceView, run?: RunHistoryView): string {
  if (item.source_state !== "known") return "任务来源待核验";
  if (item.state === "completed" || item.state === "cancelled") return "";
  const stop = stopLabel(instance ?? run);
  if (stop === "正在执行") return "";
  if (stop) return stop;
  if ((item.workflow_id && !instance) || (item.latest_run && !item.latest_run.state)) {
    return "运行来源待核验";
  }
  if (instance?.verification?.evaluation.verdict === "failed" || item.latest_run?.verification_failed) {
    return "验收验证失败";
  }
  return "";
}

async function readCatalog(workspace: string, current: () => boolean): Promise<TaskListItem[]> {
  const tasks = new Map<string, TaskListItem>();
  const cursors = new Set<string>();
  let cursor: string | undefined;
  do {
    const page = await desktop.listTasks({ workspace, cursor });
    if (!current()) return [];
    for (const task of page.tasks) tasks.set(task.id, task);
    cursor = page.next_cursor;
    if (cursor && cursors.has(cursor)) throw new Error("任务目录返回了重复游标");
    if (cursor) cursors.add(cursor);
  } while (cursor);
  return [...tasks.values()];
}

/** 加载当前工作区所有 Catalog 页面。关注标签由已加载的运行事实更新。 */
export default function TaskCenter(props: TaskCenterProps) {
  const { workspace, runs, instances, historyError } = props;
  const [catalog, setCatalog] = useState<TaskListItem[] | null>(null);
  const [catalogError, setCatalogError] = useState("");
  const [refresh, setRefresh] = useState(0);
  const [filter, setFilter] = useState<Filter>("all");
  const [selectedId, setSelectedId] = useState("");
  const [recurringTarget, setRecurringTarget] = useState<RecurringTaskTarget | null>(null);

  useEffect(() => {
    let live = true;
    let timer: number | undefined;
    const poll = async () => {
      try {
        const tasks = await readCatalog(workspace, () => live);
        if (!live) return;
        setCatalog(tasks);
        setCatalogError("");
      } catch (error) {
        if (!live) return;
        setCatalog(null);
        setCatalogError(errorMessage(error));
      }
      if (live) timer = window.setTimeout(poll, catalogRefreshMs);
    };

    void poll();
    return () => {
      live = false;
      window.clearTimeout(timer);
    };
  }, [workspace, refresh]);

  const byWorkflow = new Map(instances.map((instance) => [instance.workflow_id, instance]));
  const byRun = new Map(runs.map((run) => [run.run_id, run]));
  const rows = (catalog ?? []).map((item) => {
    const current = item.workflow_id ? byWorkflow.get(item.workflow_id) : undefined;
    const instance = !historyError && current?.task_id === item.id ? current : undefined;
    const run = item.latest_run ? byRun.get(item.latest_run.run_id) : undefined;
    return { item, instance, run, attention: taskAttention(item, instance, run) };
  });
  const counts = {
    all: rows.length,
    active: rows.filter(({ item }) => item.state === "active").length,
    attention: rows.filter(({ attention }) => Boolean(attention)).length,
    completed: rows.filter(({ item }) => item.state === "completed").length,
  };
  const visible = rows.filter(({ item, attention }) => filter === "all" ||
    (filter === "attention" ? Boolean(attention) : item.state === filter));
  const requested = recurringTarget ? rows.find(({ item }) => item.id === recurringTarget.taskId &&
    item.source_state === "known" && (!recurringTarget.workflowId || item.workflow_id === recurringTarget.workflowId)) : undefined;
  const selected = recurringTarget ? requested : rows.find(({ item }) => item.id === selectedId) ?? visible[0];

  function chooseTask(id: string) {
    setRecurringTarget(null);
    setSelectedId(id);
  }

  function openRecurringTask(target: RecurringTaskTarget) {
    setFilter("all");
    setRecurringTarget(target);
    setSelectedId(target.taskId);
    setRefresh((value) => value + 1);
  }

  useEffect(() => {
    if (selected && selected.item.id !== selectedId) setSelectedId(selected.item.id);
  }, [selected?.item.id, selectedId]);

  return (
    <div className="wb-wf-history-list">
      <div className="wb-wf-history-actions" role="group" aria-label="任务筛选">
        {filters.map(([key, label]) => (
          <button key={key} type="button" aria-pressed={filter === key} onClick={() => { setFilter(key); chooseTask(""); }}>
            {label}{catalog && (key !== "attention" || !historyError) ? ` (${counts[key]})` : ""}
          </button>
        ))}
        <button type="button" onClick={() => setRefresh((value) => value + 1)}>刷新任务</button>
      </div>
      <GoalHandoffPanel key={workspace} workspace={workspace} />
      {historyError && <p role="alert">工作流来源暂不可核验。待关注计数暂不可用。{historyError}</p>}
      {catalogError && <p role="alert">无法读取任务目录。{catalogError}</p>}
      {!catalog && !catalogError && <p role="status">正在读取任务目录</p>}
      {catalog?.length === 0 && <p>此工作区尚无持久任务。</p>}
      {Boolean(catalog?.length) && visible.length === 0 && <p>此筛选暂无任务。</p>}
      {recurringTarget && !requested && (
        <div role="status">
          正在核对所选时隙的目标任务。找不到匹配时，可刷新或返回任务列表。
          <button type="button" onClick={() => chooseTask("")}>返回任务列表</button>
        </div>
      )}
      {selected && (
        <div className="wb-wf-portal-grid">
          <aside className="wb-wf-directory" aria-label="持久任务列表">
            <div className="wb-wf-directory-list">
              {visible.map(({ item, attention, instance, run }) => (
                <button
                  key={item.id}
                  type="button"
                  className={"wb-wf-dir-item" + (selected.item.id === item.id ? " is-selected" : "")}
                  aria-current={selected.item.id === item.id ? "true" : undefined}
                  onClick={() => chooseTask(item.id)}
                >
                  <strong>{item.goal || item.id}</strong>
                  <span>{attention || stopLabel(instance ?? run) || (item.state && taskLabels[item.state])}</span>
                </button>
              ))}
            </div>
          </aside>
          {selected.item.source_state === "known" ? (
            <TaskCenterDetail
              key={selected.item.id}
              {...props}
              item={selected.item}
              liveInstance={selected.instance}
              liveRun={selected.run}
              recurringTarget={recurringTarget}
              onOpenRecurringTask={openRecurringTask}
              refresh={refresh}
              refreshCatalog={() => setRefresh((value) => value + 1)}
            />
          ) : (
            <article className="wb-wf-history-record">
              <h2>任务来源待核验</h2>
              <p role="alert">{selected.item.reason || "没有可信的任务来源。"}</p>
              <code>{selected.item.id}</code>
              <TaskTimeline
                key={workspace + ":" + selected.item.id}
                workspace={workspace}
                taskId={selected.item.id}
                onOpenRun={props.onOpenRun}
                onOpenEvidence={props.onOpenEvidence}
              />
              <TaskContextPanel workspace={workspace} taskId={selected.item.id} onOpenRun={props.onOpenRun} />
            </article>
          )}
        </div>
      )}
    </div>
  );
}

interface DetailProps extends TaskCenterProps {
  item: TaskListItem;
  liveInstance?: WorkflowInstanceView;
  liveRun?: RunHistoryView;
  refresh: number;
  refreshCatalog: () => void;
  recurringTarget: RecurringTaskTarget | null;
  onOpenRecurringTask: (target: RecurringTaskTarget) => void;
}

/** 在真实任务修订与当前 Workflow 链头上提供用户动作。 */
function TaskCenterDetail({
  workspace, item, liveInstance, liveRun, historyError, approvalsInFlight, onControlWorkflow,
  onOpenRun, onOpenEvidence, refresh, refreshCatalog, recurringTarget, onOpenRecurringTask,
}: DetailProps) {
  const [detail, setDetail] = useState<TaskDetail | null>(null);
  const [detailError, setDetailError] = useState("");
  const [firstStartConfirmation, setFirstStartConfirmation] = useState("");
  const [attemptedFirstStart, setAttemptedFirstStart] = useState("");
  const [actionError, setActionError] = useState("");
  const [busy, setBusy] = useState(false);
  const [refreshing, setRefreshing] = useState(true);
  const runRequest = useRef<{ revision: number; assignment_id: string; session_id: string } | null>(null);
  const submitting = useRef(false);
  const heading = useRef<HTMLHeadingElement | null>(null);
  const sequence = liveInstance?.sequence;
  const runPhase = liveRun?.phase;
  const runState = liveRun?.state;

  useEffect(() => {
    let live = true;
    setRefreshing(true);
    setDetailError("");
    void desktop.getTask({ workspace, task_id: item.id }).then(
      (value) => { if (live) { setDetail(value); setRefreshing(false); } },
      (error: unknown) => { if (live) { setDetail(null); setDetailError(errorMessage(error)); setRefreshing(false); } },
    );
    return () => { live = false; };
  }, [workspace, item.id, item.revision, refresh, sequence, runPhase, runState]);

  const reachedTarget = Boolean(recurringTarget && detail?.id === recurringTarget.taskId &&
    (!recurringTarget.workflowId || detail.workflow_binding?.workflow_id === recurringTarget.workflowId));
  useEffect(() => {
    if (reachedTarget) heading.current?.focus();
  }, [reachedTarget]);

  if (recurringTarget && detail && !reachedTarget) {
    return <p role="alert">时隙回执与当前任务不一致。请刷新后核对。</p>;
  }
  if (!detail) {
    return <article className="wb-wf-history-record">
      {detailError ? <p role="alert">任务详情不可用。{detailError}</p> : <p role="status">正在读取任务详情</p>}
    </article>;
  }

  const instance = detail.workflow_binding?.workflow_id === liveInstance?.workflow_id ? liveInstance : undefined;
  const workflow = instance ?? detail.workflow;
  const fresh = !refreshing && !busy && detail.revision === item.revision;
  const latest = detail.assignments[detail.assignments.length - 1];
  const settled = detail.assignments.every((assignment) => terminal.has(assignment.run_state ?? ""));
  const active = detail.state === "active";
  const reviewRun = workflow?.finished && workflow.finish_state === "completed" &&
    workflow.verification?.evaluation.verdict === "passed" ? workflow.verification.review_run_id : undefined;
  const manualRun = settled && latest?.verification.trusted ? latest.evidence?.run_id : undefined;
  const acceptanceRun = detail.workflow_binding ? instance && !historyError && reviewRun : manualRun;
  const approvalInFlight = approvalsInFlight.some((request) =>
    request.workflow_id === instance?.workflow_id && request.operation_id === instance?.pending_approval?.operation_id);

  const binding = detail.workflow_binding;
  const firstStartKey = active && binding && !binding.attached && binding.reviewed_plan_digest &&
    binding.definition_revision && !binding.workflow_id.startsWith("wf_schedule_")
    ? `${binding.workflow_id}:${detail.revision}:${binding.definition_revision}` : "";
  const startPrepared = async () => {
    if (submitting.current || !fresh || !firstStartKey || firstStartConfirmation !== firstStartKey ||
        attemptedFirstStart === firstStartKey || !binding?.definition_revision) return;
    submitting.current = true;
    setBusy(true);
    setFirstStartConfirmation("");
    setAttemptedFirstStart(firstStartKey);
    setActionError("");
    try {
      const result = await desktop.startPreparedTask({
        workspace, task_id: detail.id, revision: detail.revision,
        workflow_id: binding.workflow_id, definition_revision: binding.definition_revision,
      });
      if (result.error) setActionError(result.error.message);
    } catch {
      setActionError("未收到首次启动回执。请刷新任务并检查工作流状态，不要重复启动。");
    } finally {
      submitting.current = false;
      setRefreshing(true);
      setBusy(false);
      refreshCatalog();
    }
  };

  const submit = async (action: TaskControlRequest["action"], run_id?: string) => {
    if (submitting.current || !fresh) return;
    setActionError("");
    const request: TaskControlRequest = { workspace, task_id: detail.id, revision: detail.revision, action, run_id };
    if (action === "run") {
      if (runRequest.current?.revision !== detail.revision) {
        const nonce = Array.from(crypto.getRandomValues(new Uint8Array(16)), (byte) => byte.toString(16).padStart(2, "0")).join("");
        runRequest.current = { revision: detail.revision, assignment_id: `assign_${nonce}`, session_id: `session_${nonce}` };
      }
      request.assignment_id = runRequest.current.assignment_id;
      request.session_id = runRequest.current.session_id;
    }
    submitting.current = true;
    setBusy(true);
    try {
      const result = await desktop.controlTask(request);
      if (result.error) setActionError(result.error.message);
      else if (action === "run") runRequest.current = null;
    } catch (error) {
      setActionError(errorMessage(error));
    } finally {
      submitting.current = false;
      setRefreshing(true);
      setBusy(false);
      refreshCatalog();
    }
  };

  return (
    <article className="wb-wf-history-record">
      <div className="wb-wf-history-top">
        <h2 ref={heading} tabIndex={-1}>{detail.definition.goal}</h2>
        <span className="wb-badge">{taskLabels[detail.state]}</span>
      </div>
      <p>任务 {detail.id} · 修订 {detail.revision}</p>
      {Boolean(detail.definition.acceptance?.length) && (
        <section aria-label="冻结验收条件">
          <h3>冻结验收条件</h3>
          <ul>{detail.definition.acceptance.map((entry, i) => <li key={i}>{entry}</li>)}</ul>
        </section>
      )}
      {fresh && active && !detail.workflow_binding && detail.assignments.length === 0 && (
        <TaskPlanReview key={`${workspace}|${detail.id}|${detail.revision}`} workspace={workspace} taskId={detail.id} revision={detail.revision} onOpenRecurringTask={onOpenRecurringTask} />
      )}
      {detail.workflow_binding && (
        <section aria-label="关联工作流">
          <h3>关联工作流</h3>
          <p>{workflow ? workflowPhaseLabel(workflow.finish_state ?? workflow.phase ?? "ready") : detail.workflow_binding.attached ? "绑定状态待核验" : "已记录准备绑定，暂无可核验的工作流实例"}{instance && stopLabel(instance) ? ` · ${stopLabel(instance)}` : ""}</p>
          {binding?.reviewed_plan_digest && binding.definition_revision && (
            <PreparedTaskBindingPanel
              key={JSON.stringify([workspace, detail.id, detail.revision, binding.workflow_id, binding.definition_revision])}
              request={{
                workspace, task_id: detail.id, task_revision: detail.revision,
                workflow_id: binding.workflow_id, definition_revision: binding.definition_revision,
              }}
              fresh={fresh}
            />
          )}
          {firstStartKey && attemptedFirstStart !== firstStartKey && (
            firstStartConfirmation === firstStartKey ? (
              <div>
                <p>开始后会使用当前配置的模型执行已审阅的计划，仍保留审批与人工验收。</p>
                <button type="button" className="wb-secondary" disabled={!fresh} onClick={() => void startPrepared()}>确认首次启动</button>
                <button type="button" className="wb-ghost" onClick={() => setFirstStartConfirmation("")}>取消</button>
              </div>
            ) : <button type="button" className="wb-secondary" disabled={!fresh}
              onClick={() => setFirstStartConfirmation(firstStartKey)}>启动已准备计划…</button>
          )}
          {workflow?.verification && (
            <WorkflowVerificationSummary report={workflow.verification} criteria={workflow.verification_criteria} onOpenRun={onOpenRun} />
          )}
          {workflow && (
            <WorkflowInstanceControls
              key={`${workflow.workflow_id}:${workflow.sequence}:${workflow.pending_approval?.operation_id ?? ""}`}
              workspace={workspace}
              instance={workflow}
              onControl={async (request) => {
                await onControlWorkflow(request);
                refreshCatalog();
              }}
              onOpenRun={onOpenRun}
              approvalInFlight={approvalInFlight || !instance || Boolean(historyError) || !active || instance.task_state !== "active" || busy}
            />
          )}
        </section>
      )}
      {detail.assignments.length > 0 && (
        <section aria-label="手工运行">
          <h3>手工运行</h3>
          <ul>{detail.assignments.map((assignment) => (
            <li key={assignment.run_id}>
              <button type="button" className="wb-ghost" onClick={() => onOpenRun(assignment.run_id)}>
                查看运行 · {workflowPhaseLabel(assignment.run_state ?? assignment.phase)}
                {assignment.run_id === liveRun?.run_id && stopLabel(liveRun) ? ` · ${stopLabel(liveRun)}` : ""}
              </button>
              {Boolean(assignment.verification.verification_seq) && (
                <button type="button" className="wb-ghost" onClick={() => onOpenEvidence(assignment.run_id)}>
                  查看验证证据 #{assignment.verification.verification_seq}
                </button>
              )}
            </li>
          ))}</ul>
        </section>
      )}
      {detail.completion && <p>已验收证据 <button type="button" className="wb-ghost" onClick={() => onOpenEvidence(detail.completion!.run_id)}>查看原运行证据</button></p>}
      <TaskTimeline
        key={workspace + ":" + detail.id}
        workspace={workspace}
        taskId={detail.id}
        onOpenRun={onOpenRun}
        onOpenEvidence={onOpenEvidence}
      />
      <TaskContextPanel key={detail.revision} workspace={workspace} taskId={detail.id} onOpenRun={onOpenRun} />
      <div className="wb-wf-history-actions" role="group" aria-label="任务操作">
        {!detail.workflow_binding && active && settled && (
          <button type="button" disabled={!fresh} onClick={() => void submit("run")}>{latest ? "继续任务" : "开始任务"}</button>
        )}
        {active && settled && (!detail.workflow_binding || instance?.finished) && (
          <button type="button" disabled={!fresh} onClick={() => void submit("pause")}>暂停任务</button>
        )}
        {detail.state === "paused" && (
          <button type="button" disabled={!fresh} onClick={() => void submit("resume")}>恢复任务</button>
        )}
        {active && acceptanceRun && (
          <button type="button" disabled={!fresh} onClick={() => void submit("complete", acceptanceRun)}>确认任务验收</button>
        )}
      </div>
      {actionError && <p role="alert">{actionError}</p>}
      {busy && <p role="status">正在提交任务操作</p>}
    </article>
  );
}
