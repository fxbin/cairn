/**
 * [INPUT]: 仅原生用户明确提供的冻结非密钥验收包、当次专属只读核验及明确人工决定。
 * [OUTPUT]: 真实逐标准报告、Run 锚点与当前任务独立完成回执，核验不足无操作。
 * [POS]: 不扫描工作区，不读取凭据，不使用普通工作流控制、模型、Goal 或 Memory。
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 * Author: fxbin
 */
import { useEffect, useRef, useState } from "react";
import { desktop } from "../desktop/client";
import type { DecisionAcceptanceView } from "../desktop/types";
import { WorkflowVerificationSummary } from "./WorkflowVerificationSummary";

const maxBundleBytes = 512 * 1024;
const maxReviewBytes = 256 * 1024;
const roles = ["research-a", "research-b", "worker", "program", "review"];
const counts = [1, 1, 2, 0, 2];
const roleLabels = ["研究 A", "研究 B", "唯一写入", "固定程序验证", "独立审查"];
const digest = (s: unknown): s is string => typeof s === "string" && /^sha256:[0-9a-f]{64}$/.test(s) && /[1-9a-f]/.test(s.slice(7));
const hash = (s: unknown): s is string => typeof s === "string" && /^[0-9a-f]{64}$/.test(s) && /[1-9a-f]/.test(s);
const id = (s: unknown): s is string => typeof s === "string" && /^[A-Za-z0-9][A-Za-z0-9_-]{0,159}$/.test(s);
const bounded = (s: string, limit: number) => s.length > 0 && s.length <= limit && new TextEncoder().encode(s).length <= limit;


const record = (value: unknown): value is Record<string, unknown> =>
  Boolean(value && typeof value === "object" && !Array.isArray(value));
const text = (value: unknown): value is string =>
  typeof value === "string" && value.trim().length > 0;
const optionalText = (value: unknown) => value == null || typeof value === "string";

/** App 负责报告事实；桌面仍拒绝不能安全呈现的畸形传输结构。 */
export function validReportShape(value: unknown): boolean {
  if (!record(value) || !record(value.evaluation) || value.evaluation.verdict !== "passed" ||
      !Array.isArray(value.evaluation.criteria) || value.evaluation.criteria.length === 0 ||
      !value.evaluation.criteria.every((row) => record(row) && text(row.criterion_id) && text(row.verdict) &&
        optionalText(row.reason) && (row.required == null || typeof row.required === "boolean")) ||
      !record(value.coverage) || !Array.isArray(value.coverage.entries) || value.coverage.entries.length === 0 ||
      !value.coverage.entries.every((row) => record(row) && text(row.object_id) && text(row.status) && optionalText(row.reason)) ||
      !record(value.findings)) return false;
  const blocking = value.evaluation.blocking_findings;
  if (blocking != null && (!Array.isArray(blocking) || !blocking.every(text))) return false;
  return ["confirmed", "inconclusive", "rejected"].every((key) => {
    const rows = (value.findings as Record<string, unknown>)[key];
    return rows == null || (Array.isArray(rows) && rows.every((row) =>
      record(row) && text(row.id) && row.status === key && typeof row.description === "string"));
  });
}

/** 缺字段、错来源、畸形回执或通用流程状态一律不形成可提交审阅。 */
export function validDecisionAcceptance(v: unknown): v is DecisionAcceptanceView {
  if (!v || typeof v !== "object") return false;
  const a = v as DecisionAcceptanceView;
  if (a.version !== 1 || (a.status !== "waiting_human" && a.status !== "completed") ||
      !id(a.task_id) || !a.task_id.startsWith("task_") ||
      !id(a.goal_id) || !a.goal_id.startsWith("task_") || a.goal_id === a.task_id ||
      typeof a.workflow_id !== "string" || !a.workflow_id.startsWith("wf_task_parallel_v2_decision_through_review_v2_") ||
      !hash(a.workflow_id.slice("wf_task_parallel_v2_decision_through_review_v2_".length)) ||
      a.reviewed_task_revision !== 3 || a.goal_revision !== 1 || a.workflow_head_sequence !== 29 ||
      !hash(a.workflow_head_hash) || !digest(a.workspace_hash) || !digest(a.review_digest) ||
      !digest(a.acceptance_digest) || !digest(a.verification_digest) || !digest(a.research_provenance_digest) ||
      !digest(a.workspace_observation) || !digest(a.marker_sha256) || a.marker_bytes !== 15 ||
      a.actual_model_requests !== 6 || a.goal_advanced !== false || a.workflow_finished !== false ||
      !a.report_ref || a.report_ref.sha256 !== a.verification_digest || a.report_ref.media_type !== "application/json" ||
      !Number.isSafeInteger(a.report_ref.bytes) || a.report_ref.bytes <= 0 || a.report_ref.bytes > 64 * 1024 ||
      !Array.isArray(a.runs) || a.runs.length !== roles.length || !validReportShape(a.report)) return false;
  const seen = new Set<string>();
  for (let i = 0; i < roles.length; i++) {
    const r = a.runs[i];
    if (!r || r.step_id !== roles[i] || !id(r.run_id) || seen.has(r.run_id) ||
        r.model_requests !== counts[i] || r.physical_requests !== counts[i] ||
        r.creation_anchor?.seq !== 1 || !hash(r.creation_anchor.event_hash) ||
        !Number.isSafeInteger(r.run_head?.seq) || r.run_head.seq <= 1 || !hash(r.run_head?.event_hash) ||
        !r.output_ref || !digest(r.output_ref.sha256) || !Number.isSafeInteger(r.output_ref.bytes) || r.output_ref.bytes <= 0) return false;
    seen.add(r.run_id);
  }
  if (a.report.worker_run_id !== a.runs[2].run_id || a.report.program_run_id !== a.runs[3].run_id ||
      a.report.review_run_id !== a.runs[4].run_id) return false;
  if (a.status === "waiting_human") {
    return a.task_revision === 3 && a.human_accepted === false && a.task_completed === false &&
      typeof a.review_json === "string" && bounded(a.review_json, maxReviewBytes) && a.task_digest === undefined;
  }
  return a.task_revision === 4 && a.human_accepted === true && a.task_completed === true &&
    digest(a.task_digest) && a.review_json === undefined;
}

/** 同一只读选择才可显示本次完成回执；绝不从通过报告推断实际完成。 */
function sameReview(a: DecisionAcceptanceView, b: DecisionAcceptanceView): boolean {
  return a.task_id === b.task_id && a.goal_id === b.goal_id && a.workflow_id === b.workflow_id &&
    a.workspace_hash === b.workspace_hash && a.workflow_head_hash === b.workflow_head_hash &&
    a.review_digest === b.review_digest && a.acceptance_digest === b.acceptance_digest &&
    a.verification_digest === b.verification_digest && a.workspace_observation === b.workspace_observation &&
    a.research_provenance_digest === b.research_provenance_digest &&
    a.runs.every((r, i) => r.run_id === b.runs[i]?.run_id && r.run_head.event_hash === b.runs[i]?.run_head.event_hash);
}

/** 只在显式冻结包与真实原生 App 核验后显示一次独立人工验收。 */
export default function DecisionThroughReviewAcceptancePanel({ workspace }: { workspace: string }) {
  const [available, setAvailable] = useState(false);
  const [bundle, setBundle] = useState("");
  const [view, setView] = useState<DecisionAcceptanceView | null>(null);
  const [busy, setBusy] = useState<"read" | "commit" | "import" | null>(null);
  const [notice, setNotice] = useState("");
  const [failed, setFailed] = useState(false);
  const active = useRef(false);
  const generation = useRef(0);
  const operation = useRef<symbol | null>(null);
  const attempted = useRef(new Set<string>());
  const reviewedBundle = useRef("");

  useEffect(() => {
    active.current = true;
    let current = true;
    void desktop.decisionAcceptanceAvailable().then(
      (supported) => { if (current) setAvailable(supported === true); },
      () => { if (current) setAvailable(false); },
    );
    return () => { current = false; active.current = false; generation.current++; operation.current = null; reviewedBundle.current = ""; };
  }, [workspace]);

  if (!available) return null;

  const replaceBundle = (value: string) => {
    generation.current++;
    setBundle(value);
    reviewedBundle.current = "";
    setView(null);
    setNotice("");
    setFailed(false);
  };

  const chooseBundle = async (file: File | undefined) => {
    if (!file || operation.current) return;
    if (file.size <= 0 || file.size > maxBundleBytes) {
      replaceBundle("");
      setFailed(true);
      setNotice("冻结包超出大小限制。请选择本地不含密钥的 JSON 验收包。");
      return;
    }
    const token = Symbol("import");
    const serial = ++generation.current;
    operation.current = token;
    setBusy("import");
    setView(null);
    reviewedBundle.current = "";
    setBundle("");
    setNotice("");
    setFailed(false);
    try {
      const text = await file.text();
      if (!active.current || generation.current !== serial || operation.current !== token) return;
      if (!bounded(text, maxBundleBytes)) throw new Error("bounded");
      replaceBundle(text);
    } catch {
      if (active.current && generation.current === serial && operation.current === token) {
        setFailed(true);
        setNotice("未能读取所选冻结包。未访问任务或模型。");
      }
    } finally {
      if (active.current && operation.current === token) { operation.current = null; setBusy(null); }
    }
  };

  const inspect = async () => {
    if (operation.current || !bounded(bundle, maxBundleBytes)) return;
    const token = Symbol("read");
    const serial = ++generation.current;
    const exact = bundle;
    operation.current = token;
    setBusy("read");
    setView(null);
    reviewedBundle.current = "";
    setNotice("");
    setFailed(false);
    try {
      const result = await desktop.readDecisionAcceptance({ workspace, bundle_json: exact });
      if (!active.current || generation.current !== serial || operation.current !== token) return;
      if (!validDecisionAcceptance(result)) {
        setFailed(true);
        setNotice("原任务、验收报告或冻结范围未能核验；没有可提交的人工验收。");
        return;
      }
      reviewedBundle.current = exact;
      setView(result);
    } catch {
      if (active.current && generation.current === serial && operation.current === token) {
        setFailed(true);
        setNotice("未能核验原任务与报告。没有提交任何验收操作。");
      }
    } finally {
      if (active.current && operation.current === token) { operation.current = null; setBusy(null); }
    }
  };

  const accept = async () => {
    if (operation.current || !view || !validDecisionAcceptance(view) || view.status !== "waiting_human" ||
        !view.review_json || reviewedBundle.current !== bundle || attempted.current.has(view.review_digest)) return;
    const token = Symbol("accept");
    const serial = ++generation.current;
    const selected = view;
    const reviewJSON = view.review_json;
    operation.current = token;
    attempted.current.add(selected.review_digest);
    setBusy("commit");
    setNotice("");
    setFailed(false);
    try {
      const result = await desktop.acceptDecisionAndComplete({
        workspace, bundle_json: bundle, review_json: reviewJSON,
        review_digest: selected.review_digest, task_id: selected.task_id,
        task_revision: selected.task_revision, accept_and_complete: true,
      });
      if (!active.current || generation.current !== serial || operation.current !== token) return;
      if (!validDecisionAcceptance(result) || result.status !== "completed" || !sameReview(selected, result)) {
        setFailed(true);
        setNotice("未取得当前任务确切的完成回执。请重新冷核，不重复提交验收。");
        return;
      }
      setView(result);
      reviewedBundle.current = "";
    } catch {
      if (active.current && generation.current === serial && operation.current === token) {
        setFailed(true);
        setNotice("验收提交结果未确认。请重新冷核原任务；本页不会重复提交。");
      }
    } finally {
      if (active.current && operation.current === token) { operation.current = null; setBusy(null); }
    }
  };

  const canAccept = view?.status === "waiting_human" && !busy && !failed &&
    reviewedBundle.current === bundle && !attempted.current.has(view.review_digest);
  return (
    <details className="wb-task-disclosure">
      <summary>独立团队 · 人工验收</summary>
      <section className="wb-task-disclosure-body" aria-label="团队专属人工验收">
        <p>只核对当前工作区的原冻结验收包。此入口不启动任务、模型或工具，不读取普通工作流历史。</p>
        <p>选择或粘贴原始 JSON 验收包（不含密钥）：版本、工作区、独立状态目录、冻结的非密钥配置、原交接和启动审阅。</p>
        <input type="file" aria-label="选择非密钥冻结验收包" accept=".json,application/json" disabled={Boolean(busy)}
          onChange={(event) => { const selected = event.currentTarget.files?.[0]; event.currentTarget.value = ""; void chooseBundle(selected); }} />
        <label>
          <span>冻结验收包 JSON</span>
          <textarea rows={6} value={bundle} spellCheck={false} autoComplete="off" disabled={Boolean(busy)}
            onChange={(event) => replaceBundle(event.currentTarget.value)} />
        </label>
        <button type="button" className="wb-secondary" disabled={Boolean(busy) || !bounded(bundle, maxBundleBytes)}
          onClick={() => void inspect()}>{view ? "重新冷核当前任务" : "只读核验冻结包"}</button>
        {busy && <p role="status">{busy === "commit" ? "正在提交当前任务的独立人工验收…" : "正在核对明确选择…"}</p>}
        {notice && <p role={failed ? "alert" : "status"}>{notice}</p>}
        {view && (
          <section aria-label="本次核验的任务与证据">
            <h3>{view.status === "completed" ? "当前任务已人工验收并完成" : "验证通过，等待人工验收"}</h3>
            <p>任务 <code>{view.task_id}</code> · 当前修订 {view.task_revision}；父目标 <code>{view.goal_id}</code> · 原修订 {view.goal_revision}</p>
            <p>原工作流 <code>{view.workflow_id}</code> · 证据链头 {view.workflow_head_sequence} / <code>{view.workflow_head_hash}</code></p>
            <p>验证报告摘要 <code>{view.report_ref.sha256}</code>；验收标准摘要 <code>{view.acceptance_digest}</code></p>
            <p>实际结果 {view.marker_bytes} 字节 · <code>{view.marker_sha256}</code>；真实模型请求 {view.actual_model_requests}。</p>
            {/* 该私有状态根不属于普通 Run 入口：只显示已核验锚点，不跳到默认状态根。 */}
            <WorkflowVerificationSummary report={view.report} />
            <details>
              <summary>五个已核验运行的原始来源</summary>
              <ol aria-label="五个真实运行锚点">{view.runs.map((run, i) =>
                <li key={run.run_id}>{roleLabels[i]} · <code>{run.run_id}</code> · 模型请求 {run.model_requests}
                  <p>创建 #{run.creation_anchor.seq} <code>{run.creation_anchor.event_hash}</code>；终态 #{run.run_head.seq} <code>{run.run_head.event_hash}</code></p>
                  <p>原产物摘要 <code>{run.output_ref.sha256}</code></p></li>
              )}</ol>
            </details>
            {view.status === "waiting_human" ? (
              <>
                <p>写入和固定验证已拥有各自原审批。此决定是新的人工验收，只完成上述当前任务，不批准工具，不推进目标或下一任务，不写入记忆。</p>
                {canAccept ? <button type="button" className="wb-secondary" onClick={() => void accept()}>确认人工验收并仅完成此任务</button>
                  : attempted.current.has(view.review_digest) && <p role="status">这份审阅已提交过。本页只允许重新冷核，不重复提交。</p>}
              </>
            ) : <p>完成任务快照 <code>{view.task_digest}</code>。原验证证据链保持不变，未完成目标或启动下一任务。</p>}
          </section>
        )}
      </section>
    </details>
  );
}
