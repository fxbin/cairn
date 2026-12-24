/**
 * [INPUT]: 任务中心已确认的工作区、Task ID 和修订。
 * [OUTPUT]: 展示确定性计划、验收项和冻结限额；预算变更需重新核验，保存只记录已审草案，并保留在途保存与准备身份。
 * [POS]: 保存仅写草案，不调用 Provider、不启动运行。
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 * Author: fxbin
 */
import { useEffect, useRef, useState, type Dispatch, type SetStateAction } from "react";
import PlannerCandidateReview from "./PlannerCandidateReview";
import type { RecurringTaskTarget } from "./RecurringAutomationPanel";
import SavedTaskPlanReview, { type PlanReviewGate, type PlanReviewOperation } from "./SavedTaskPlanReview";
import { desktop } from "../desktop/client";
import type { TaskPlanBudgetSelection, TaskPlanPreviewView } from "../desktop/types";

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

/** 十进制字符串跨桥传递，无需把 uint64 转成 JavaScript number。 */
function validRequestLimit(value: string, allowZero = false): boolean {
  if (typeof value !== "string") return false;
  if (allowZero && value === "0") return true;
  return /^[1-9][0-9]{0,19}$/.test(value) && (value.length < 20 || value <= "18446744073709551615");
}

/** 只有与本次预算选择完全相同的回执才可用于保存。 */
function sameBudgetSelection(left: TaskPlanBudgetSelection | null, right: TaskPlanBudgetSelection | null): boolean {
  return !!left && !!right && left.mode === right.mode && left.expected_definition_revision === right.expected_definition_revision &&
    left.prior_limit === right.prior_limit && left.proposed_limit === right.proposed_limit;
}

/** 读取已观察修订的预览，预算变更需要单独重新核验后才能保存。 */
function Preview({ workspace, taskId, revision, onOpenRecurringTask, gate, candidateDraft, setCandidateDraft }: PreviewProps) {
  const [plan, setPlan] = useState<TaskPlanPreviewView | null>(null);
  const [failed, setFailed] = useState(false);
  const [saveStatus, setSaveStatus] = useState<"idle" | "pending" | "saved" | "unknown">("idle");
  const [budgetMode, setBudgetMode] = useState<TaskPlanBudgetSelection["mode"]>("preserve");
  const [budgetInput, setBudgetInput] = useState("");
  const [reviewedBudget, setReviewedBudget] = useState<TaskPlanBudgetSelection | null>(null);
  const [reviewingBudget, setReviewingBudget] = useState(false);
  const [budgetError, setBudgetError] = useState(false);
  const submission = useRef(false);
  const visible = useRef(false);
  const reviewGeneration = useRef(0);
  useEffect(() => {
    let current = true;
    visible.current = true;
    void desktop.previewTaskPlan({ workspace, task_id: taskId, task_revision: revision }).then(
      (result) => {
        if (!current) return;
        if (result.task_id !== taskId || result.task_revision !== revision) { setFailed(true); return; }
        const budget = result.budget_review;
        if (budget?.editable) {
          if (budget.mode !== "preserve" || !validRequestLimit(budget.prior_limit) ||
              budget.proposed_limit !== budget.prior_limit || !Number.isSafeInteger(result.expected_definition_revision) ||
              result.expected_definition_revision <= 0) {
            setFailed(true);
            return;
          }
          setBudgetInput(budget.prior_limit);
          setReviewedBudget({ mode: "preserve", expected_definition_revision: result.expected_definition_revision,
            prior_limit: budget.prior_limit, proposed_limit: budget.prior_limit });
        }
        setPlan(result);
      },
      () => { if (current) setFailed(true); },
    );
    return () => { current = false; visible.current = false; reviewGeneration.current++; };
  }, [workspace, taskId, revision]);

  if (failed) return <p role="alert">无法预览当前任务计划。请刷新任务后重试。</p>;
  if (!plan) return <p role="status">正在生成计划预览…</p>;

  const budget = plan.budget_review;
  const editable = budget?.editable === true;
  const proposedLimit = budgetMode === "preserve" ? budget?.prior_limit : budgetMode === "remove" ? "0" : budgetInput;
  const selection: TaskPlanBudgetSelection | null = editable && budget && proposedLimit !== undefined &&
    validRequestLimit(proposedLimit, budgetMode === "remove") &&
    (budgetMode !== "set" || proposedLimit !== budget.prior_limit)
    ? { mode: budgetMode, expected_definition_revision: plan.expected_definition_revision,
      prior_limit: budget.prior_limit, proposed_limit: proposedLimit } : null;
  const exactBudget = editable && sameBudgetSelection(selection, reviewedBudget);
  const legacySafe = !editable && (budget ? budget.prior_limit === "0" && budget.proposed_limit === "0" : plan.expected_definition_revision === 0);
  const safeRevisions = Number.isSafeInteger(plan.task_revision) && Number.isSafeInteger(plan.expected_definition_revision) &&
    Number.isSafeInteger(plan.definition.revision);
  const gateAvailable = gate.pending === null && !gate.preparationSettled;
  const canSave = safeRevisions && (exactBudget || legacySafe) && !reviewingBudget && saveStatus === "idle" && gateAvailable;

  const invalidateBudgetReview = () => {
    reviewGeneration.current++;
    setReviewedBudget(null);
    setBudgetError(false);
    setCandidateDraft(null);
  };

  const reviewBudget = async () => {
    if (!selection || reviewingBudget || submission.current || saveStatus !== "idle" || !gateAvailable) return;
    const chosen = selection;
    const token = ++reviewGeneration.current;
    setReviewedBudget(null);
    setBudgetError(false);
    setReviewingBudget(true);
    setCandidateDraft(null);
    try {
      const result = await desktop.previewTaskPlan({
        workspace, task_id: taskId, task_revision: revision, budget_selection: chosen,
      });
      if (!visible.current || token !== reviewGeneration.current) return;
      const reviewed = result.budget_review;
      if (result.task_id !== taskId || result.task_revision !== revision ||
          result.expected_definition_revision !== chosen.expected_definition_revision ||
          !reviewed?.editable || reviewed.mode !== chosen.mode || reviewed.prior_limit !== chosen.prior_limit ||
          reviewed.proposed_limit !== chosen.proposed_limit) throw new Error("budget review scope mismatch");
      setPlan(result);
      setReviewedBudget(chosen);
    } catch {
      if (visible.current && token === reviewGeneration.current) setBudgetError(true);
    } finally {
      if (visible.current && token === reviewGeneration.current) setReviewingBudget(false);
    }
  };

  const saveReviewed = async () => {
    if (submission.current || !canSave) return;
    const token = gate.begin("save");
    if (!token) return;
    submission.current = true;
    setSaveStatus("pending");
    try {
      const receipt = await desktop.saveReviewedTaskPlan({
        workspace, task_id: taskId, task_revision: plan.task_revision,
        expected_definition_revision: plan.expected_definition_revision, digest: plan.digest,
        ...(editable && reviewedBudget ? { budget_selection: reviewedBudget } : {}),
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
  const showPlanner = saveStatus === "idle" && gateAvailable && !reviewingBudget && (legacySafe || (exactBudget && budgetMode === "preserve"));
  const saveLabel = !editable ? "保存此审阅草案" : budgetMode === "preserve"
    ? `保留 ${budget?.prior_limit} 次请求上限并保存新修订` : budgetMode === "remove"
      ? "移除此计划请求上限并保存新修订" : `保存新限额 ${proposedLimit ?? ""} 次及新修订`;
  return (
    <section aria-label="任务计划审阅">
      <p>查看预览不会写入。保存只记录草案，不会调用模型或开始执行。</p>
      <p>任务修订 {plan.task_revision} · 已保存模板修订 {plan.expected_definition_revision || "无"} · 提议修订 {plan.definition.revision}</p>
      {editable && budget && saveStatus !== "saved" && (
        <fieldset disabled={reviewingBudget || saveStatus !== "idle" || !gateAvailable}>
          <legend>冻结的模型请求上限</legend>
          <p>原限额：{budget.prior_limit} 次。Worker 与独立审查共用逻辑模型请求数，不是 Token、HTTP 重试或费用。</p>
          <label><input type="radio" name={`budget-${taskId}`} checked={budgetMode === "preserve"} onChange={() => {
            setBudgetMode("preserve"); invalidateBudgetReview();
          }} />保留原限额</label>
          <label><input type="radio" name={`budget-${taskId}`} checked={budgetMode === "set"} onChange={() => {
            setBudgetMode("set"); invalidateBudgetReview();
          }} />修改限额</label>
          {budgetMode === "set" && <label>新限额<input type="text" inputMode="numeric" maxLength={20} value={budgetInput}
            onChange={(event) => { setBudgetInput(event.target.value); invalidateBudgetReview(); }} /></label>}
          <label><input type="radio" name={`budget-${taskId}`} checked={budgetMode === "remove"} onChange={() => {
            setBudgetMode("remove"); invalidateBudgetReview();
          }} />移除此计划的独立请求上限</label>
          {budgetMode === "remove" && <p>其他预算、策略和独立准备门仍有效；不会启动任务。</p>}
          {!exactBudget && <p role="status">选择已变化。保存前请重新核验新草案及其预算。</p>}
          {exactBudget && <p>本次已核验提议：{proposedLimit === "0" ? "无独立请求上限" : `${proposedLimit} 次请求`}。</p>}
          <button type="button" disabled={!selection || exactBudget || reviewingBudget} onClick={() => void reviewBudget()}>
            {reviewingBudget ? "正在重新核验…" : "重新核验预算提议"}
          </button>
          {budgetError && <p role="alert">未能核验新预算。请重新打开计划预览，确认最新模板修订。</p>}
        </fieldset>
      )}
      {!editable && !legacySafe && <p role="alert">当前界面无法安全确认此已保存计划的冻结限额，不能覆盖。请核对原计划并通过 CLI 显式审阅，或更新 Studio。</p>}
      {editable && !exactBudget && saveStatus !== "saved" && <p>以下步骤仅来自上次预览，尚未核验本次预算选择。</p>}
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
      {showPlanner && (
        <PlannerCandidateReview key={plan.digest} workspace={workspace} taskId={taskId} revision={revision}
          baseline={plan.digest} raw={candidateDraft?.digest === plan.digest ? candidateDraft.raw : ""}
          onRawChange={(raw) => setCandidateDraft(raw ? { digest: plan.digest, raw } : null)} />
      )}
      {gate.pending === "prepare" && <p role="status">正在记录准备状态，暂不能重新核验预算或保存另一份草案。</p>}
      {gate.preparationSettled && <p role="status">请刷新任务，核对准备结果后再决定是否修改计划。</p>}
      {saveStatus === "saved" ? <p role="status">已保存草案修订 {plan.definition.revision}，未启动任务。</p>
        : saveStatus === "unknown" ? <p role="alert">保存未获确认。请合上并重新打开审阅，核对最新已保存修订后再决定是否保存。</p>
          : <button type="button" className="wb-secondary" disabled={!canSave}
              onClick={() => void saveReviewed()}>
              {saveStatus === "pending" ? "正在保存草案…" : saveLabel}
            </button>}
      {savedRevision > 0 && saveStatus !== "pending" && saveStatus !== "unknown" && (
        <SavedTaskPlanReview key={savedRevision} workspace={workspace} taskId={taskId} taskRevision={revision} definitionRevision={savedRevision} gate={gate} onOpenRecurringTask={onOpenRecurringTask} />
      )}
    </section>
  );
}
