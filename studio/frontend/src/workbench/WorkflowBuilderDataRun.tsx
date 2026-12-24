/**
 * [INPUT]: 已冻结版本与用户逐根节点粘贴的小段文本；普通本地预览提前核对整包字节。
 * [OUTPUT]: 可确认的操作、依赖及实际文本结果，可选仅摘要回执。
 * [POS]: 默认本地运算；可选模型和排期均由独立范围确认。
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 * Author: fxbin
 */
import { useRef, useState } from "react";
import WorkflowBuilderArtifactInput from "./WorkflowBuilderArtifactInput";
import WorkflowBuilderModelData from "./WorkflowBuilderModelData";
import WorkflowBuilderDataSchedule from "./WorkflowBuilderDataSchedule";
import { desktop } from "../desktop/client";
import type { BuilderDataExecution, BuilderDataReview, BuilderDataRunRequest, BuilderReviewView } from "../desktop/types";

const operations: Record<string, string> = {
  normalize_text: "归一空白",
  join_text: "按依赖顺序拼接",
  require_nonempty: "检查每份输入非空",
};
const states: Record<string, string> = {
  completed: "已计算", failed: "校验失败", waiting_human: "等待人工", blocked_by_dependency: "被上游阻断",
};
const reasons: Record<string, string> = {
  empty_input: "存在空文本", output_limit_exceeded: "输出超过大小限制",
};

const maxDataBindingBytes = 16 * 1024;

/** 按桌面 Go JSON 编码口径计算本地文本绑定整包字节，不改传入文本。 */
function dataBindingBytes(bindings: BuilderDataRunRequest["bindings"]): number {
  const encoder = new TextEncoder();
  const decoder = new TextDecoder("utf-8", { ignoreBOM: true });
  const payload = JSON.stringify({ bindings: bindings.map(binding => binding.text === undefined ? binding : { ...binding, text: decoder.decode(encoder.encode(binding.text)) }) });
  return encoder.encode(payload.replace(/[<>&\u2028\u2029]/g, ch => "\\u" + ch.charCodeAt(0).toString(16).padStart(4, "0"))).length;
}

/** 明确预览并确认本地计算；切换冻结版本由父组件卸载。 */
export default function WorkflowBuilderDataRun({ workspace, draft }: { workspace: string; draft: BuilderReviewView }) {
  const [artifactLocked, setArtifactLocked] = useState(false);
  const [modelLocked, setModelLocked] = useState(false);
  const [seriesLocked, setSeriesLocked] = useState(false);
  const [inputRevision, setInputRevision] = useState(0);
  const [texts, setTexts] = useState(new Map<string, string>());
  const [review, setReview] = useState<{ request: BuilderDataRunRequest; view: BuilderDataReview } | null>(null);
  const [result, setResult] = useState<BuilderDataExecution | null>(null);
  const [record, setRecord] = useState(false);
  const [busy, setBusy] = useState(false);
  const inFlight = useRef(false);
  const [error, setError] = useState("");
  const nodes = draft.review.draft.nodes;
  const summarizeIDs = nodes.filter((node) => node.kind === "summarize").map((node) => node.id);
  const roots = nodes.filter((node) => node.kind === "analyse");
  const supported = roots.length > 0 && nodes.every((node) => {
    const count = node.depends_on?.length ?? 0;
    return node.kind === "analyse" ? count === 0 :
      node.kind === "summarize" || node.kind === "verify" ? count > 0 : node.kind === "human";
  });

  function makeRequest(): BuilderDataRunRequest {
    const bindings: BuilderDataRunRequest["bindings"] = [];
    for (const node of nodes) {
      if (node.kind === "analyse") bindings.push({ node_id: node.id, operation: "normalize_text", text: texts.get(node.id) });
      if (node.kind === "summarize") bindings.push({ node_id: node.id, operation: "join_text" });
      if (node.kind === "verify") bindings.push({ node_id: node.id, operation: "require_nonempty" });
    }
    return { workspace, draft_id: draft.id, revision: draft.revision, draft_digest: draft.review.digest, bindings };
  }

  const bindingBytes = dataBindingBytes(makeRequest().bindings);

  async function preview() {
    if (!supported || !roots.every((node) => texts.has(node.id)) || bindingBytes > maxDataBindingBytes || inFlight.current) return;
    const request = makeRequest();
    inFlight.current = true;
    setBusy(true);
    setError("");
    setReview(null);
    setResult(null);
    setRecord(false);
    try {
      const view = await desktop.previewStudioBuilderData(request);
      if (!view.digest || view.draft_id !== request.draft_id || view.draft_revision !== request.revision ||
        view.draft_digest !== request.draft_digest) throw new Error("unexpected review scope");
      setReview({ request, view });
    } catch {
      setError("无法预览。请核对冻结版本和输入，所有绑定整包合计不得超过 16 KiB。");
    } finally {
      inFlight.current = false;
      setBusy(false);
    }
  }

  async function run() {
    if (!review || inFlight.current) return;
    inFlight.current = true;
    setBusy(true);
    setError("");
    setReview(null);
    try {
      const next = await desktop.runStudioBuilderData({ ...review.request, confirmed_digest: review.view.digest, record_receipt: record });
      if (next.review.digest !== review.view.digest || next.review.draft_id !== review.view.draft_id ||
        next.review.draft_revision !== review.view.draft_revision || next.review.draft_digest !== review.view.draft_digest ||
        Boolean(next.receipt_digest) !== record) throw new Error("unexpected execution receipt");
      setResult(next);
    } catch {
      setError("未能确认计算结果。如选择过保存回执，不要把这个提示当成未写入。");
    } finally {
      inFlight.current = false;
      setBusy(false);
      setRecord(false);
    }
  }

  return <details>
    <summary>本地运行文本流程</summary>
    {!supported ? <p>这个版本的节点结构不支持本地文本运算，不会自动替换操作。</p> : <>
      <p>默认仅本地处理下面提供的文本，不读取项目或启动 Agent 任务。模型汇总与周期需要各自单独确认。</p>
      <fieldset disabled={busy || seriesLocked || modelLocked || artifactLocked}>
        {roots.map((node) => <label key={node.id}>{node.id} 的输入
          <textarea rows={2} maxLength={16384} value={texts.get(node.id) ?? ""} onChange={(event) => {
            if (inFlight.current) return;
            const value = event.target.value;
            setInputRevision((revision) => revision + 1);
            setTexts((previous) => new Map(previous).set(node.id, value));
            setReview(null); setResult(null); setError(""); setRecord(false);
          }} />
        </label>)}
        <p>本地绑定（含 JSON 字段） {bindingBytes} / {maxDataBindingBytes} 字节</p>
        {bindingBytes > maxDataBindingBytes && <p role="alert">普通本地绑定超过 16 KiB，请缩短输入后预览。</p>}
        <button type="button" disabled={!roots.every((node) => Boolean(texts.get(node.id))) || bindingBytes > maxDataBindingBytes} onClick={() => void preview()}>预览文本运算</button>
        {review && <>
          <ol aria-label="已审阅的文本运算">{review.view.steps.map((step) => <li key={step.node_id}>
            <strong>{step.node_id}</strong>：{step.operation ? operations[step.operation] ?? step.operation : "等待人工"}
            {step.depends_on?.length ? `（依赖 ${step.depends_on.join("、")}）` : null}
            {step.input_bytes !== undefined && <span> 输入 {step.input_bytes} 字节 <code>{step.input_digest}</code></span>}
          </li>)}</ol>
          <label><input type="checkbox" checked={record} onChange={(event) => setRecord(event.target.checked)} />保存本地摘要回执（不保存输入和输出原文）</label>
          <button type="button" onClick={() => void run()}>确认运行一次</button>
        </>}
      </fieldset>
      <WorkflowBuilderArtifactInput key={inputRevision} data={makeRequest()} locked={busy || seriesLocked || modelLocked}
        onLock={setArtifactLocked} />
      {roots.every((node) => Boolean(texts.get(node.id))) && <>
        <fieldset disabled={busy || modelLocked || artifactLocked}><WorkflowBuilderDataSchedule key={inputRevision} data={makeRequest()} setParentLocked={setSeriesLocked} /></fieldset>
        {summarizeIDs.length > 0 && <WorkflowBuilderModelData key={inputRevision} data={makeRequest()}
          availableNodes={summarizeIDs} locked={busy || seriesLocked || artifactLocked} onLock={setModelLocked} />}
      </>}
      {busy && <p role="status">正在处理文本运算请求</p>}
      {error && <p role="alert">{error}</p>}
      {result && <>
        {result.receipt_digest && <p>回执摘要：<code>{result.receipt_digest}</code></p>}
        <ol aria-label="实际文本运算结果">{result.results.map((node) => <li key={node.node_id}>
          <strong>{node.node_id}</strong>：{states[node.state] ?? "未知状态"}
          {node.reason && <span>（{reasons[node.reason] ?? node.reason}）</span>}
          {node.blocked_by?.length ? <span>（{node.blocked_by.join("、")}）</span> : null}
          {node.output !== undefined && <pre>{node.output}</pre>}
        </li>)}</ol>
      </>}
    </>}
  </details>;
}
