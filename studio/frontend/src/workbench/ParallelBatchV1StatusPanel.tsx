/**
 * [INPUT]: App 的批次保留身份及已返回 Task/Workflow 元数据。
 * [OUTPUT]: 当前产品未接通可独立核验的批次状态；仅用于禁止旧线性操作。
 * [POS]: 不使用私有合成约束、材料正文或固定额度，不发送请求、不导航 Run。
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 * Author: fxbin
 */
import type { TaskDetail, WorkflowInstanceView } from "../desktop/types";

const mode = "task-parallel-batch-v1";
const prefix = "wf_task_parallel_v2_batch_v1_";
const secondMode = "task-parallel-batch-second-v2";
const secondPrefix = "wf_task_parallel_v2_batch_second_v2_";
type Binding = NonNullable<TaskDetail["workflow_binding"]>;
type BatchWorkflowMarker = { workflow_id?: string; plan_mode?: string; parallel_batch_v1?: unknown; parallel_batch_second_v2?: unknown; goal_parallel_batch_v1?: unknown };
const own = (value: object, key: string) => Object.prototype.hasOwnProperty.call(value, key);

/** 保留批族标记只作为负向保护，缺少完整实例不得降级到旧操作。 */
export function isSecondBatchWorkflowMarker(value?: BatchWorkflowMarker | null): boolean {
  return Boolean(value && (value.plan_mode === secondMode ||
    (typeof value.workflow_id === "string" && value.workflow_id.startsWith(secondPrefix)) ||
    own(value, "parallel_batch_second_v2")));
}

export function isParallelBatchV1Workflow(value?: BatchWorkflowMarker | null): boolean {
  return Boolean(value && (isSecondBatchWorkflowMarker(value) || value.plan_mode === mode ||
    (typeof value.workflow_id === "string" && value.workflow_id.startsWith(prefix)) ||
    own(value, "parallel_batch_v1") || own(value, "goal_parallel_batch_v1")));
}

export function isParallelBatchV1Binding(binding?: Binding): boolean {
  return isParallelBatchV1Workflow(binding);
}

/** 列出已返回的 Run 标识，仅用于阻止普通运行控制；不将预分配标识当成已创建。 */
export function knownParallelBatchRunIds(value?: WorkflowInstanceView | null): string[] {
  if (!isParallelBatchV1Workflow(value)) return [];
  const out = new Set<string>();
  const add = (id: unknown) => { if (typeof id === "string" && id.trim() && id.trim() === id) out.add(id); };
  for (const wire of [value?.parallel_batch_v1, value?.parallel_batch_second_v2]) {
    if (wire && typeof wire === "object" && "nodes" in wire && Array.isArray(wire.nodes))
      for (const node of wire.nodes) if (node && typeof node === "object" && "run_id" in node) add(node.run_id);
  }
  if (Array.isArray(value?.steps)) for (const step of value.steps) {
    add(step?.run_id);
    if (Array.isArray(step?.attempts)) for (const attempt of step.attempts) add(attempt?.run_id);
  }
  add(value?.pending_approval?.run_id);
  add(value?.pending_reconcile?.run_id);
  return [...out];
}

export function parallelBatchV1PhaseLabel(_instance: WorkflowInstanceView): string {
  return "并行批次状态当前不可独立核验";
}

/** 保留精确标识供人工查阅；未接通可复用的批次核验接口，不展示推测的运行事实。 */
export function ParallelBatchV1AttachedPanel({ instance, task, stale = false }: {
  instance?: WorkflowInstanceView | null; task?: TaskDetail; stale?: boolean;
}) {
  const id = task?.workflow_binding?.workflow_id ?? instance?.workflow_id;
  return <section className="wb-task-overview" aria-label="并行批次状态不可用" data-testid="parallel-batch-v1-status">
    <h3>并行批次 · 只读边界</h3>
    {typeof id === "string" && id && <p>工作流标识 <code>{id}</code></p>}
    <p role="status">{stale ? "当前来源待核验。" : "当前产品尚未接通可独立核验的批次状态视图。"}</p>
    <p>不从保留标识、旧线性记录或合成约束推断准备、运行、验收、额度、宿主活性或后项进度；本页不提供启动、审批、恢复、对账、验收或普通 Run 跳转。</p>
  </section>;
}

export default ParallelBatchV1AttachedPanel;
