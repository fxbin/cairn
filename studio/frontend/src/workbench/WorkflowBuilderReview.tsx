/**
 * [INPUT]: 当前工作区、显式目标与候选、手动带入的分工草案、草案修订及手填时间。
 * [OUTPUT]: 候选依赖、确认后冻结的版本和只读时间窗口。
 * [POS]: 预览本身不执行；Agent 启动必须经单独审阅。
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 * Author: fxbin
 */
import { useRef, useState } from "react";
import { desktop } from "../desktop/client";
import type { BuilderCandidateView, BuilderReviewView, BuilderSourceReviewView, BuilderTimingReviewRequest, BuilderTimingReviewView } from "../desktop/types";
import WorkflowBuilderAgentSeries from "./WorkflowBuilderAgentSeries";
import WorkflowBuilderAgent from "./WorkflowBuilderAgent";
import WorkflowBuilderCaseAssignment, { type CaseAssignmentEditorInput } from "./WorkflowBuilderCaseAssignment";
import WorkflowBuilderDataRun from "./WorkflowBuilderDataRun";
import WorkflowBuilderRehearsal from "./WorkflowBuilderRehearsal";

const sampleIntent = "整理两份已提供的模拟记录，汇总后交给我审阅。";
const sampleProposal = JSON.stringify({
  name: "模拟记录整理",
  nodes: [
    { id: "alpha", kind: "analyse", goal: "读取模拟记录一" },
    { id: "beta", kind: "analyse", goal: "读取模拟记录二" },
    { id: "summary", kind: "summarize", goal: "整理共同发现", depends_on: ["alpha", "beta"] },
    { id: "review", kind: "human", goal: "由人核对汇总", depends_on: ["summary"] },
  ],
}, null, 2);

/** 从明确候选进入审核和单独保存，再预览手填时隙。 */
export default function WorkflowBuilderReview({ workspace, onOpenRun, onOutcome }: { workspace: string; onOpenRun?: (id: string) => void; onOutcome?: () => void }) {
  const [draftId, setDraftId] = useState("");
  const [revision, setRevision] = useState("0");
  const [intent, setIntent] = useState("");
  const [proposal, setProposal] = useState("");
  const [candidate, setCandidate] = useState<BuilderCandidateView | null>(null);
  const [source, setSource] = useState<BuilderSourceReviewView | null>(null);
  const [first, setFirst] = useState("");
  const [interval, setInterval] = useState("");
  const [window, setWindow] = useState("");
  const [count, setCount] = useState("");
  const [draft, setDraft] = useState<BuilderReviewView | null>(null);
  const [timing, setTiming] = useState<{ request: BuilderTimingReviewRequest; view: BuilderTimingReviewView } | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [loadedCase, setLoadedCase] = useState(false);
  const editorPanel = useRef<HTMLDetailsElement>(null);
  const editorProposal = useRef<HTMLTextAreaElement>(null);
  const editorUnavailable = busy || Boolean(intent.trim() || proposal.trim());
  const version = Number(revision);
  const validTarget = draftId.trim() !== "" && revision.trim() !== "" && Number.isSafeInteger(version) && version >= 0;
  const graph = candidate ?? draft?.review;
  const nodes = new Map(graph?.draft.nodes.map((node) => [node.id, node]));
  const labels: Record<string, string> = {
    analyse: "分析", summarize: "整理", verify: "验证", human: "人工审批",
  };

  function clearTiming() {
    setTiming(null);
    setError("");
  }

  function clearDraft() {
    setDraft(null);
    setCandidate(null);
    setSource(null);
    setLoadedCase(false);
    clearTiming();
  }

  function loadCaseEditor(input: CaseAssignmentEditorInput) {
    if (input.workspace !== workspace || editorUnavailable) return;
    // 不修改冻结草案及保存目标；既有编辑器必须重新审阅，不接受此前摘要。
    setCandidate(null);
    setSource(null);
    setError("");
    setIntent(input.intent);
    setProposal(input.proposal);
    setLoadedCase(true);
    if (editorPanel.current) editorPanel.current.open = true;
    editorProposal.current?.focus();
  }

  async function reviewCandidate() {
    if (!validTarget || !intent.trim() || !proposal.trim() || busy) return;
    clearDraft();
    setBusy(true);
    try {
      const result = await desktop.previewWorkflowBuilderCandidate({ workspace, intent, proposal });
      if (!result.review_only || !result.digest) throw new Error("invalid candidate");
      setCandidate(result);
    } catch {
      setError("候选不符合草案格式。可先载入离线示例查看格式。");
    } finally {
      setBusy(false);
    }
  }

  async function inspectSource() {
    if (!validTarget || !intent.trim() || busy) return;
    clearDraft();
    setBusy(true);
    try {
      setSource(await desktop.previewWorkflowBuilderSource({ workspace, intent }));
    } catch {
      setError("没有可用于草案生成的已配置来源。仍可粘贴候选或使用离线示例。");
    } finally {
      setBusy(false);
    }
  }

  async function generateCandidate() {
    if (!source || !validTarget || busy) return;
    clearDraft();
    setBusy(true);
    try {
      const result = await desktop.generateWorkflowBuilderSource({ workspace, intent: source.intent, confirmed_digest: source.digest });
      if (!result.review.review_only || !result.review.digest || !result.proposal) throw new Error("invalid generated candidate");
      setIntent(source.intent);
      setProposal(result.proposal);
      setCandidate(result.review);
    } catch {
      setError("未能生成可审阅草案。没有保存草案或启用排期。");
    } finally {
      setBusy(false);
    }
  }

  async function saveCandidate() {
    if (!candidate || !validTarget || busy) return;
    clearTiming();
    setBusy(true);
    try {
      const target = draftId.trim();
      const result = await desktop.saveWorkflowBuilderCandidate({
        workspace, intent, proposal, draft_id: target, expected_revision: version, confirmed_digest: candidate.digest,
      });
      if (result.id !== target || result.revision !== version + 1 || !result.review.review_only || result.review.digest !== candidate.digest) {
        throw new Error("unverified save receipt");
      }
      setDraftId(result.id);
      setRevision(String(result.revision));
      setCandidate(null);
      setDraft(result);
    } catch {
      setError("未能确认保存结果。请核对目标草案和基准版本，再审阅候选。");
      setCandidate(null);
    } finally {
      setBusy(false);
    }
  }

  async function read() {
    if (!validTarget || version === 0 || busy) return;
    clearDraft();
    setBusy(true);
    try {
      const request = { workspace, draft_id: draftId.trim(), revision: version };
      const result = await desktop.readWorkflowBuilderReview(request);
      if (result.id !== request.draft_id || result.revision !== request.revision || !result.review.review_only) {
        throw new Error("unverified draft");
      }
      setDraft(result);
    } catch {
      setError("未读取到这个冻结版本。请核对当前工作区、草案 ID 和版本号。");
    } finally {
      setBusy(false);
    }
  }

  async function preview() {
    if (!draft || busy) return;
    clearTiming();
    const at = new Date(first);
    if (!Number.isFinite(at.getTime())) {
      setError("请选择有效的本地首次时间。");
      return;
    }
    setBusy(true);
    try {
      const request = {
        workspace, draft_id: draft.id, revision: draft.revision, draft_digest: draft.review.digest,
        first_at: at.toISOString(), interval_minutes: Number(interval), window_minutes: Number(window), count: Number(count),
      };
      setTiming({ request, view: await desktop.previewWorkflowBuilderTiming(request) });
    } catch {
      setError("无法预览。请核对时间窗口：最多 8 次，全部须在未来 24 小时内。");
    } finally {
      setBusy(false);
    }
  }

  return (
    <details className="wb-wf-history-record">
      <summary>流程草案与排期预览</summary>
      <p>复核候选或查看已保存的固定版本。生成、保存和启动分别确认，时间预览不注册排期。</p>
      <WorkflowBuilderCaseAssignment workspace={workspace} editorUnavailable={editorUnavailable} onLoadEditor={loadCaseEditor} />
      <fieldset disabled={busy}>
        <label>草案 ID <input value={draftId} onChange={(event) => { setDraftId(event.target.value); clearDraft(); }} /></label>
        <label>基准版本（新草案填 0） <input type="number" min="0" step="1" value={revision} onChange={(event) => { setRevision(event.target.value); clearDraft(); }} /></label>
        <button type="button" disabled={!validTarget || version === 0} onClick={() => void read()}>查看版本</button>
        <details ref={editorPanel}>
          <summary>输入候选</summary>
          <p>输入自然语言目标，并粘贴已有的候选 JSON。离线示例不会请求模型或保存文件。</p>
          {loadedCase && <p role="status">分工已带入，尚未保存。请核对草案 ID 和基准版本，再点「审阅候选」。</p>}
          <button type="button" onClick={() => {
            setIntent(sampleIntent); setProposal(sampleProposal); clearDraft();
          }}>填入离线示例</button>
          <label>目标 <textarea rows={2} maxLength={2048} value={intent} onChange={(event) => { setIntent(event.target.value); clearDraft(); }} /></label>
          <button type="button" disabled={!validTarget || !intent.trim()} onClick={() => void inspectSource()}>查看生成发送范围</button>
          {source && (
            <div>
              <p>目的地：{source.destination}；模型：{source.model}</p>
              <p>只发送下方目标和固定的草案格式说明，不发送文件、对话或工具。</p>
              <pre>{source.intent}</pre>
              <button type="button" onClick={() => void generateCandidate()}>确认发送并生成草案</button>
            </div>
          )}
          <label>候选 JSON <textarea ref={editorProposal} rows={6} maxLength={8192} value={proposal} onChange={(event) => { setProposal(event.target.value); clearDraft(); }} /></label>
          <button type="button" disabled={!validTarget || !intent.trim() || !proposal.trim()} onClick={() => void reviewCandidate()}>审阅候选</button>
        </details>
        {graph && (
          <>
            <h3>{graph.draft.name}{draft ? `（版本 ${draft.revision}）` : "（未保存）"}</h3>
            <ol aria-label="流程依赖层">
              {graph.dependency_waves.map((wave, index) => (
                <li key={wave.join(":")}>
                  第 {index + 1} 层
                  <ul>{wave.map((id) => {
                    const node = nodes.get(id);
                    return <li key={id}><strong>{id}</strong> {node && labels[node.kind]}：{node?.goal}
                      {Boolean(node?.depends_on?.length) && <span>（依赖 {node?.depends_on?.join("、")}）</span>}
                    </li>;
                  })}</ul>
                </li>
              ))}
            </ol>
            {candidate && <button type="button" onClick={() => void saveCandidate()}>确认保存为 {draftId.trim()} 的版本 {version + 1}</button>}
          </>
        )}
        {draft && (
          <>
            <p>冻结草案 ID：{draft.id}，版本 {draft.revision}。要绑定已审阅配方，请在任务中心的「有限周期自动化」中选择此草案。</p>
            <WorkflowBuilderAgent key={JSON.stringify([workspace, draft.id, draft.revision, draft.review.digest])} workspace={workspace} draft={draft} onOpenRun={onOpenRun} onOutcome={onOutcome} />
            <WorkflowBuilderDataRun key={JSON.stringify([workspace, draft.id, draft.revision, draft.review.digest])} workspace={workspace} draft={draft} />
            <label>首次时间（本地） <input type="datetime-local" value={first} onChange={(event) => { setFirst(event.target.value); clearTiming(); }} /></label>
            <label>间隔（分钟） <input type="number" min="1" max="1440" value={interval} onChange={(event) => { setInterval(event.target.value); clearTiming(); }} /></label>
            <label>窗口（分钟） <input type="number" min="1" max="1440" value={window} onChange={(event) => { setWindow(event.target.value); clearTiming(); }} /></label>
            <label>次数 <input type="number" min="2" max="8" value={count} onChange={(event) => { setCount(event.target.value); clearTiming(); }} /></label>
            <button type="button" disabled={!first || !interval || !window || !count} onClick={() => void preview()}>预览时间窗口</button>
            {timing && <ol aria-label="时间窗口（本地）">{timing.view.slots.map((slot) => (
              <li key={slot.index}><time dateTime={slot.at}>{new Date(slot.at).toLocaleString()}</time> 至 <time dateTime={slot.expires_at}>{new Date(slot.expires_at).toLocaleString()}</time>（不含结束时刻）</li>
            ))}</ol>}
            {timing && <WorkflowBuilderRehearsal key={timing.view.digest} graph={draft.review} request={timing.request} timing={timing.view} />}
          </>
        )}
      </fieldset>
      <WorkflowBuilderAgentSeries key={JSON.stringify([workspace, draft?.id, draft?.revision, draft?.review.digest])}
        workspace={workspace} draft={draft} onOpenRun={onOpenRun} onOutcome={onOutcome} />
      {busy && <p role="status">正在读取</p>}
      {error && <p role="alert">{error}</p>}
    </details>
  );
}
