/**
 * [INPUT]: App 工作流报告及打开持久 Run 的回调。
 * [OUTPUT]: 逐标准结论、覆盖状态、权威阻断与已复核发现的证据入口。
 * [POS]: 工作流历史的只读视图，验收权留在 App。
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 */
import type { WorkflowVerificationView } from "../desktop/types";

const verdictLabel: Record<string, string> = {
  passed: "通过",
  failed: "失败",
  unknown: "证据不足",
  waived: "已豁免",
  not_applicable: "不适用",
};

const coverageLabel: Record<string, string> = {
  selected: "待执行",
  pending: "待执行",
  running: "进行中",
  completed: "已覆盖",
  reused: "证据已复用",
  failed: "覆盖不足",
  skipped: "未执行",
};

// App 的报告含完整发现依据；兼容旧报告缺少新展示字段，不另读任何制品。
type Finding = NonNullable<WorkflowVerificationView["findings"]["confirmed"]>[number] & {
  target_id?: string;
  criterion_id?: string;
  severity?: string;
  location?: string;
  evidence_refs?: Array<{ sha256?: string }> | null;
  reviews?: Array<{ outcome?: string; rationale?: string; evidence_refs?: Array<{ sha256?: string }> | null }> | null;
};
type VerificationReport = Omit<WorkflowVerificationView, "evaluation" | "findings"> & {
  evaluation: Omit<WorkflowVerificationView["evaluation"], "criteria"> & {
    criteria: Array<WorkflowVerificationView["evaluation"]["criteria"][number] & { required?: boolean }> | null;
    blocking_findings?: string[] | null;
  };
  findings: { confirmed?: Finding[] | null; inconclusive?: Finding[] | null; rejected?: Finding[] | null };
};

const severityLabel: Record<string, string> = { info: "提示", low: "低", medium: "中", high: "高", critical: "致命" };
const findingStatusLabel: Record<string, string> = { confirmed: "已确认", inconclusive: "待复核", rejected: "经复核不成立" };

function evidenceDigests(refs?: Array<{ sha256?: string }> | null): string[] {
  return [...new Set((Array.isArray(refs) ? refs : []).flatMap((ref) =>
    typeof ref?.sha256 === "string" && /^sha256:[0-9a-fA-F]{64}$/.test(ref.sha256) ? [ref.sha256] : []))];
}

/** 显示与同一工作区版本绑定的验证报告。 */
export function WorkflowVerificationSummary({
  report,
  criteria = [],
  onOpenRun,
}: {
  report: VerificationReport;
  criteria?: Array<{ id: string; statement: string }>;
  onOpenRun?: (runId: string) => void;
}) {
  const { evaluation, coverage, findings } = report;
  const blocking = new Set(Array.isArray(evaluation.blocking_findings) ? evaluation.blocking_findings.filter((id) => typeof id === "string" && id) : []);
  const criterionRows = Array.isArray(evaluation.criteria) ? evaluation.criteria : [];
  const confirmed = Array.isArray(findings.confirmed) ? findings.confirmed : [];
  const unresolved = Array.isArray(findings.inconclusive) ? findings.inconclusive : [];
  const rejected = Array.isArray(findings.rejected) ? findings.rejected : [];
  const missingBlocking = [...blocking].filter((id) => !confirmed.some((finding) => finding.id === id && finding.status === "confirmed"));
  const evidence = [
    { label: "Worker", id: report.worker_run_id },
    { label: "程序验证", id: report.program_run_id },
    { label: "独立审查", id: report.review_run_id },
  ].filter((source): source is { label: string; id: string } => typeof source.id === "string" && Boolean(source.id.trim()));

  const criterionLabel = (id: string) => criteria.find((item) => item.id === id)?.statement ?? id;
  const renderFinding = (finding: Finding, expected: "confirmed" | "inconclusive" | "rejected") => {
    const status = finding.status === expected ? expected : "";
    const target = typeof finding.target_id === "string" && finding.target_id.trim()
      ? finding.target_id === report.worker_run_id ? { id: finding.target_id, label: "Worker" }
        : finding.target_id === report.program_run_id ? { id: finding.target_id, label: "程序验证" } : undefined
      : undefined;
    const blocks = status === "confirmed" && blocking.has(finding.id);
    const review = Array.isArray(finding.reviews) ? finding.reviews[finding.reviews.length - 1] : undefined;
    const matchingReview = status && review?.outcome === status ? review : undefined;
    const severity = typeof finding.severity === "string" && Object.prototype.hasOwnProperty.call(severityLabel, finding.severity) ? severityLabel[finding.severity] : "";
    const criterion = typeof finding.criterion_id === "string" && finding.criterion_id;
    const criterionKnown = criterion && criterionRows.some((item) => item.criterion_id === criterion);
    const rationale = typeof matchingReview?.rationale === "string" ? matchingReview.rationale : "";
    const originalRefs = evidenceDigests(finding.evidence_refs);
    const reviewRefs = evidenceDigests(matchingReview?.evidence_refs);
    return <li key={finding.status + ":" + finding.id}>
      <p><strong>{status ? findingStatusLabel[status] : "状态未核验"}</strong> · <code>{finding.id}</code>
        {blocks && <strong> · 阻断验收</strong>}
        {severity && <small> · 严重度：{severity}</small>}</p>
      <p>{finding.description}</p>
      {criterion && <p>{criterionKnown ? <>关联标准：{criterionLabel(criterion)} · </> : "关联标准未与本报告逐标准结论匹配："}<code>{criterion}</code></p>}
      {typeof finding.location === "string" && finding.location && <p>报告位置：<code>{finding.location}</code></p>}
      {target && (onOpenRun && status ? <button type="button" className="wb-ghost" aria-label={`查看发现 ${finding.id} 对应${target.label}`} onClick={() => onOpenRun(target.id)}>查看对应{target.label}</button>
        : <span>对应{target.label} · <code>{target.id}</code></span>)}
      {!target && <p>{typeof finding.target_id === "string" && finding.target_id ? "目标运行未与本报告的 Worker/程序验证匹配。" : "报告未提供目标运行。"}</p>}
      {(rationale || originalRefs.length > 0 || reviewRefs.length > 0) && <details>
        <summary>复核依据与证据摘要</summary>
        {rationale && <p>最后复核依据：{rationale}</p>}
        {originalRefs.map((hash) => <p key={"finding:"+hash}>原发现证据：<code>{hash}</code></p>)}
        {reviewRefs.map((hash) => <p key={"review:"+hash}>复核证据：<code>{hash}</code></p>)}
      </details>}
    </li>;
  };

  return (
    <section aria-label="任务验收报告" className="wb-wf-verification">
      <div className="wb-wf-history-top">
        <strong>验收报告</strong>
        <span className={"wb-badge " + (evaluation.verdict === "passed" ? "is-ok" : "is-warn")}>
          {verdictLabel[evaluation.verdict] ?? evaluation.verdict}
        </span>
      </div>
      {!Array.isArray(evaluation.criteria) && <p role="status">报告未提供逐标准结论。</p>}
      <ul>
        {criterionRows.map((criterion) => (
          <li key={criterion.criterion_id}>
            {criteria.find(({ id }) => id === criterion.criterion_id)?.statement ?? criterion.criterion_id}
            {" · "}{verdictLabel[criterion.verdict] ?? criterion.verdict}
            {typeof criterion.required === "boolean" && <small> · {criterion.required ? "必需" : "可选"}</small>}
            {criterion.reason && <small> · {criterion.reason}</small>}
          </li>
        ))}
      </ul>
      <div className="wb-wf-history-sub">
        {coverage.entries.map((entry) => (
          <span key={entry.object_id} title={entry.reason}>
            {entry.object_id === "program" ? "程序验证" : "独立审查"} · {coverageLabel[entry.status] ?? entry.status}{" "}
          </span>
        ))}
      </div>
      {missingBlocking.length > 0 && <p role="status">报告列出的阻断发现未匹配已确认条目：{missingBlocking.join("、")}</p>}
      {confirmed.length + unresolved.length > 0 && <ul aria-label="已确认与待复核发现">
        {confirmed.map((finding) => renderFinding(finding, "confirmed"))}
        {unresolved.map((finding) => renderFinding(finding, "inconclusive"))}
      </ul>}
      {rejected.length > 0 && <details>
        <summary>经复核不成立的发现（{rejected.length}）</summary>
        <ul aria-label="经复核不成立的原发现">{rejected.map((finding) => renderFinding(finding, "rejected"))}</ul>
      </details>}
      <div className="wb-wf-history-actions">
        {evidence.map(({ label, id }) =>
          onOpenRun ? (
            <button type="button" key={id} className="wb-ghost" onClick={() => onOpenRun(id)}>
              查看{label}
            </button>
          ) : (
            <span key={id} className="wb-hash-pill">{label} {id}</span>
          ),
        )}
      </div>
    </section>
  );
}
