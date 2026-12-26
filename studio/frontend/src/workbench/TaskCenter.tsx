/**
 * [INPUT]: 持久 Task 目录、Run 历史、Workflow 实例和已有控制门面。
 * [OUTPUT]: 持续读取当前工作区任务目录，按已确认的搜索词和状态筛选目录，手动选择不自动换成其他任务，展示进度、阻塞和下一步；已观察的步骤变化只提示一次，进入人工验收时不抢焦点；显式创建后从目录核验身份。
 * [POS]: 固定目标待对账导航只读核对原挂接及 Run 的当前记录。运行与审批复用原有执行边界。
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
import GoalHandoffPanel, { type GoalReconcileTarget } from "./GoalHandoffPanel";
import GoalHandoffBuilder from "./GoalHandoffBuilder";
import PreparedTaskBindingPanel from "./PreparedTaskBindingPanel";
import TaskPlanReview from "./TaskPlanReview";
import TaskCreatePanel from "./TaskCreatePanel";
import DecisionThroughReviewAcceptancePanel from "./DecisionThroughReviewAcceptancePanel";
import DecisionBoundedConsentPanel from "./DecisionBoundedConsentPanel";
import TaskRecurringReviewAcceptance, { taskRecurringReviewBasis } from "./TaskRecurringReviewAcceptance";
import { TaskTimeline } from "./TaskTimeline";
import { TaskContextPanel } from "./TaskContextPanel";
import { WorkflowInstanceControls, type WorkflowControl } from "./WorkflowInstanceControls";
import { WorkflowVerificationSummary } from "./WorkflowVerificationSummary";
import { isParallelV2Binding, isParallelV2Workflow, ParallelV2StatusPanel, readParallelV2Status } from "./ParallelV2StatusPanel";
import ParallelBatchV1StatusPanel, { isParallelBatchV1Binding, isParallelBatchV1Workflow, parallelBatchV1PhaseLabel } from "./ParallelBatchV1StatusPanel";
import { workflowPhaseLabel } from "./workflowConversation";
import "./taskWorkbench.css";

const catalogRefreshMs = 5_000;

const filters = [
  ["all", "全部"],
  ["active", "进行中"],
  ["attention", "待关注"],
  ["review", "待人工验收"],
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
  onOpenEvidence: (id: string, keyboard: boolean) => void;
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

/** 手工运行只取已核对的最新目录记录，不借用未知的运行或有待对账的结果。 */
function manualTaskRunState(item: TaskListItem, run?: RunHistoryView): string | undefined {
  if (item.workflow_id || !item.latest_run?.state) return;
  if (run && (run.run_id !== item.latest_run.run_id || run.operation_liveness === "in_flight" ||
    run.operation_liveness === "unknown" || run.waiting_approval || run.waiting_reconcile)) return;
  return run ? run.state : item.latest_run.state;
}

/** 目录和当前摘要复用持久失败口径；返工待核对不等同工作流已失败终止。 */
function recordedTaskFailure(workflow: WorkflowInstanceView | undefined, manualState?: string): TaskStatusCue | undefined {
  if (workflow) {
    if (workflow.task_state !== "active" || !workflow.sequence || workflow.paused ||
      workflow.operation_liveness === "unknown" || workflow.operation_liveness === "in_flight") return;
    if (workflow.finished && workflow.finish_state === "failed") {
      return { value: "工作流已失败", next: "在「关联工作流」展开「阶段尝试」，先核对失败记录。", tone: "attention" };
    }
    if (!workflow.finished && workflow.phase === "retry_required") {
      return { value: "工作流返工待核对", next: "在「关联工作流」展开「阶段尝试」核对原因，再决定是否返工。", tone: "attention" };
    }
    return;
  }
  if (manualState === "failed") {
    return { value: "最近手工运行失败", next: "展开「手工运行记录」，先查看最近失败的运行和日志。", tone: "attention" };
  }
}

/** 已验收和已取消的任务不再以关联运行的旧阻塞标记作为当前状态。 */
function isClosedTask(state: TaskListItem["state"]): state is "completed" | "cancelled" {
  return state === "completed" || state === "cancelled";
}

function taskAttention(item: TaskListItem, instance?: WorkflowInstanceView, run?: RunHistoryView): string {
  if (item.source_state !== "known") return "任务来源待核验";
  if (isClosedTask(item.state)) return "";
  if (isParallelBatchV1Workflow(item) || isParallelBatchV1Workflow(instance)) return instance ? parallelBatchV1PhaseLabel(instance) : "批次绑定待核验";
  if (isParallelV2Workflow(item) || isParallelV2Workflow(instance)) {
    const status = readParallelV2Status(instance);
    if (!status) return "V2 状态待核验";
    if (status.active_nodes.length) return "存在未结算 V2 节点";
  }
  const stop = stopLabel(instance ?? (item.workflow_id ? undefined : run));
  if (stop === "正在执行") return "";
  if (stop) return stop;
  if ((item.workflow_id && !instance) || (!item.workflow_id && item.latest_run && !item.latest_run.state)) {
    return "运行来源待核验";
  }
  if (instance?.verification?.evaluation.verdict === "failed" || (!item.workflow_id && item.latest_run?.verification_failed)) {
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
  const [catalogVersion, setCatalogVersion] = useState(0);
  const [refresh, setRefresh] = useState(0);
  const [filter, setFilter] = useState<Filter>("all");
  // null 表示尚未进入检索；清空输入也不自动打开下一条任务。
  const [query, setQuery] = useState<string | null>(null);
  // 输入法候选串只显示在输入框，确认前不改变列表或当前任务。
  const [compositionText, setCompositionText] = useState<string | null>(null);
  const searchInput = useRef<HTMLInputElement>(null);
  const needle = (query ?? "").trim().toLowerCase();
  const [selection, setSelection] = useState<{ id: string; explicit: boolean } | null>(null);
  const selectedId = selection?.id ?? "";
  const [recurringTarget, setRecurringTarget] = useState<RecurringTaskTarget | null>(null);
  const [goalRoute, setGoalRoute] = useState<{ workspace: string; target: GoalReconcileTarget } | null>(null);
  const goalTarget = goalRoute?.workspace === workspace ? goalRoute.target : null;

  useEffect(() => {
    let live = true;
    let timer: number | undefined;
    const poll = async () => {
      try {
        const tasks = await readCatalog(workspace, () => live);
        if (!live) return;
        setCatalog(tasks);
        setCatalogVersion((value) => value + 1);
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
    // 目录与工作流双向绑定且当前节点确为验收门时才入列，不把工具审批或对账算作验收。
    const review = item.source_state === "known" && item.state === "active" &&
      instance?.task_state === "active" && instance.phase === "waiting_human" &&
      Boolean(instance.sequence) && !instance.finished && !instance.paused &&
      !instance.pending_approval && !instance.pending_reconcile &&
      !isParallelBatchV1Workflow(instance) && !isParallelBatchV1Workflow(item) &&
      !isParallelV2Workflow(instance) && !isParallelV2Workflow(item) &&
      instance.steps[instance.resume_index]?.kind === "accept";
    const attention = taskAttention(item, instance, run);
    const failure = !attention && item.source_state === "known" && item.state === "active"
      ? recordedTaskFailure(instance, manualTaskRunState(item, run)) : undefined;
    // 有绑定但尚无当前工作流时，旧手工运行曾掩盖来源缺口；补显不等于授权自动读取。
    const newlyVisibleGap = item.source_state === "known" && Boolean(item.workflow_id) && !instance && stopLabel(run) === "正在执行";
    return { item, instance, run, review, attention: attention || failure?.value || "",
      attentionNeedsSelection: Boolean(failure) || newlyVisibleGap };
  });
  const counts = {
    all: rows.length,
    active: rows.filter(({ item }) => item.state === "active").length,
    attention: rows.filter(({ attention }) => Boolean(attention)).length,
    review: rows.filter(({ review }) => review).length,
    completed: rows.filter(({ item }) => item.state === "completed").length,
  };
  const inFilter = rows.filter(({ item, attention, review }) => filter === "all" ||
    (filter === "review" ? review : filter === "attention" ? Boolean(attention) : item.state === filter));
  const visible = !needle ? inFilter : inFilter.filter(({ item, instance }) => {
    // 不查询正文或其他工作区。来源不明时只匹配目录 ID，不借用未核实的关联。
    const fields = item.source_state === "known"
      ? [item.id, item.goal, instance?.workflow_id, item.latest_run?.state ? item.latest_run.run_id : undefined]
      : [item.id];
    return fields.some((field) => field?.toLowerCase().includes(needle));
  });
  const target = goalTarget ?? recurringTarget;
  const requested = target ? rows.find(({ item }) => item.id === target.taskId &&
    item.source_state === "known" && (!target.workflowId || item.workflow_id === target.workflowId)) : undefined;
  // 新增提示只扩展「待关注」的发现范围，不自动读取新条目的详情。
  const canDefaultTo = (row: typeof rows[number]) => filter !== "attention" || !row.attentionNeedsSelection;
  const visibleSelection = visible.find((row) => row.item.id === selectedId && (selection?.explicit || canDefaultTo(row)));
  const allowDefault = !selection?.explicit && filter !== "review" && query === null;
  const selected = target ? requested : visibleSelection ?? (allowDefault ? visible.find(canDefaultTo) : undefined);

  function chooseTask(id: string) {
    setGoalRoute(null);
    setRecurringTarget(null);
    setSelection(id ? { id, explicit: true } : null);
  }

  function openCreatedTask(id: string) {
    if (!catalog?.some((item) => item.id === id && item.source_state === "known")) return;
    chooseTask(id);
    setQuery(null);
    setCompositionText(null);
    setFilter("all");
  }

  function chooseFilter(next: Filter) {
    setFilter(next);
    setGoalRoute(null);
    setRecurringTarget(null);
    // 保留明确选中的身份；出筛选时只隐藏详情，不替换成另一项。
    if (next !== "review" && !selection?.explicit) setSelection(null);
  }

  function changeQuery(value: string) {
    setGoalRoute(null);
    setCompositionText(null);
    setRecurringTarget(null);
    setQuery(value);
  }

  function openRecurringTask(target: RecurringTaskTarget) {
    setGoalRoute(null);
    setCompositionText(null);
    setQuery(null);
    setFilter("all");
    setRecurringTarget(target);
    setSelection({ id: target.taskId, explicit: true });
    setRefresh((value) => value + 1);
  }

  function openGoalReconcile(target: GoalReconcileTarget) {
    setCompositionText(null);
    setQuery(null);
    setFilter("all");
    setRecurringTarget(null);
    setGoalRoute({ workspace, target });
    setSelection({ id: target.taskId, explicit: true });
    setRefresh((value) => value + 1);
  }

  function resetGoalReconcile() {
    if (!goalTarget) return;
    setGoalRoute(null);
    // 退出固定目标不自动落到第一条任务。
    setQuery("");
    setSelection(null);
  }

  useEffect(() => {
    const defaultId = selected?.item.id;
    if (!target && allowDefault && defaultId && defaultId !== selectedId) {
      setSelection((current) => current?.explicit || (current?.id ?? "") !== selectedId
        ? current
        : { id: defaultId, explicit: false });
    }
  }, [allowDefault, selected?.item.id, selectedId, target]);

  return (
    <div className="wb-wf-history-list wb-task-workbench">
      <div className="wb-wf-history-actions wb-task-filters" role="group" aria-label="任务筛选">
        {filters.map(([key, label]) => (
          <button key={key} type="button" aria-pressed={filter === key} onClick={() => chooseFilter(key)}>
            {label}{catalog && (!["attention", "review"].includes(key) || !historyError) ? ` (${counts[key]})` : ""}
          </button>
        ))}
        <button className="wb-task-refresh" type="button" onClick={() => setRefresh((value) => value + 1)}>刷新任务</button>
      </div>
      <div className="wb-cr-search-box" role="search" aria-label="当前工作区任务">
        <input ref={searchInput} type="search" aria-label="搜索任务" placeholder="搜索标题、任务 ID、工作流 ID 或最近运行 ID"
          value={compositionText ?? query ?? ""}
          onCompositionStart={(event) => setCompositionText(event.currentTarget.value)}
          onCompositionEnd={(event) => {
            const value = event.currentTarget.value;
            if (value !== (query ?? "")) changeQuery(value);
            else setCompositionText(null);
          }}
          onChange={(event) => {
            if (compositionText !== null || (event.nativeEvent as InputEvent).isComposing) {
              setCompositionText(event.currentTarget.value);
            } else changeQuery(event.currentTarget.value);
          }}
          onKeyDown={(event) => {
            if (event.key !== "Escape") return;
            if (compositionText !== null || event.nativeEvent.isComposing || event.nativeEvent.keyCode === 229) {
              // 交给输入法取消候选，不触发工作台全局退出快捷键。
              event.stopPropagation();
              return;
            }
            if (query) {
              event.preventDefault();
              event.stopPropagation();
              changeQuery("");
            }
          }}
        />
        {query && <button type="button" className="wb-secondary" onClick={() => { changeQuery(""); searchInput.current?.focus(); }}>清除搜索</button>}
      </div>
      {desktop.taskCreationAvailable?.() && <TaskCreatePanel key={"create-task:" + workspace}
        workspace={workspace} catalog={catalog} catalogVersion={catalogVersion}
        onSubmitting={() => setSelection((current) => ({ id: current?.id ?? "", explicit: true }))}
        onRefresh={() => setRefresh((value) => value + 1)} onOpenTask={openCreatedTask} />}
      {desktop.nativeInitialGoalHandoffAvailable?.() && <GoalHandoffBuilder key={"initial-goal:" + workspace} workspace={workspace} catalog={catalog} />}
      {desktop.nativeDecisionAcceptanceAvailable?.() && <DecisionThroughReviewAcceptancePanel key={"decision-acceptance:" + workspace} workspace={workspace} />}
      {desktop.nativeBoundedConsentAvailable?.() && <DecisionBoundedConsentPanel key={"native-bounded-consent:" + workspace} workspace={workspace} />}
      <GoalHandoffPanel key={workspace} workspace={workspace} onInspectReconcile={openGoalReconcile} onResetReconcile={resetGoalReconcile} />
      {historyError && <p role="alert">工作流来源暂不可核验。待关注及待人工验收计数暂不可用。{historyError}</p>}
      {catalogError && <p role="alert">无法读取任务目录。{catalogError}</p>}
      {!catalog && !catalogError && <p role="status">正在读取任务目录</p>}
      {catalog?.length === 0 && <p>此工作区尚无持久任务。</p>}
      {Boolean(catalog?.length) && visible.length === 0 && <p role="status">{needle && inFilter.length > 0 ? "当前筛选下没有匹配的任务。可更换关键词或清除搜索。" : filter === "review" ? historyError
        ? "暂时无法核对待人工验收的工作流。"
        : "当前已核实的工作流中，没有等待人工验收的任务。" : "此筛选暂无任务。"}</p>}
      {goalTarget && !requested && (
        <p role="status">当前目录还未核实原目标任务和工作流。可刷新任务或重新核验交接。</p>
      )}
      {recurringTarget && !requested && (
        <div role="status">
          正在核对所选时隙的目标任务。找不到匹配时，可刷新或返回任务列表。
          <button type="button" onClick={() => chooseTask("")}>返回任务列表</button>
        </div>
      )}
      {(selected || (!target && visible.length > 0)) && (
        <div className="wb-wf-portal-grid">
          <aside className="wb-wf-directory" aria-label="持久任务列表">
            <div className="wb-wf-directory-head">任务列表 <span>{visible.length}</span></div>
            <div className="wb-wf-directory-list">
              {visible.map(({ item, attention, instance, run }) => (
                <button
                  key={item.id}
                  type="button"
                  className={"wb-wf-dir-item" + (selected?.item.id === item.id ? " is-selected" : "")}
                  aria-current={selected?.item.id === item.id ? "true" : undefined}
                  onClick={() => chooseTask(item.id)}
                >
                  <strong>{item.goal || item.id}</strong>
                  <span className={attention ? "wb-task-directory-status is-attention" : "wb-task-directory-status"}>
                    {attention || (isClosedTask(item.state) ? taskLabels[item.state] :
                      stopLabel(instance ?? (item.workflow_id ? undefined : run)) || (item.state && taskLabels[item.state]))}
                  </span>
                </button>
              ))}
            </div>
          </aside>
          {!selected ? <p role="status">{selection?.explicit
            ? "已选任务不在当前结果中。请从列表重选。"
            : filter === "review" ? "从列表选择一项，查看验收条件与证据。" : "从列表选择任务，查看详情。"}</p> : selected.item.source_state === "known" ? (
            <TaskCenterDetail
              key={JSON.stringify([workspace, selected.item.id, goalTarget ? [goalTarget.workflowId, goalTarget.stepId, goalTarget.runId, refresh] : null])}
              {...props}
              item={selected.item}
              liveInstance={selected.instance}
              liveRun={selected.run}
              recurringTarget={recurringTarget}
              goalTarget={goalTarget}
              onOpenRecurringTask={openRecurringTask}
              refresh={refresh}
              refreshCatalog={() => setRefresh((value) => value + 1)}
            />
          ) : (
            <article className="wb-wf-history-record">
              <h2>任务来源待核验</h2>
              <p role="alert">{selected.item.reason || "没有可信的任务来源。"}</p>
              <code>{selected.item.id}</code>
              {(isParallelBatchV1Workflow(selected.item) || isParallelV2Workflow(selected.item)) ? <p>并行来源待核验；不读取普通时间线或上下文。</p> : <>
                <TaskTimeline
                  key={workspace + ":" + selected.item.id}
                  workspace={workspace}
                  taskId={selected.item.id}
                  onOpenRun={props.onOpenRun}
                  onOpenEvidence={props.onOpenEvidence}
                />
                <TaskContextPanel workspace={workspace} taskId={selected.item.id} onOpenRun={props.onOpenRun} />
              </>}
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
  goalTarget: GoalReconcileTarget | null;
  onOpenRecurringTask: (target: RecurringTaskTarget) => void;
}

interface TaskStatusCue {
  value: string;
  next: string;
  tone?: "attention" | "success";
}

const stepNames: Record<string, string> = {
  execute: "执行", verify: "程序验证", review: "独立审查", accept: "人工验收", script: "固定命令",
};

const stepStates: Record<string, string> = {
  succeeded: "已完成", failed: "失败", running: "运行中", pending: "未开始", uncertain: "待对账", cancelled: "已取消",
};

/** 下一步只解释当前持久事实，不推导权限或允许的控制。 */
function taskStatusCue(task: TaskDetail, item: TaskListItem, workflow: WorkflowInstanceView | undefined,
  liveWorkflow: WorkflowInstanceView | undefined, run: RunHistoryView | undefined, current: boolean, missingHistory: boolean, verificationFailed: boolean): TaskStatusCue {
  if (!current) return { value: "状态待刷新", next: "等待任务与目录的修订一致，再根据最新状态操作。", tone: "attention" };
  if (task.state === "completed") return { value: "任务已验收", next: "需要复核时，查看原运行证据。", tone: "success" };
  if (task.state === "cancelled") return { value: "任务已取消", next: "可展开运行记录，查看停止前已发生的步骤。" };
  if ((task.workflow_binding || task.assignments.length) && missingHistory) {
    return { value: "运行来源待核验", next: "刷新任务与运行列表。不要根据旧记录重复启动。", tone: "attention" };
  }
  const currentWorkflow = liveWorkflow && task.workflow_binding?.attached && liveWorkflow.task_id === task.id &&
    liveWorkflow.workflow_id === task.workflow_binding.workflow_id && liveWorkflow.workflow_id === item.workflow_id
    ? liveWorkflow : undefined;
  if (task.state === "active" && currentWorkflow && currentWorkflow.task_state !== "active") {
    return { value: "状态待刷新", next: "核对原记录。任务和工作流状态一致前，不要重复运行。", tone: "attention" };
  }
  const bound = Boolean(task.workflow_binding || item.workflow_id);
  const manualRun = bound ? undefined : run;
  if (workflow?.pending_reconcile || manualRun?.waiting_reconcile || workflow?.phase === "waiting_reconcile" ||
    workflow?.phase === "operation_unknown" || workflow?.operation_liveness === "unknown" || manualRun?.operation_liveness === "unknown") {
    return { value: "执行结果待核验", next: "先查看关联运行和副作用记录。未核实结果前不要重试。", tone: "attention" };
  }
  if (task.state === "paused" || workflow?.paused) {
    return { value: "已暂停", next: "复核当前记录，再决定是否恢复。" };
  }
  if (workflow?.pending_approval || manualRun?.waiting_approval) {
    return { value: "等待工具审批", next: "先查看请求的操作与影响范围，再决定允许还是拒绝。", tone: "attention" };
  }
  if (workflow?.phase === "waiting_human") {
    return { value: "等待人工验收", next: "核对验收条件和程序、独立审查证据，再决定是否通过。", tone: "attention" };
  }
  if (task.workflow_binding?.attached && (!workflow || workflow.phase === "binding_unconfirmed")) {
    return { value: "工作流绑定待核验", next: "核对已记录的工作流实例。不要根据绑定直接重试。", tone: "attention" };
  }
  if (workflow?.verification?.evaluation.verdict === "failed" || (!bound && verificationFailed)) {
    return { value: "验收验证未通过", next: "先看逐项证据，确认实测失败或证据缺失，再决定是否返工。", tone: "attention" };
  }
  const latest = task.assignments[task.assignments.length - 1];
  const manualFailureState = !bound && latest && latest.run_id === item.latest_run?.run_id
    ? manualTaskRunState(item, manualRun) : undefined;
  const failure = recordedTaskFailure(currentWorkflow, manualFailureState);
  if (failure) return failure;
  if (workflow?.finished) {
    return { value: "工作流已结束", next: "核对最终记录。工作流结束不等于任务已验收。" };
  }
  if (workflow?.operation_liveness === "in_flight" || manualRun?.operation_liveness === "in_flight") {
    return { value: "观察到执行中", next: "留在此页观察，或进入原运行查看进度。", tone: "success" };
  }
  if (workflow?.phase === "running" || manualRun?.state === "running") {
    return { value: "记录为运行中", next: "可查看运行记录。运行状态本身不证明进程仍存活。" };
  }
  if (task.workflow_binding && !task.workflow_binding.attached) {
    return { value: "已准备，未确认启动", next: "展开冻结绑定，核对计划和当前配置。准备记录不是执行许可。" };
  }
  if (workflow || task.assignments.length) {
    return { value: "未见任务验收记录", next: "查看关联运行或验收证据，确认已记录的结果。" };
  }
  return { value: "尚未分配运行", next: "查看目标与验收条件，再选择下一步。" };
}


const stepFeedbackDurationMs = 220;

interface ObservedSteps {
  taskId: string;
  workflowId: string;
  sequence: number;
  states: Map<string, string>;
  phase?: string;
}

/** 仅对同任务、同绑定的持久状态变化提供反馈。读屏提示不依赖动画，也不改变焦点。 */
function useObservedProgressFeedback(task: TaskDetail, workflow: WorkflowInstanceView | undefined, observable: boolean) {
  const previous = useRef<ObservedSteps | null>(null);
  const [reviewNotice, setReviewNotice] = useState("");
  const list = useRef<HTMLOListElement | null>(null);
  const playing = useRef<Animation[]>([]);

  useEffect(() => {
    const preference = window.matchMedia?.("(prefers-reduced-motion: no-preference)");
    const stop = () => {
      for (const animation of playing.current) animation.cancel();
      playing.current = [];
    };
    const onPreference = () => { if (!preference?.matches) stop(); };
    preference?.addEventListener?.("change", onPreference);
    return () => {
      preference?.removeEventListener?.("change", onPreference);
      stop();
    };
  }, []);

  useEffect(() => {
    const sequence = workflow?.sequence;
    // 先等详情和列表对齐，避免新列表回执先到、详情刷新又移除进度条。
    if (!observable || !workflow || !sequence || !workflow.steps.length ||
        !task.workflow_binding?.attached || task.workflow_binding.workflow_id !== workflow.workflow_id ||
        task.workflow?.workflow_id !== workflow.workflow_id || task.workflow.sequence !== sequence ||
        workflow.task_id !== task.id || task.workflow.task_id !== task.id ||
        task.workflow.phase !== workflow.phase) return;

    const prior = previous.current;
    const same = prior?.workflowId === workflow.workflow_id && prior.taskId === task.id;
    if (same && sequence <= prior.sequence) return;
    const states = new Map(workflow.steps.map((step) => [step.id, step.state]));
    previous.current = { taskId: task.id, workflowId: workflow.workflow_id, sequence, states, phase: workflow.phase };
    const waitingForReview = workflow.phase === "waiting_human" && !workflow.finished && !workflow.paused &&
      !workflow.pending_approval && !workflow.pending_reconcile && task.state === "active";
    if (!same || !waitingForReview) {
      setReviewNotice("");
    } else if (prior.phase && prior.phase !== "waiting_human" && prior.phase !== "binding_unconfirmed") {
      setReviewNotice("当前工作流已进入人工验收。请查看任务进度中的下一步。");
    }
    for (const animation of playing.current) animation.cancel();
    playing.current = [];
    if (!same || !window.matchMedia?.("(prefers-reduced-motion: no-preference)")?.matches) return;

    for (const marker of list.current?.querySelectorAll<HTMLElement>(".wb-task-step-line[data-step-id]") ?? []) {
      const id = marker.dataset.stepId;
      if (!id || !prior.states.has(id) || prior.states.get(id) === states.get(id) || typeof marker.animate !== "function") continue;
      playing.current.push(marker.animate(
        [{ opacity: 0.72, transform: "scaleY(1.85)" }, { opacity: 1, transform: "scaleY(1)" }],
        { duration: stepFeedbackDurationMs, easing: "ease-out" },
      ));
    }
  }, [task.id, task.state, task.workflow_binding, task.workflow, workflow, observable]);

  return { stepList: list, reviewNotice };
}

/** 摘要只计同一工作流的已记录步骤，以人工决定、核验缺口优先。 */
function TaskProgressSummary({ task, item, workflow, liveWorkflow, run, current, missingHistory, verificationFailed }: {
  task: TaskDetail;
  item: TaskListItem;
  liveWorkflow?: WorkflowInstanceView;
  workflow?: WorkflowInstanceView;
  run?: RunHistoryView;
  current: boolean;
  missingHistory: boolean;
  verificationFailed: boolean;
}) {
  const cue = taskStatusCue(task, item, workflow, liveWorkflow, run, current, missingHistory, verificationFailed);
  const observable = current && !missingHistory;
  const { stepList, reviewNotice } = useObservedProgressFeedback(task, liveWorkflow, observable);
  const steps = observable ? workflow?.steps ?? [] : [];
  const kindCounts = new Map<string, number>();
  const positions = new Map<string, number>();
  for (const step of steps) kindCounts.set(step.kind, (kindCounts.get(step.kind) ?? 0) + 1);
  const complete = steps.filter((step) => step.state === "succeeded").length;
  return (
    <section className="wb-task-overview" aria-label="任务进度摘要">
      <span className="wb-sr-only" role="status" aria-atomic="true">{reviewNotice}</span>
      <div className="wb-task-overview-heading">
        <h3>当前进度</h3>
        {steps.length > 0 && <span className="wb-task-step-count"><strong>{complete}</strong> / {steps.length} 步已完成</span>}
      </div>
      {steps.length > 0 && (
        <ol ref={stepList} className="wb-task-steps" aria-label="已记录的工作流步骤">
          {steps.map((step, i) => {
            const awaiting = step.kind === "accept" && i === workflow?.resume_index && workflow.phase === "waiting_human";
            const position = (positions.get(step.kind) ?? 0) + 1;
            positions.set(step.kind, position);
            const stepName = stepNames[step.kind];
            const name = !stepName ? "步骤 " + (i + 1) :
              (kindCounts.get(step.kind) ?? 0) > 1 ? stepName + " " + position : stepName;
            return <li className="wb-task-step" key={step.id} data-state={awaiting ? "uncertain" : step.state}>
              <span className="wb-task-step-line" aria-hidden="true" data-step-id={step.id} />
              <strong>{name}</strong>
              <span>{awaiting ? "待决定" : stepStates[step.state] ?? "待核验"}</span>
            </li>;
          })}
        </ol>
      )}
      <div className="wb-task-next" data-tone={cue.tone}>
        <div><span className="wb-task-dot" aria-hidden="true" /><strong>{cue.value}</strong></div>
        <p><span>下一步</span>{cue.next}</p>
      </div>
    </section>
  );
}

/** 只关联同一个已核验步骤与待对账运行，不把未知运行或历史记录当成当前目标。 */
function matchesGoalReconcile(workflow: WorkflowInstanceView | undefined, target: GoalReconcileTarget): boolean {
  const step = workflow?.steps[workflow.resume_index];
  return Boolean(workflow && workflow.workflow_id === target.workflowId && workflow.task_id === target.taskId &&
    !workflow.finished && workflow.sequence && workflow.operation_liveness !== "in_flight" &&
    step?.id === target.stepId && step.run_id === target.runId && step.run_phase !== "binding_unconfirmed" &&
    workflow.pending_reconcile?.run_id === target.runId && workflow.pending_reconcile.operation_id);
}

/** 在真实任务修订与当前 Workflow 链头上提供用户动作。 */
function TaskCenterDetail({
  workspace, item, liveInstance, liveRun, historyError, approvalsInFlight, onControlWorkflow,
  onOpenRun, onOpenEvidence, refresh, refreshCatalog, recurringTarget, goalTarget, onOpenRecurringTask,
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
  const reachedGoal = Boolean(goalTarget && !refreshing && detail?.id === goalTarget.taskId &&
    detail.revision === item.revision && detail.workflow_binding?.attached &&
    detail.workflow_binding.workflow_id === goalTarget.workflowId && matchesGoalReconcile(detail.workflow, goalTarget));
  useEffect(() => {
    if (reachedTarget || reachedGoal) heading.current?.focus();
  }, [reachedTarget, reachedGoal]);

  if (goalTarget) {
    if (refreshing) return <p role="status">正在核对关联的待对账运行。</p>;
    const workflow = detail?.workflow;
    const pending = workflow?.pending_reconcile;
    if (!reachedGoal || !detail || !workflow || !pending) {
      return <p role="alert">关联的待对账运行已变化或无法核实。请重新核验目标交接。</p>;
    }
    return (
      <article className="wb-wf-history-record wb-task-detail">
        <h2 ref={heading} tabIndex={-1}>{detail.definition.goal}</h2>
        <p role="status">这是关联运行重新读取时的待对账记录，不确认它仍是此前的操作。本页不能提交对账或运行控制。</p>
        <dl>
          <dt>工作流</dt><dd><code>{workflow.workflow_id}</code> · 序号 {workflow.sequence}</dd>
          <dt>步骤</dt><dd><code>{goalTarget.stepId}</code></dd>
          <dt>运行</dt><dd><code>{pending.run_id}</code></dd>
          <dt>本次读到的操作</dt><dd>{pending.tool_name} · <code>{pending.operation_id}</code></dd>
        </dl>
      </article>
    );
  }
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
  const parallelBatch = isParallelBatchV1Binding(detail.workflow_binding) || isParallelBatchV1Workflow(workflow) || isParallelBatchV1Workflow(item);
  const parallelV2 = parallelBatch || isParallelV2Binding(detail.workflow_binding) || isParallelV2Workflow(workflow) || isParallelV2Workflow(item);
  const parallelMismatch = item.id !== detail.id || item.workflow_id !== detail.workflow_binding?.workflow_id;
  const fresh = !refreshing && !busy && detail.revision === item.revision;
  const latest = parallelBatch ? undefined : detail.assignments[detail.assignments.length - 1];
  const settled = !parallelBatch && detail.assignments.every((assignment) => terminal.has(assignment.run_state ?? ""));
  const active = detail.state === "active";
  const reviewRun = !parallelBatch && workflow?.finished && workflow.finish_state === "completed" &&
    workflow.verification?.evaluation.verdict === "passed" ? workflow.verification.review_run_id : undefined;
  const manualRun = !parallelBatch && settled && latest?.verification.trusted ? latest.evidence?.run_id : undefined;
  const acceptanceRun = parallelV2 ? undefined : detail.workflow_binding ? instance && !historyError && reviewRun : manualRun;
  const approvalInFlight = approvalsInFlight.some((request) =>
    request.workflow_id === instance?.workflow_id && request.operation_id === instance?.pending_approval?.operation_id);

  const binding = detail.workflow_binding;
  const recurringReviewSeries = !parallelBatch && desktop.nativeTaskRecurringReviewAvailable?.() && binding?.attached &&
    binding.recurring_slot_index && binding.recurring_series_id ? binding.recurring_series_id : undefined;
  const recurringReviewBasis = recurringReviewSeries && !historyError ? taskRecurringReviewBasis(item, detail, instance, acceptanceRun || undefined) : undefined;
  const firstStartKey = !parallelV2 && active && binding && !binding.attached && binding.reviewed_plan_digest &&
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

  const submit = async (action: TaskControlRequest["action"], run_id?: string, reviewSeriesId?: string) => {
    if (parallelV2 || submitting.current || !fresh) return;
    setActionError("");
    const request: TaskControlRequest = { workspace, task_id: detail.id, revision: detail.revision, action, run_id };
    if (action === "complete" && recurringReviewBasis?.active && reviewSeriesId && reviewSeriesId === recurringReviewSeries) {
      request.review_recurring_series_id = reviewSeriesId;
    }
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
      else if (request.review_recurring_series_id) return result.recurring_review_observation_id;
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
    <article className="wb-wf-history-record wb-task-detail">
      <div className="wb-wf-history-top wb-task-detail-heading">
        <h2 ref={heading} tabIndex={-1}>{detail.definition.goal}</h2>
        <span className="wb-badge">{taskLabels[detail.state]}</span>
      </div>
      {parallelBatch ? <ParallelBatchV1StatusPanel task={detail} instance={workflow}
        stale={Boolean(historyError) || refreshing || detail.revision !== item.revision || parallelMismatch} />
      : parallelV2 ? <ParallelV2StatusPanel instance={workflow} binding={binding} taskState={detail.state} taskId={detail.id} workspaceHash={detail.workspace_hash}
        stale={Boolean(historyError) || refreshing || detail.revision !== item.revision || parallelMismatch} onOpenRun={onOpenRun} />
      : <TaskProgressSummary task={detail} item={item} workflow={workflow} liveWorkflow={instance} run={liveRun} current={!refreshing && detail.revision === item.revision} missingHistory={Boolean(historyError)}
        verificationFailed={Boolean(item.latest_run?.verification_failed && latest?.run_id === item.latest_run.run_id)} />}
      <details className="wb-task-disclosure">
        <summary>验收条件与任务标识</summary>
        <div className="wb-task-disclosure-body">
          {Boolean(detail.definition.acceptance?.length) ? (
            <ul aria-label="冻结验收条件">{detail.definition.acceptance.map((entry, i) => <li key={i}>{entry}</li>)}</ul>
          ) : <p>此任务没有记录单独的验收条件。</p>}
          <p>任务 <code>{detail.id}</code> · 修订 {detail.revision}</p>
        </div>
      </details>
      {!parallelV2 && fresh && active && !detail.workflow_binding && detail.assignments.length === 0 && (
        <TaskPlanReview key={`${workspace}|${detail.id}|${detail.revision}`} workspace={workspace} taskId={detail.id} revision={detail.revision} onOpenRecurringTask={onOpenRecurringTask} />
      )}
      {!parallelV2 && detail.workflow_binding && (
        <section aria-label="关联工作流">
          <h3>关联工作流</h3>
          {isClosedTask(detail.state) ? (
            <p>此任务{detail.state === "completed" ? "已验收" : "已取消"}。{workflow?.steps.length
              ? "可展开「阶段尝试」复核历史记录。"
              : "当前没有可核对的阶段记录。"}</p>
          ) : (
            <p>{workflow ? workflowPhaseLabel(workflow.finish_state ?? workflow.phase ?? "ready") : detail.workflow_binding.attached ? "绑定状态待核验" : "已记录准备绑定，暂无可核验的工作流实例"}{instance && stopLabel(instance) ? ` · ${stopLabel(instance)}` : ""}</p>
          )}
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
            <details className="wb-task-disclosure">
              <summary>逐项验收证据</summary>
              <div className="wb-task-disclosure-body">
                <WorkflowVerificationSummary report={workflow.verification} criteria={workflow.verification_criteria} onOpenRun={onOpenRun} />
              </div>
            </details>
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
      {!parallelV2 && detail.assignments.length > 0 && (
        <details className="wb-task-disclosure">
          <summary>手工运行记录 · {detail.assignments.length}</summary>
          <div className="wb-task-disclosure-body">
            <ul>{detail.assignments.map((assignment) => (
              <li key={assignment.run_id}>
                <button type="button" className="wb-ghost" onClick={() => onOpenRun(assignment.run_id)}>
                  查看运行 · {workflowPhaseLabel(assignment.run_state ?? assignment.phase)}
                  {assignment.run_id === liveRun?.run_id && stopLabel(liveRun) ? ` · ${stopLabel(liveRun)}` : ""}
                </button>
                {Boolean(assignment.verification.verification_seq) && (
                  <button type="button" className="wb-ghost" onClick={(event) => onOpenEvidence(assignment.run_id, event.detail === 0)}>
                    查看验证证据 #{assignment.verification.verification_seq}
                  </button>
                )}
              </li>
            ))}</ul>
          </div>
        </details>
      )}
      {!parallelV2 && detail.completion && <p>已验收证据 <button type="button" className="wb-ghost" onClick={(event) => onOpenEvidence(detail.completion!.run_id, event.detail === 0)}>查看原运行证据</button></p>}
      {parallelBatch ? <p>批次专属时间线与上下文尚未接线；不回落普通读取或控制。</p>
      : parallelV2 ? <p>普通任务时间线与上下文尚未接入 V2；请使用上方逐节点来源锚点。</p> : <>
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
        {recurringReviewSeries && binding ? (
          <TaskRecurringReviewAcceptance key={JSON.stringify([workspace, detail.id, binding.workflow_id, recurringReviewSeries])}
            workspace={workspace} taskId={detail.id} workflowId={binding.workflow_id} seriesId={recurringReviewSeries}
            revision={detail.revision} completed={detail.state === "completed"} basis={recurringReviewBasis}
            available={Boolean(active && acceptanceRun)} disabled={!fresh}
            accept={(series) => submit("complete", acceptanceRun || undefined, series)}
            inspect={desktop.readTaskRecurringReviewHint} />
        ) : active && acceptanceRun && (
          <button type="button" disabled={!fresh} onClick={() => void submit("complete", acceptanceRun)}>确认任务验收</button>
        )}
      </div></>}
      {actionError && <p role="alert">{actionError}</p>}
      {busy && <p role="status">正在提交任务操作</p>}
    </article>
  );
}
