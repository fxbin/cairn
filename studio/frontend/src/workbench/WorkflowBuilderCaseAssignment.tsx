// [INPUT]: 当前工作区、单一事项和两个角色的显式分工。
// [OUTPUT]: UTF-8 字段长度反馈与已核对的临时草案；明确带入时只转交普通候选文字。
// [POS]: 复用只读候选预览，不连接保存、排期或运行。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
// Author: fxbin
import { Fragment, useEffect, useId, useRef, useState } from "react";
import { desktop } from "../desktop/client";
import type { BuilderCandidateView } from "../desktop/types";

const fields = [
  { key: "name", label: "角色名称", limit: 64 },
  { key: "responsibility", label: "职责", limit: 160 },
  { key: "deliverable", label: "预期交付", limit: 120 },
] as const;
const roleNames = ["角色一", "角色二"] as const;
type Role = Record<(typeof fields)[number]["key"], string>;
const emptyRole = (): Role => ({ name: "", responsibility: "", deliverable: "" });
const phases: Record<string, string> = { analyse: "独立分工", summarize: "汇总", human: "人工核对" };

export interface CaseAssignmentEditorInput {
  workspace: string;
  intent: string;
  proposal: string;
}

interface Props {
  workspace: string;
  editorUnavailable: boolean;
  onLoadEditor: (input: CaseAssignmentEditorInput) => void;
}

// 只复制已核对的普通四节点草案字段，不转交预览摘要、模式、排期或回执。
function ordinaryCaseProposal(view: BuilderCandidateView): string | undefined {
  const draft = view.draft;
  const expected = [
    { id: "role-a", kind: "analyse", depends_on: [] },
    { id: "role-b", kind: "analyse", depends_on: [] },
    { id: "summary", kind: "summarize", depends_on: ["role-a", "role-b"] },
    { id: "review", kind: "human", depends_on: ["summary"] },
  ];
  if (!draft || typeof draft.name !== "string" || !draft.name.trim() || !Array.isArray(draft.nodes) ||
    draft.nodes.length !== expected.length) return;
  const nodes: BuilderCandidateView["draft"]["nodes"] = [];
  for (const [i, spec] of expected.entries()) {
    const node = draft.nodes[i];
    const deps = node?.depends_on ?? [];
    if (!node || node.id !== spec.id || node.kind !== spec.kind || typeof node.goal !== "string" || !node.goal.trim() ||
      !Array.isArray(deps) || deps.length !== spec.depends_on.length || deps.some((dep, index) => dep !== spec.depends_on[index])) return;
    nodes.push({
      id: spec.id, kind: spec.kind, goal: node.goal,
      ...(spec.depends_on.length ? { depends_on: spec.depends_on } : {}),
    });
  }
  const raw = JSON.stringify({ name: draft.name, nodes }, null, 2);
  if (new TextEncoder().encode(raw).length <= 8192) return raw;
}

// 切换工作区时替换整个表单，旧请求不能重新显示旧证据。
export default function WorkflowBuilderCaseAssignment(props: Props) {
  return <CaseAssignmentForm key={props.workspace} {...props} />;
}

function CaseAssignmentForm({ workspace, editorUnavailable, onLoadEditor }: Props) {
  const fieldIdPrefix = useId();
  const [intent, setIntent] = useState("");
  const [roles, setRoles] = useState(() => [emptyRole(), emptyRole()]);
  const [review, setReview] = useState<{ view: BuilderCandidateView; intent: string; generation: number; proposal: string } | null>(null);
  const [status, setStatus] = useState<"idle" | "loading" | "failed">("idle");
  const request = useRef({ generation: 0, pending: false });
  useEffect(() => () => { request.current.generation++; }, []);
  // 后端限制原始字段的 UTF-8 字节数，不能只依赖输入框的 UTF-16 maxLength。
  const roleLengths = roles.map((role) => fields.map(({ key, limit }) => {
    const bytes = new TextEncoder().encode(role[key]).length;
    return { bytes, tooLong: bytes > limit };
  }));
  const ready = Boolean(intent.trim()) && roles.every((role, index) => fields.every(({ key }, fieldIndex) =>
    role[key].trim() && !roleLengths[index][fieldIndex].tooLong));
  const successfulReview = status === "idle" ? review : null;
  const view = successfulReview?.view;
  const nodes = new Map(view?.draft.nodes.map((node) => [node.id, node]));
  const proposal = successfulReview?.proposal;

  function invalidate() {
    request.current.generation++;
    request.current.pending = false;
    setStatus("idle");
    setReview(null);
  }

  async function preview() {
    if (!ready || request.current.pending) return;
    invalidate();
    const generation = request.current.generation;
    request.current.pending = true;
    setStatus("loading");
    try {
      const result = await desktop.previewWorkflowBuilderCandidate({
        workspace, intent, proposal: JSON.stringify({ roles }), preview_mode: "case-assignment",
      });
      if (request.current.generation !== generation) return;
      const ordinary = result.review_only && result.digest ? ordinaryCaseProposal(result) : undefined;
      if (!ordinary || !Array.isArray(result.dependency_waves)) throw new Error("invalid preview");
      setReview({ view: result, intent, generation, proposal: ordinary });
      setStatus("idle");
    } catch {
      if (request.current.generation === generation) {
        setReview(null);
        setStatus("failed");
      }
    } finally {
      if (request.current.generation === generation) request.current.pending = false;
    }
  }

  function loadEditor() {
    if (editorUnavailable || request.current.pending || !successfulReview ||
      successfulReview.generation !== request.current.generation || !proposal) return;
    onLoadEditor({ workspace, intent: successfulReview.intent, proposal });
  }

  return <details>
    <summary>单事项双角色分工</summary>
    <p>为这件事填写两套不同的职责和交付。预览不会保存、启动任务或请求模型。</p>
    <form aria-label="单事项双角色分工" onSubmit={(event) => { event.preventDefault(); void preview(); }}>
      <label>事项目标 <input value={intent} maxLength={512} onChange={(event) => {
        const value = event.target.value;
        invalidate();
        setIntent(value);
      }} /></label>
      {roles.map((role, index) => <fieldset key={roleNames[index]}>
        <legend>{roleNames[index]}</legend>
        {fields.map(({ key, label, limit }, fieldIndex) => {
          const { bytes, tooLong } = roleLengths[index][fieldIndex];
          const errorId = `${fieldIdPrefix}-${index}-${key}-length`;
          return <Fragment key={key}><label>{label} <input value={role[key]} maxLength={limit}
            aria-invalid={tooLong || undefined} aria-describedby={tooLong ? errorId : undefined} onChange={(event) => {
              const value = event.target.value;
              invalidate();
              setRoles((prior) => prior.map((item, roleIndex) => roleIndex === index ? { ...item, [key]: value } : item));
            }} /></label>
            {tooLong && <span id={errorId} role="alert">当前 {bytes} 字节，最多 {limit} 个 UTF-8 字节，请缩短。</span>}
          </Fragment>;
        })}
      </fieldset>)}
      <button type="submit" className="wb-secondary" disabled={!ready || status === "loading"}>预览分工</button>
    </form>
    {status === "loading" && <p role="status">正在核对分工…</p>}
    {status === "failed" && <p role="alert">未生成预览。请检查两个角色是否重名、职责是否重复，或缩短目标和分工后重试。</p>}
    {view && <section aria-label="已核对的分工预览">
      <h3>{view.draft.name}（仅预览）</h3>
      <ol aria-label="分工依赖">
        {view.dependency_waves.map((wave) => <li key={wave.join(":")}>
          <ul>{wave.map((id) => {
            const node = nodes.get(id);
            return node && <li key={id}><strong>{phases[node.kind] ?? node.kind}</strong>：{node.goal}</li>;
          })}</ul>
        </li>)}
      </ol>
      {proposal && <>
        <button type="button" className="wb-secondary" disabled={editorUnavailable} onClick={loadEditor}>带入候选编辑器</button>
        {editorUnavailable && <p>候选编辑器正在使用或已有输入。带入不会覆盖已有内容。</p>}
      </>}
    </section>}
  </details>;
}
