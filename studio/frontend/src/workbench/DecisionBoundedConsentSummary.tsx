// [INPUT]: 来自可信原生 App 的独立预授权审阅与状态投影；不接收认证证明。
// [OUTPUT]: 两项确切操作、范围、期限及未执行/签发状态的纯展示。
// [POS]: 纯展示不连接桥接、授权、模型、执行或 Task 完成。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
// Author: fxbin

import type { BoundedConsentSlotView, BoundedConsentView } from "../desktop/types";

type RecordValue = Record<string, unknown>;
const record = (v: unknown): v is RecordValue => !!v && typeof v === "object" && !Array.isArray(v);
const digest = (v: unknown): v is string => typeof v === "string" && /^sha256:[0-9a-f]{64}$/.test(v) && !/^sha256:0+$/.test(v);
const hash = (v: unknown): v is string => typeof v === "string" && /^[0-9a-f]{64}$/.test(v) && !/^0+$/.test(v);
const taskID = (v: unknown): v is string => typeof v === "string" && /^task_[a-zA-Z0-9_-]{1,128}$/.test(v);
const prefix = "wf_task_parallel_v2_decision_through_review_bounded_v3_";
const states = ["pending", "authenticating", "issued", "cancelled", "revoked", "burned", "revoking", "expired"] as const;
const anchorKeys = ["challenge_id", "review_digest", "host_id", "workflow_id", "task_id", "task_revision", "goal_id", "goal_revision", "workspace_hash", "host_launch_sha256", "process_epoch_digest", "launch_review_digest", "prepared_task_digest", "goal_digest", "grant_digest", "issued_at", "expires_at", "slots", "start_attempted"];
const utcTime = (v: unknown): v is string => typeof v === "string" &&
  /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d{1,9})?Z$/.test(v) && Number.isFinite(Date.parse(v));

/** 只核对可见回执形状和两项原固定范围，不负责认证、许可或实际效果判定。 */
export function validBoundedConsentView(v: unknown, workspace: string): v is BoundedConsentView {
  if (!record(v) || v.version !== 3 || typeof workspace !== "string" || workspace.length === 0 || v.workspace !== workspace) return false;
  if (v.state === "unselected" || v.state === "unconfirmed") {
    return anchorKeys.every((key) => v[key] === undefined);
  }
  if (!states.some((s) => s === v.state) || !hash(v.challenge_id) ||
      typeof v.host_id !== "string" || !/^[0-9a-f]{32}$/.test(v.host_id) ||
      typeof v.workflow_id !== "string" || !v.workflow_id.startsWith(prefix) || !hash(v.workflow_id.slice(prefix.length)) ||
      !taskID(v.task_id) || !taskID(v.goal_id) || v.task_id === v.goal_id || v.task_revision !== 2 || v.goal_revision !== 1 ||
      ![v.review_digest,v.workspace_hash,v.host_launch_sha256,v.process_epoch_digest,v.launch_review_digest,v.prepared_task_digest,v.goal_digest].every(digest) ||
      (v.start_attempted !== undefined && typeof v.start_attempted !== "boolean") ||
      (v.grant_digest !== undefined && !digest(v.grant_digest)) ||
      (v.state === "issued" && !digest(v.grant_digest)) ||
      !utcTime(v.issued_at) || !utcTime(v.expires_at) ||
      Date.parse(v.expires_at) <= Date.parse(v.issued_at) || Date.parse(v.expires_at)-Date.parse(v.issued_at)>15*60*1000 ||
      !Array.isArray(v.slots) || v.slots.length !== 2) return false;
  const [writer, program] = v.slots;
  const slot = (row: unknown, index: number, step: string, tool: string): row is BoundedConsentSlotView =>
    record(row) && row.index === index && row.step_id === step && row.attempt === 1 && row.tool_name === tool &&
    digest(row.arguments_sha256) && typeof row.arguments_bytes === "number" && Number.isSafeInteger(row.arguments_bytes) && row.arguments_bytes > 0 &&
    row.arguments_bytes <= 4096 && digest(row.approval_scope_digest) && digest(row.expected_target_sha256) && row.expected_target_bytes === 15;
  return slot(writer,1,"worker","apply_patch") && slot(program,2,"program","exec_command") &&
    writer.expected_before === "absent" && program.expected_before === writer.expected_target_sha256 &&
    program.expected_target_sha256 === writer.expected_target_sha256 && writer.arguments_sha256 !== program.arguments_sha256 &&
    writer.approval_scope_digest !== program.approval_scope_digest;
}

const labels: Record<BoundedConsentView["state"], string> = {
  unselected: "尚无本进程审阅", unconfirmed: "准备回执未确认；停止，不重试",
  pending: "范围已核对，尚未同意", authenticating: "等待原生清单确认及本机身份验证",
  issued: "本机限定授权已签发，尚无执行证明", cancelled: "本次交互已取消；停止",
  revoked: "剩余授权已撤销；已发生的效果不会撤回", burned: "授权已失效或结果未知；停止，不重试",
  revoking: "撤销交互待确认；不继续执行", expired: "授权已到期；停止，不重试"
};

/** 纯显示实际核验元数据；没有按钮，也不允许把签发当作已执行或最终人工验收。 */
export default function DecisionBoundedConsentSummary({value,workspace}:{value:unknown;workspace:string}) {
  if (!validBoundedConsentView(value,workspace)) {
    return <p role="alert">无法核对本机限定授权；停止，不重试或转普通审批。</p>;
  }
  if (value.state==="unselected" || value.state==="unconfirmed") {
    return <p role={value.state==="unconfirmed"?"alert":"status"}>{labels[value.state]}。</p>;
  }
  return <section aria-label="本机限定两项授权审阅">
    <h3>{labels[value.state]}</h3>
    <p>工作区 <code>{value.workspace}</code> · 任务 <code>{value.task_id}</code> / 已准备修订 2；父目标 <code>{value.goal_id}</code> / 修订 1。</p>
    <p>同一进程 Host <code>{value.host_id}</code>；工作流 <code>{value.workflow_id}</code>。</p>
    <p>原审阅 <code>{value.review_digest}</code>；截止 <time dateTime={value.expires_at}>{value.expires_at}</time>，最长 15 分钟。</p>
    <ol>
      <li>仅在 <code>answer.txt</code> 不存在时创建确切 15 字节文件；不覆盖、不删除、不写其他文件。</li>
      <li>只有实际第一槽结果核实后，才允许一次固定 <code>/usr/bin/grep -x fixture-result answer.txt</code>（工作目录 .，无 shell，超时 1 秒，输出最多 1024 字节）。</li>
    </ol>
    <details><summary>原始范围摘要</summary>
      <p>Host 启动 <code>{value.host_launch_sha256}</code>；进程 <code>{value.process_epoch_digest}</code>；工作区 <code>{value.workspace_hash}</code>；启动审阅 <code>{value.launch_review_digest}</code>。</p>
      <p>准备任务 <code>{value.prepared_task_digest}</code>；目标 <code>{value.goal_digest}</code>。</p>
      {value.slots!.map((slot)=><p key={slot.index}>槽 {slot.index} · 参数 <code>{slot.arguments_sha256}</code> ({slot.arguments_bytes} 字节) · 范围 <code>{slot.approval_scope_digest}</code> · 预期结果 <code>{slot.expected_target_sha256}</code>。</p>)}
      {value.grant_digest && <p>原有授权回执摘要（非工具执行证明）：<code>{value.grant_digest}</code>。</p>}
    </details>
    <p>每槽最多一次；同意清单本身不启动模型或任务，不批准最终人工验收、推进目标、写入记忆。撤销、失效、过期或无法核对时停止，不自动重试或返回普通审批。</p>
  </section>;
}
