/**
 * [INPUT]: App 的 V2 typed 状态、原准备绑定、当前 Task 状态及显式只读 Run 跳转。
 * [OUTPUT]: 并列根和后续依赖的已观察事实、链头及人工门；不推断进程存活。
 * [POS]: 只读显示，不从线性恢复下标、未领取身份或旧快照导出操作许可。
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 * Author: fxbin
 */
import type { TaskDetail, TaskParallelNodeStatusV2, TaskParallelStatusV2, WorkflowInstanceView } from "../desktop/types";
import { WorkflowVerificationSummary } from "./WorkflowVerificationSummary";

const mode = "task-parallel-v2";
const ids = ["research-a", "research-b", "worker", "program", "review", "accept"] as const;
const states = new Set(["pending", "claimed", "bound", "uncertain", "succeeded", "failed", "cancelled"]);
const hasText = (value: unknown): value is string => typeof value === "string" && value.trim().length !== 0 && value.trim() === value;
const rawHash = (value: unknown): value is string => typeof value === "string" && /^[a-f0-9]{64}$/.test(value) && /[1-9a-f]/.test(value);
const singleWorkflowID = (value: unknown): value is string => typeof value === "string" && value.startsWith("wf_task_parallel_v2_") && rawHash(value.slice("wf_task_parallel_v2_".length));
const names: Record<string, string> = {
  "research-a": "研究 A（只读）", "research-b": "研究 B（只读）", worker: "唯一写入者", program: "固定程序验证",
  review: "独立审查（只读）", accept: "人工门（无 Run）",
};
type Binding = NonNullable<TaskDetail["workflow_binding"]>;

/** 保留命名空间亦须走专属只读边界；缺 mode / typed 数据不能借普通控制。 */
export function isParallelV2Workflow(value?: { workflow_id?: string; plan_mode?: string; parallel_v2?: unknown } | null): boolean {
  return Boolean(value && (value.plan_mode === mode || Object.prototype.hasOwnProperty.call(value, "parallel_v2") ||
    (typeof value.workflow_id === "string" && value.workflow_id.startsWith("wf_task_parallel_v2_"))));
}

/** 未核验的并行标识只用于屏蔽普通 Run 操作，不代表已创建或授权。 */
export function knownParallelV2RunIds(value?: WorkflowInstanceView | null): string[] {
  if (!isParallelV2Workflow(value)) return [];
  const out = new Set<string>();
  const add = (id: unknown) => { if (hasText(id)) out.add(id); };
  if (Array.isArray(value?.parallel_v2?.nodes)) for (const node of value.parallel_v2.nodes) add(node?.run_id);
  if (Array.isArray(value?.steps)) for (const step of value.steps) {
    add(step?.run_id);
    if (Array.isArray(step?.attempts)) for (const attempt of step.attempts) add(attempt?.run_id);
  }
  add(value?.pending_approval?.run_id);
  add(value?.pending_reconcile?.run_id);
  return [...out];
}

/** 准备但尚无实例时也不能显示旧首启按钮。 */
export function isParallelV2Binding(binding?: Binding): boolean {
  return isParallelV2Workflow(binding);
}

/** 只读校验传输对象的形状；任何缺失都不推断或补齐旧线性阶段。 */
export function readParallelV2Status(instance?: WorkflowInstanceView | null): TaskParallelStatusV2 | undefined {
  const data = instance?.parallel_v2;
  if (instance?.plan_mode !== mode || !singleWorkflowID(instance.workflow_id) || instance.resume_index !== -1 ||
      !hasText(instance.task_id) || !hasText(instance.workspace_hash) || !Number.isSafeInteger(instance.sequence) || (instance.sequence ?? 0) < 1 ||
      !["active", "paused", "completed", "cancelled"].includes(instance.task_state ?? "") ||
      !data || !rawHash(data.head_hash) || !Array.isArray(data.nodes) || data.nodes.length !== ids.length ||
      !Array.isArray(data.ready_nodes) || !Array.isArray(data.active_nodes)) return undefined;
  const ready = new Set(data.ready_nodes);
  const active = new Set(data.active_nodes);
  if (ready.size !== data.ready_nodes.length || active.size !== data.active_nodes.length ||
      [...ready, ...active].some((id) => !ids.some((expected) => expected === id)) ||
      [...ready].some((id) => active.has(id))) return undefined;
  const runIDs = new Set<string>();
  for (let i = 0; i < ids.length; i++) {
    const node = data.nodes[i];
    if (!node || node.step_id !== ids[i] || !states.has(node.state) ||
        (node.run_phase !== undefined && !hasText(node.run_phase)) ||
        (node.session_id !== undefined && typeof node.session_id !== "string") ||
        (node.output && !hasText(node.output.sha256))) return undefined;
    const unsettled = node.state === "claimed" || node.state === "bound" || node.state === "uncertain";
    if (unsettled !== active.has(node.step_id) || (ready.has(node.step_id) && (node.state !== "pending" || node.step_id === "accept"))) return undefined;
    if (node.step_id === "accept" || node.state === "pending") {
      if (node.run_id || node.claim_event_hash || node.creation_event_id || node.creation_anchor || node.run_head) return undefined;
    } else {
      if (!hasText(node.run_id) || runIDs.has(node.run_id) || !rawHash(node.claim_event_hash) || !hasText(node.creation_event_id)) return undefined;
      runIDs.add(node.run_id);
      if (node.state === "claimed") {
        if (node.creation_anchor || node.run_head) return undefined;
      } else if (!node.creation_anchor || !Number.isSafeInteger(node.creation_anchor.seq) || node.creation_anchor.seq < 1 || !rawHash(node.creation_anchor.event_hash)) return undefined;
      if (["succeeded", "failed", "cancelled", "uncertain"].includes(node.state) &&
          (!node.run_head || !Number.isSafeInteger(node.run_head.seq) || node.run_head.seq < 1 || !rawHash(node.run_head.event_hash))) return undefined;
      if (node.run_head && (!Number.isSafeInteger(node.run_head.seq) || node.run_head.seq < 1 || !rawHash(node.run_head.event_hash))) return undefined;
    }
  }
  if (typeof instance.finished !== "boolean") return undefined;
  if (instance.finished && (ready.size || active.size || !["completed", "failed", "cancelled"].includes(instance.finish_state ?? ""))) return undefined;
  if (!instance.finished && (instance.finish_state || !["parallel_ready", "parallel_unsettled", "parallel_join_ready", "parallel_blocked", "waiting_human"].includes(instance.phase ?? ""))) return undefined;
  if (instance.task_state === "completed" && (!instance.finished || instance.finish_state !== "completed")) return undefined;
  if (instance.phase === "waiting_human" || instance.finished && instance.finish_state === "completed") {
    const expectedGate = instance.finished ? "succeeded" : "pending";
    if (data.nodes[5].state !== expectedGate || data.nodes.slice(0, 5).some((node) => node.state !== "succeeded") ||
        !hasText(data.verification_digest) || !hasText(data.research_provenance_digest) || !hasText(data.workspace_observation) ||
        instance.verification?.evaluation?.verdict !== "passed" ||
        instance.verification.worker_run_id !== data.nodes[2].run_id ||
        instance.verification.program_run_id !== data.nodes[3].run_id ||
        instance.verification.review_run_id !== data.nodes[4].run_id) return undefined;
  }
  return data;
}

/** 只用 V2 原状态命名，不把未结算节点称为正在运行。 */
export function parallelV2PhaseLabel(instance: WorkflowInstanceView): string {
  if (!readParallelV2Status(instance)) return "V2 状态待核验";
  if (instance.finished) {
    if (instance.finish_state === "completed") return "工作流已完成";
    if (instance.finish_state === "failed") return "工作流失败";
    if (instance.finish_state === "cancelled") return "工作流已取消";
    return "终态待核验";
  }
  switch (instance.phase) {
    case "parallel_ready": return "有待领取节点";
    case "parallel_unsettled": return "存在未结算节点";
    case "parallel_join_ready": return "双研究已收束，唯一写入节点待领取";
    case "waiting_human": return "待另行人工决定";
    case "parallel_blocked": return "后续节点未就绪";
    default: return "V2 状态待核验";
  }
}

function nodeLabel(node: TaskParallelNodeStatusV2, ready: boolean, waitingHuman: boolean): string {
  if (node.step_id === "accept") {
    if (node.state === "succeeded") return "人工门已通过";
    if (node.state === "failed") return "人工门未通过";
    if (waitingHuman && node.state === "pending") return "待另行人工决定";
    return "等待前序证据";
  }
  switch (node.state) {
    case "pending": return ready ? "待领取" : "尚未就绪";
    case "claimed": return "已领取，绑定待确认";
    case "bound": return "已绑定，结算待确认";
    case "uncertain": return "结果未确认";
    case "succeeded": return "已成功结算";
    case "failed": return "已结算失败";
    case "cancelled": return "已取消";
    default: return "待核验";
  }
}

function runPhaseLabel(phase: string): string {
  switch (phase) {
    case "binding_unconfirmed": return "尚无已核验的 Run 绑定";
    case "creation_unconfirmed": return "Run 创建事实未在 V2 链确认";
    case "settlement_unconfirmed": return "Journal 有终态，V2 结算未确认";
    case "running": return "Journal 记录运行中（不证明仍存活）";
    case "waiting_approval": return "Journal 记录待原 Host 工具决定";
    case "waiting_reconcile": return "Journal 记录结果待核验";
    case "completed": return "Journal 记录完成";
    case "failed": return "Journal 记录失败";
    case "cancelled": return "Journal 记录取消";
    case "created": return "Journal 记录已创建";
    default: return phase;
  }
}

function exactNumber(value?: number): string {
  if (value === undefined) return "未提供";
  return Number.isSafeInteger(value) && value >= 0 ? String(value) : "超出精确显示范围，请查阅 CLI 原始 JSON";
}

/** 同时展示已领取和已观察事实；没有 Run 创建锚点时不提供跳转。 */
function ParallelNodeRow({ node, ready, waitingHuman, onOpenRun }: {
  node: TaskParallelNodeStatusV2; ready: boolean; waitingHuman: boolean; onOpenRun?: (id: string) => void;
}) {
  const settled = ["succeeded", "failed", "cancelled", "uncertain"].includes(node.state);
  return (
    <li className="wb-task-step" data-state={node.state} data-v2-node={node.step_id}>
      <strong>{names[node.step_id]}</strong>
      <p>{nodeLabel(node, ready, waitingHuman)}</p>
      {node.run_phase && <p>Run 观察：{runPhaseLabel(node.run_phase)}</p>}
      {node.run_id && (
        <div>
          <p>{node.creation_anchor ? "原 Run" : "预分配 Run 标识"} <code>{node.run_id}</code></p>
          {node.creation_anchor && onOpenRun && <button type="button" className="wb-ghost" onClick={() => onOpenRun(node.run_id!)}>查看原 Run</button>}
          <p>{node.step_id === "program" ? "固定程序不使用模型请求。" : <>冻结模型请求上限：{exactNumber(node.allowance)}；已观察请求数：{settled && node.run_head ? exactNumber(node.model_requests) : "尚无结算统计"}</>}</p>
          <details>
            <summary>来源锚点</summary>
            <dl>
              <dt>领取事件</dt><dd><code>{node.claim_event_hash}</code></dd>
              <dt>预分配创建事件</dt><dd><code>{node.creation_event_id}</code></dd>
              {node.session_id && <><dt>会话</dt><dd><code>{node.session_id}</code></dd></>}
              {node.creation_anchor && <><dt>已确认创建</dt><dd>#{node.creation_anchor.seq} <code>{node.creation_anchor.event_hash}</code></dd></>}
              {node.run_head && <><dt>已观察 Run 链头</dt><dd>#{node.run_head.seq} <code>{node.run_head.event_hash}</code></dd></>}
              {node.output && <><dt>结算输出摘要</dt><dd><code>{node.output.sha256}</code></dd></>}
            </dl>
          </details>
        </div>
      )}
    </li>
  );
}

/** 共享纯展示：仅消费已获得的 App 状态，不轮询、不执行、不提交决定。 */
export function ParallelV2StatusPanel({ instance, binding, stale = false, taskState, taskId, workspaceHash, onOpenRun }: {
  instance?: WorkflowInstanceView | null; binding?: Binding; stale?: boolean; taskState?: string;
  taskId?: string; workspaceHash?: string; onOpenRun?: (id: string) => void;
}) {
  const data = stale ? undefined : readParallelV2Status(instance);
  const prepared = !stale && !instance && binding?.plan_mode === mode && binding.attached === false &&
    singleWorkflowID(binding.workflow_id) && taskState === "active" && hasText(taskId) && hasText(workspaceHash);
  const matched = !binding || (binding.plan_mode === mode && binding.attached === true && instance?.workflow_id === binding.workflow_id);
  const verified = data && matched && (!taskState || taskState === instance?.task_state) &&
    (!taskId || (instance?.task_id === taskId && hasText(workspaceHash) && instance.workspace_hash === workspaceHash));
  return (
    <section className="wb-task-overview" data-testid="parallel-v2-status" aria-label="并行 V2 持久状态">
      <h3>并行 V2 · 只读事实</h3>
      {stale ? <p role="status">当前并行记录待核验；不以旧状态替代当前事实或提供导航。</p> : prepared ? (
        <div><p>已准备，尚未挂接；不代表可以启动或已创建 Run。</p><p>工作流 <code>{binding.workflow_id}</code></p>
          {binding.prepared_goal_sequence_digest && <p>准备清单摘要 <code>{binding.prepared_goal_sequence_digest}</code></p>}
        </div>
      ) : !verified || !instance ? (
        <p role="alert">无法核验并行 V2 typed 状态；不会使用旧线性状态替代。</p>
      ) : (
        <>
          <p>{parallelV2PhaseLabel(instance)} · 已结算通过 {data.nodes.filter((node) => node.state === "succeeded").length}/6 个阶段</p>
          <p>工作流 <code>{instance.workflow_id}</code> · 链序号 {exactNumber(instance.sequence)}</p>
          <p>就绪：{data.ready_nodes.length ? data.ready_nodes.map((id) => names[id]).join("、") : "无"}；未结算：{data.active_nodes.length ? data.active_nodes.map((id) => names[id]).join("、") : "无"}</p>
          <h4>两个并行研究根</h4>
          <ul aria-label="并行研究根" className="wb-task-steps">{data.nodes.slice(0, 2).map((node) => <ParallelNodeRow key={node.step_id} node={node} ready={data.ready_nodes.includes(node.step_id)} waitingHuman={false} onOpenRun={onOpenRun} />)}</ul>
          <h4>后续依赖阶段</h4>
          <ol aria-label="V2 后续依赖阶段" className="wb-task-steps">{data.nodes.slice(2).map((node) => <ParallelNodeRow key={node.step_id} node={node} ready={data.ready_nodes.includes(node.step_id)} waitingHuman={instance.phase === "waiting_human"} onOpenRun={onOpenRun} />)}</ol>
          <p>任务状态：{(taskState || instance.task_state) === "completed" ? "已验收" : (taskState || instance.task_state) === "cancelled" ? "已取消" : (taskState || instance.task_state) === "paused" ? "已暂停" : (taskState || instance.task_state) === "active" ? "尚未验收" : "待核验"}。工作流结束不等于 Task 已验收。</p>
          <details>
            <summary>工作流链头与独立报告锚点</summary>
            <dl>
              <dt>链头</dt><dd><code>{data.head_hash}</code></dd>
              {instance.host_launch_v1 && <><dt>原宿主启动摘要（不证明存活）</dt><dd><code>{instance.host_launch_v1.launch_sha256}</code></dd></>}
              {data.verification_digest && <><dt>验证报告摘要</dt><dd><code>{data.verification_digest}</code></dd></>}
              {data.research_provenance_digest && <><dt>研究来源摘要</dt><dd><code>{data.research_provenance_digest}</code></dd></>}
              {data.workspace_observation && <><dt>工作区观察版本</dt><dd><code>{data.workspace_observation}</code></dd></>}
            </dl>
          </details>
          {instance.verification && instance.verification.worker_run_id === data.nodes[2].run_id &&
            instance.verification.program_run_id === data.nodes[3].run_id && instance.verification.review_run_id === data.nodes[4].run_id &&
            instance.verification.evaluation && instance.verification.coverage && instance.verification.findings &&
            <WorkflowVerificationSummary report={instance.verification} criteria={instance.verification_criteria} onOpenRun={onOpenRun && ((id) => {
              if (data.nodes.some((node) => node.run_id === id && node.creation_anchor)) onOpenRun(id);
            })} />}
          {instance.finish_reason && <p>{instance.finish_reason}</p>}
        </>
      )}
      <p>本页不提供 V2 启动、暂停、继续、审批、返工、对账或任务验收。已显示的记录不授予任何执行权限。</p>
    </section>
  );
}
