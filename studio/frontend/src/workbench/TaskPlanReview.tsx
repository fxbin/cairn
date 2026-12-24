/**
 * [INPUT]: 任务中心已确认的工作区、Task ID 和修订。
 * [OUTPUT]: 展示确定性计划与验收项，保留同一计划的离线建议输入，允许显式保存已审阅草案，并保留在途保存与准备身份。
 * [POS]: 保存仅写草案，不调用 Provider、不启动运行。
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 * Author: fxbin
 */
import { useEffect, useRef, useState, type Dispatch, type SetStateAction } from "react";
import PlannerCandidateReview from "./PlannerCandidateReview";
import type { RecurringTaskTarget } from "./RecurringAutomationPanel";
import SavedTaskPlanReview, { type PlanReviewGate, type PlanReviewOperation } from "./SavedTaskPlanReview";
import { desktop } from "../desktop/client";
import type { TaskPlanPreviewView } from "../desktop/types";

const stepLabels: Record<string, string> = {
  execute: "执行任务",
  verify: "程序验证",
  review: "独立复核",
  accept: "人工验收",
};

interface TaskPlanReviewProps {
  workspace: string;
  taskId: string;
  revision: number;
  onOpenRecurringTask: (target: RecurringTaskTarget) => void;
}

interface CandidateDraft {
  digest: string;
  raw: string;
}

interface PreviewProps extends TaskPlanReviewProps {
  gate: PlanReviewGate;
  candidateDraft: CandidateDraft | null;
  setCandidateDraft: Dispatch<SetStateAction<CandidateDraft | null>>;
}

/** 工作区、任务或修订变更时，丢弃原审阅面板的内存输入。 */
export default function TaskPlanReview(props: TaskPlanReviewProps) {
  return <ReviewDisclosure key={JSON.stringify([props.workspace, props.taskId, props.revision])} {...props} />;
}

/** 只有用户展开时才读取计划；折叠保留在途动作，准备结算后等待任务回读。 */
function ReviewDisclosure(props: TaskPlanReviewProps) {
  const [open, setOpen] = useState(false);
  const [gateState, setGateState] = useState<{ pending: PlanReviewOperation | null; preparationSettled: boolean }>({ pending: null, preparationSettled: false });
  const inFlight = useRef<{ kind: PlanReviewOperation; token: symbol } | null>(null);
  const prepareSettled = useRef(false);
  // 同一任务修订的保存/准备共享明确操作身份，不因折叠重建。
  const gate: PlanReviewGate = {
    ...gateState,
    begin(kind) {
      if (inFlight.current || prepareSettled.current) return null;
      const token = Symbol(kind);
      inFlight.current = { kind, token };
      setGateState({ pending: kind, preparationSettled: false });
      return token;
    },
    finish(token) {
      const operation = inFlight.current;
      if (!operation || operation.token !== token) return;
      if (operation.kind === "prepare") prepareSettled.current = true;
      inFlight.current = null;
      setGateState({ pending: null, preparationSettled: prepareSettled.current });
    },
  };
  // 读取只决定草稿是否可见；关闭事件到达前的迟回执也不能删除手写输入。
  const [candidateDraft, setCandidateDraft] = useState<CandidateDraft | null>(null);
  return (
    <details onToggle={(event) => setOpen(event.currentTarget.open)}>
      <summary>审阅任务计划预览</summary>
      {(open || gate.pending !== null || gate.preparationSettled) && <Preview {...props} gate={gate} candidateDraft={candidateDraft} setCandidateDraft={setCandidateDraft} />}
    </details>
  );
}

/** 读取已观察修订的预览，明确区分提议步骤和验收结果。 */
function Preview({ workspace, taskId, revision, onOpenRecurringTask, gate, candidateDraft, setCandidateDraft }: PreviewProps) {
  const [plan, setPlan] = useState<TaskPlanPreviewView | null>(null);
  const [failed, setFailed] = useState(false);
  const [saveStatus, setSaveStatus] = useState<"idle" | "pending" | "saved" | "unknown">("idle");
  const submission = useRef(false);
  const visible = useRef(false);
  useEffect(() => {
    let current = true;
    visible.current = true;
    void desktop.previewTaskPlan({ workspace, task_id: taskId, task_revision: revision }).then(
      (result) => {
        if (!current) return;
        if (result.task_id !== taskId || result.task_revision !== revision) setFailed(true);
        else setPlan(result);
      },
      () => { if (current) setFailed(true); },
    );
    return () => { current = false; visible.current = false; };
  }, [workspace, taskId, revision]);

  if (failed) return <p role="alert">无法预览当前任务计划。请刷新任务后重试。</p>;
  if (!plan) return <p role="status">正在生成计划预览…</p>;

  const saveReviewed = async () => {
    if (submission.current || saveStatus !== "idle") return;
    const token = gate.begin("save");
    if (!token) return;
    submission.current = true;
    setSaveStatus("pending");
    try {
      const receipt = await desktop.saveReviewedTaskPlan({
        workspace, task_id: taskId, task_revision: plan.task_revision,
        expected_definition_revision: plan.expected_definition_revision, digest: plan.digest,
      });
      if (visible.current) {
        setSaveStatus(receipt.task_id === taskId && receipt.definition_revision === plan.definition.revision ? "saved" : "unknown");
      }
    } catch {
      if (visible.current) setSaveStatus("unknown");
    } finally {
      gate.finish(token);
    }
  };

  const criteria = plan.definition.verification?.criteria ?? [];
  const savedRevision = saveStatus === "saved" ? plan.definition.revision : plan.expected_definition_revision;
  return (
    <section aria-label="任务计划审阅">
      <p>查看预览不会写入。保存只记录草案，不会调用模型或开始执行。</p>
      <p>任务修订 {plan.task_revision} · 已保存模板修订 {plan.expected_definition_revision || "无"} · 提议修订 {plan.definition.revision}</p>
      <ol aria-label="计划步骤">
        {plan.definition.nodes.map((step) => (
          <li key={step.id}>
            <strong>{stepLabels[step.kind] ?? step.kind}</strong>
            {step.inputs?.length ? <p>依赖步骤：{step.inputs.join("、")}</p> : null}
            {step.prompt && <p style={{ whiteSpace: "pre-wrap" }}>{step.prompt}</p>}
          </li>
        ))}
      </ol>
      {criteria.length > 0
        ? <ul aria-label="程序验收条件">{criteria.map((criterion) => (
            <li key={criterion.id}>{criterion.statement}（{criterion.required ? "必需" : "可选"}{criterion.checks?.length ? `；检查：${criterion.checks.join("、")}` : ""}）</li>
          ))}</ul>
        : <p>此任务没有结构化程序检查，仍需人工验收。</p>}
      {saveStatus === "idle" && (
        <PlannerCandidateReview key={plan.digest} workspace={workspace} taskId={taskId} revision={revision}
          baseline={plan.digest} raw={candidateDraft?.digest === plan.digest ? candidateDraft.raw : ""}
          onRawChange={(raw) => setCandidateDraft(raw ? { digest: plan.digest, raw } : null)} />
      )}
      {gate.pending === "prepare" && <p role="status">正在记录准备状态，暂不能保存另一份草案。</p>}
      {gate.preparationSettled && <p role="status">请刷新任务，核对准备结果后再决定是否修改计划。</p>}
      {saveStatus === "saved" ? <p role="status">已保存草案修订 {plan.definition.revision}，未启动任务。</p>
        : saveStatus === "unknown" ? <p role="alert">保存未获确认。请合上并重新打开审阅，核对最新已保存修订后再决定是否保存。</p>
          : <button type="button" className="wb-secondary" disabled={saveStatus === "pending" || gate.pending !== null || gate.preparationSettled}
              onClick={() => void saveReviewed()}>
              {saveStatus === "pending" ? "正在保存草案…" : "保存此审阅草案"}
            </button>}
      {savedRevision > 0 && saveStatus !== "pending" && saveStatus !== "unknown" && (
        <SavedTaskPlanReview key={savedRevision} workspace={workspace} taskId={taskId} taskRevision={revision} definitionRevision={savedRevision} gate={gate} onOpenRecurringTask={onOpenRecurringTask} />
      )}
    </section>
  );
}
