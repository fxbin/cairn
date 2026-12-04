/**
 * [INPUT]: 已冻结版本、手工文本和单一汇总节点。
 * [OUTPUT]: 目的地、实际发出的两条消息及运算结果。
 * [POS]: 单独确认才发送，无工具、任务或排期；选择保存时仅记摘要。
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 * Author: fxbin
 */
import { useRef, useState } from "react";
import { desktop } from "../desktop/client";
import type { BuilderDataRunRequest, BuilderModelDataExecution, BuilderModelDataReview } from "../desktop/types";

const labels: Record<string, string> = {
  completed: "已处理", failed: "处理失败", waiting_human: "等待人工", blocked_by_dependency: "被上游阻断",
};

/** 模型处理与本地计算分开审阅；父组件在输入变化时重建本组件。 */
export default function WorkflowBuilderModelData({ data, availableNodes, locked, onLock }: {
  data: BuilderDataRunRequest;
  availableNodes: string[];
  locked: boolean;
  onLock: (locked: boolean) => void;
}) {
  const [structured, setStructured] = useState(false);
  const [record, setRecord] = useState(false);
  const [attempt, setAttempt] = useState("");
  const [artifactDigest, setArtifactDigest] = useState("");
  const [recordedID, setRecordedID] = useState("");
  const [node, setNode] = useState("");
  const [review, setReview] = useState<{ request: BuilderDataRunRequest; view: BuilderModelDataReview; attemptID?: string; structured: boolean; digest: string } | null>(null);
  const [result, setResult] = useState<BuilderModelDataExecution | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const inFlight = useRef(false);
  const modelOutput = result?.results.find((step) => step.node_id === node && step.state === "completed");

  async function saveArtifact() {
    if (locked || inFlight.current || !recordedID || !modelOutput?.output || !modelOutput.output_digest) return;
    inFlight.current = true;
    onLock(true);
    setBusy(true);
    setError("");
    try {
      const receipt = await desktop.saveStudioBuilderModelArtifact({
        workspace: data.workspace, attempt_id: recordedID, text: modelOutput.output,
      });
      if (receipt.attempt_id !== recordedID || receipt.output_digest !== modelOutput.output_digest || !receipt.digest) {
        throw new Error("unexpected artifact");
      }
      setArtifactDigest(receipt.digest);
    } catch {
      setError("未能确认制品保存。来源不匹配或产出需要脱敏时，原文不会保存。");
    } finally {
      inFlight.current = false;
      onLock(false);
      setBusy(false);
    }
  }

  async function submit(send: boolean) {
    const id = record ? attempt.trim() : "";
    if (locked || inFlight.current || !availableNodes.includes(node) || (send && !review) || (record && !id)) return;
    inFlight.current = true;
    onLock(true);
    setBusy(true);
    setError("");
    setReview(null);
    setResult(null);
    setRecordedID("");
    setArtifactDigest("");
    try {
      if (send && review) {
        const request = { ...review.request, confirmed_digest: review.digest };
        const execution = review.attemptID ?
          await desktop.runStudioBuilderModelAttempt({ ...request, attempt_id: review.attemptID, output_format: review.structured ? "summary_v1" : undefined }) :
          review.structured ? await desktop.runStudioStructuredBuilderModelData(request) : await desktop.runStudioBuilderModelData(request);
        if (execution.review_digest !== review.digest) throw new Error("scope mismatch");
        setRecordedID(review.attemptID ?? "");
        setResult(execution);
      } else {
        const request = { ...data, bindings: data.bindings.map((binding) =>
          binding.node_id === node && binding.operation === "join_text" ? { ...binding, operation: "summarize_with_model" } : binding) };
        const recording = id ? await desktop.previewStudioBuilderModelAttempt({ ...request, attempt_id: id, output_format: structured ? "summary_v1" : undefined }) : null;
        if (recording && (recording.attempt_id !== id || !recording.digest)) throw new Error("attempt mismatch");
        const view = recording ? recording.model : structured ?
          await desktop.previewStudioStructuredBuilderModelData(request) : await desktop.previewStudioBuilderModelData(request);
        if (structured ? view.output_format !== "summary_v1" : !!view.output_format) throw new Error("format mismatch");
        if (!view.digest || !view.destination || !view.payload || view.data.draft_id !== request.draft_id ||
          view.data.draft_revision !== request.revision || view.data.draft_digest !== request.draft_digest ||
          !view.data.steps.some((step) => step.node_id === node && step.operation === "summarize_with_model")) {
          throw new Error("scope mismatch");
        }
        setReview({ request, view, attemptID: recording?.attempt_id, structured, digest: recording?.digest ?? view.digest });
      }
    } catch {
      setError(send && review?.attemptID ? `未能确认结果。请先在模型尝试记录中查询 ${review.attemptID}，不要用新 ID 重发。` :
        send ? "未能确认本次处理结果。不要自动重试；重新预览后再决定。" :
        "未能预览。请确认原生宿主已独立启用已准入的 Chat Completions 模型，以及前序输入有效。");
    } finally {
      inFlight.current = false;
      setBusy(false);
      onLock(false);
    }
  }

  return <details>
    <summary>使用模型汇总（可选）</summary>
    <p>只替换一个汇总步骤。模型仅接收该步骤的前序文本，不读取项目、不开工具、不保存内容或启动排期。</p>
    <fieldset disabled={busy || locked}>
      <label>使用模型的汇总节点 <select value={node} onChange={(event) => {
        setNode(event.target.value);
        setReview(null); setResult(null); setRecordedID(""); setArtifactDigest(""); setError("");
      }}>
        <option value="">选择一个</option>
        {availableNodes.map((id) => <option key={id} value={id}>{id}</option>)}
      </select></label>
      <label><input type="checkbox" checked={structured} onChange={(event) => {
        setStructured(event.target.checked); setReview(null); setResult(null); setError("");
      }} />使用固定 JSON 摘要、要点和疑问</label>
      <label><input type="checkbox" checked={record} onChange={(event) => {
        setRecord(event.target.checked); setReview(null); setResult(null); setRecordedID(""); setArtifactDigest(""); setError("");
      }} />保存可查询的尝试与节点摘要，不保存原文</label>
      {record && <label>本次尝试 ID <input value={attempt} maxLength={128} onChange={(event) => {
        setAttempt(event.target.value); setReview(null); setResult(null); setRecordedID(""); setArtifactDigest(""); setError("");
      }} /></label>}
      <button type="button" disabled={!node || (record && !attempt.trim())} onClick={() => void submit(false)}>预览确切发送内容</button>
      {review && <section aria-label="模型发送范围">
        <p>目的地：<code>{review.view.destination}</code>，模型：{review.view.model}。下方是仅有的两条文本消息。</p>
        {review.structured && <p>只接受固定 JSON 格式，格式错误时下游不会接收到这次模型输出。</p>}
        <h4>固定的汇总要求</h4><pre>{review.view.instruction}</pre>
        <h4>实际发送的前序文本（JSON）</h4><pre>{review.view.payload}</pre>
        {review.attemptID && <p>记录 ID：{review.attemptID}。该 ID 不能重新发送，即使响应未得到确认。</p>}
        <button type="button" onClick={() => void submit(true)}>确认向该模型发送并运行一次</button>
      </section>}
    </fieldset>
    {busy && <p role="status">正在处理模型汇总请求</p>}
    {error && <p role="alert">{error}</p>}
    {recordedID && <p role="status">已保存摘要，查询 ID：{recordedID}</p>}
    {recordedID && modelOutput?.output && <div>
      <p>上面的尝试记录没有正文。另行保存才会把当前模型产出正文留在本机。</p>
      <button type="button" disabled={busy || locked || !!artifactDigest} onClick={() => void saveArtifact()}>保存模型产出正文到本机</button>
      {artifactDigest && <p role="status">制品摘要：<code>{artifactDigest}</code></p>}
    </div>}
    {result && <ol aria-label="模型流程实际结果">{result.results.map((step) => <li key={step.node_id}>
      <strong>{step.node_id}</strong>：{labels[step.state] ?? "未知"}
      {step.blocked_by?.length ? <span>（{step.blocked_by.join("、")}）</span> : null}
      {step.output !== undefined && <pre>{step.output}</pre>}
    </li>)}</ol>}
  </details>;
}
