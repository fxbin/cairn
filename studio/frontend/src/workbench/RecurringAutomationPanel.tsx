/**
 * [INPUT]: 当前已审阅配方、可选冻结草案与用户填写的有限周期。
 * [OUTPUT]: 手动查询的等待提示、已核验时隙和精确的确认、撤销状态。
 * [POS]: 独立确认实际前台启动，不启后台服务，不替代运行事实。
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 * Author: fxbin
 */
import { useEffect, useRef, useState } from "react";
import { desktop } from "../desktop/client";
import type { BuilderReviewView, RecurringScheduleRequest, RecurringScheduleDesktopView, RecurringSlotResultView, RecurringStartReview, RecurringAutomationControlView } from "../desktop/types";

export interface RecurringTaskTarget {
  taskId: string;
  workflowId?: string;
}

interface RecurringProps {
  workspace: string;
  taskId: string;
  taskRevision: number;
  definitionRevision: number;
  planDigest: string;
  ready: boolean;
  onOpenTask: (target: RecurringTaskTarget) => void;
}

const states: Record<string, string> = {
  preview: "待确认",
  confirmed: "已确认（不是运行状态）",
  revoked: "已撤销",
  expired: "已过期",
  clock_before_confirmation: "系统时间早于确认记录",
};

const reviewSources: Record<string, string> = {
  task_and_criteria: "任务目标与验收标准",
  policy_visible_context: "策略允许进入会话的项目上下文",
  permitted_tool_results: "获准工具读取的内容及结果",
  verification_and_changes: "程序验证证据和工作区变更",
  permitted_workspace_reads: "获准读取的工作区内容",
};

const startBlockers: Record<string, string> = {
  required_admission_disabled: "需要开启强制模型准入",
  additional_capabilities: "当前启用的额外能力不在这次启动范围内",
  model_admission_unverified: "两段模型都必须通过当前配置的准入核验",
};

const foregroundStates: Record<string, string> = {
  active: "已收到前台请求，可能仍在等待时隙",
  cancel_requested: "已请求取消，等待收尾",
  canceled: "前台循环已取消，已写入的结果不变",
  stopped_requires_readback: "已停止，请核对各时隙和工作流",
  no_future_slot: "未运行：没有剩余未来时隙",
  finished: "前台循环已结束，任务结果以时隙记录为准",
  not_observed: "当前进程没有这个句柄，不代表没有历史记录",
};

const slotStates: Record<string, string> = {
  unclaimed: "未找到领取记录",
  claimed_needs_reconciliation: "已领取，需核对后续状态",
  prepared: "任务已准备，尚未核验到关联工作流",
  workflow_linked: "已核验关联工作流",
};

/** 领取记号本身不是可导航的任务事实。 */
function canOpenTask(result: RecurringSlotResultView): boolean {
  return Boolean(result.task_id && (result.state === "prepared" ||
    (result.state === "workflow_linked" && result.workflow_id)));
}

/** 先展示实际时隙，再用完全相同的输入确认；读取和撤销不依赖预览。 */
export default function RecurringAutomationPanel(props: RecurringProps) {
  const [linkDraft, setLinkDraft] = useState(false);
  const [draftId, setDraftId] = useState("");
  const [draftRevision, setDraftRevision] = useState("");
  const [matchedDraft, setMatchedDraft] = useState<BuilderReviewView | null>(null);
  const [seriesId, setSeriesId] = useState("");
  const [first, setFirst] = useState("");
  const [interval, setInterval] = useState("60");
  const [window, setWindow] = useState("5");
  const [count, setCount] = useState("2");
  const [view, setView] = useState<RecurringScheduleDesktopView | null>(null);
  const [reviewed, setReviewed] = useState<RecurringScheduleRequest | null>(null);
  const [foreground, setForeground] = useState<RecurringAutomationControlView | null>(null);
  const [startReview, setStartReview] = useState<RecurringStartReview | null>(null);
  const [slotResult, setSlotResult] = useState<RecurringSlotResultView | null>(null);
  const [busy, setBusy] = useState(false);
  const [readingReceipt, setReadingReceipt] = useState(false);
  const [error, setError] = useState("");
  const inFlight = useRef(false);
  const mounted = useRef(false);
  useEffect(() => {
    mounted.current = true;
    return () => { mounted.current = false; };
  }, []);
  const series = seriesId.trim();

  function invalidate() {
    setMatchedDraft(null);
    setView(null);
    setReviewed(null);
    setStartReview(null);
    setForeground(null);
    setSlotResult(null);
    setError("");
  }

  async function perform(action: "preview" | "confirm" | "read" | "revoke") {
    if (inFlight.current || !series) return;
    inFlight.current = true;
    setBusy(true);
    setError("");
    setSlotResult(null);
    setStartReview(null);
    const lookup = { workspace: props.workspace, task_id: props.taskId, series_id: series };
    try {
      let next: RecurringScheduleDesktopView;
      let expectedDraft: RecurringScheduleRequest | undefined;
      if (action === "preview") {
        const firstAt = new Date(first);
        if (!props.ready || !Number.isFinite(firstAt.getTime())) {
          setError("请先核验源草案，并选择有效的本地开始时间。");
          return;
        }
        let draft: BuilderReviewView | null = null;
        if (linkDraft) {
          const id = draftId.trim();
          const revision = Number(draftRevision);
          if (!id || !Number.isSafeInteger(revision) || revision < 1) {
            setError("请填写冻结草案 ID 和确切版本。");
            return;
          }
          draft = await desktop.readWorkflowBuilderReview({ workspace: props.workspace, draft_id: id, revision });
          if (draft.id !== id || draft.revision !== revision || !draft.review.review_only || !draft.review.digest) {
            throw new Error("draft scope mismatch");
          }
        }
        const request: RecurringScheduleRequest = {
          ...lookup, task_revision: props.taskRevision, definition_revision: props.definitionRevision,
          plan_digest: props.planDigest, first_at: firstAt.toISOString(), interval_minutes: Number(interval),
          window_minutes: Number(window), count: Number(count),
          ...(draft ? { draft_id: draft.id, draft_revision: draft.revision, draft_digest: draft.review.digest } : {}),
        };
        next = await desktop.previewRecurringAutomation(request);
        expectedDraft = request;
        setMatchedDraft(draft);
        setReviewed(request);
      } else if (action === "confirm" && reviewed && view?.state === "preview" && props.ready) {
        expectedDraft = reviewed;
        next = await desktop.confirmRecurringAutomation({ ...reviewed, digest: view.digest });
        setReviewed(null);
      } else if (action === "revoke" && view?.state === "confirmed") {
        next = await desktop.revokeRecurringAutomation({ ...lookup, digest: view.digest });
      } else if (action === "read") {
        setReadingReceipt(true);
        next = await desktop.readRecurringAutomation(lookup);
        setForeground(null);
        setMatchedDraft(null);
        setReviewed(null);
      } else {
        return;
      }
      if (next.series_id !== series || next.task_id !== props.taskId) throw new Error("scope mismatch");
      if (expectedDraft && (next.draft_id !== expectedDraft.draft_id || next.draft_revision !== expectedDraft.draft_revision ||
        next.draft_digest !== expectedDraft.draft_digest)) throw new Error("draft receipt mismatch");
      setView(next);
    } catch {
      invalidate();
      setError("未能核验本次操作。请读取最新状态，或复查源草案和时隙范围。");
    } finally {
      if (action === "read") setReadingReceipt(false);
      inFlight.current = false;
      setBusy(false);
    }
  }

  async function reviewStart() {
    if (inFlight.current || !view || view.state !== "confirmed") return;
    inFlight.current = true;
    setBusy(true);
    setStartReview(null);
    setError("");
    try {
      const next = await desktop.reviewRecurringAutomationStart({
        workspace: props.workspace, task_id: props.taskId, series_id: series, digest: view.digest,
      });
      if (!next.digest || next.series_id !== series || next.task_id !== props.taskId || next.consent_digest !== view.digest ||
        next.draft_id !== view.draft_id || next.draft_revision !== view.draft_revision || next.draft_digest !== view.draft_digest) {
        throw new Error("start review mismatch");
      }
      setStartReview(next);
    } catch {
      setError("无法核验首启范围。确认可能失效、配方已变化，或周期已被领取；请先读取最新状态。");
    } finally {
      inFlight.current = false;
      setBusy(false);
    }
  }

  async function controlForeground(action: "start" | "observe" | "cancel") {
    if (inFlight.current || !view || view.state === "preview") return;
    const lookup = { workspace: props.workspace, series_id: series, task_id: props.taskId, digest: view.digest };
    const reviewDigest = action === "start" ? startReview?.digest : foreground?.review_digest;
    if (action !== "observe" && !reviewDigest) return;
    if (action === "start" && (view.state !== "confirmed" || startReview?.start_blockers?.length || foreground?.state === "active")) return;
    inFlight.current = true;
    setBusy(true);
    setError("");
    if (action === "start") setStartReview(null);
    try {
      const next = action === "observe" ? await desktop.observeRecurringAutomationForeground(lookup) :
        action === "start" ? await desktop.startRecurringAutomationForeground({ ...lookup, review_digest: reviewDigest! }) :
        await desktop.cancelRecurringAutomationForeground({ ...lookup, review_digest: reviewDigest! });
      if (next.series_id !== series || next.task_id !== props.taskId ||
        (action === "start" && (next.state !== "active" || next.review_digest !== reviewDigest))) {
        throw new Error("unexpected foreground acknowledgement");
      }
      setForeground(next);
    } catch {
      setError(action === "start" ? "未能确认启动。先检查前台状态，再重新审阅，不要盲目重试。" : "未能核验前台操作。请刷新状态。");
    } finally {
      inFlight.current = false;
      setBusy(false);
    }
  }

  async function readSlot(index: number, openTask = false) {
    if (inFlight.current || !view || view.state === "preview") return;
    const expected = openTask && slotResult?.index === index ? slotResult : null;
    if (openTask && !expected) return;
    inFlight.current = true;
    setBusy(true);
    setError("");
    setSlotResult(null);
    try {
      const outcome = await desktop.readRecurringAutomationSlot({
        workspace: props.workspace, task_id: props.taskId, series_id: series, index,
      });
      if (outcome.index !== index) throw new Error("slot mismatch");
      if (!mounted.current) return;
      setSlotResult(outcome);
      if (expected) {
        if (outcome.task_id !== expected.task_id || outcome.workflow_id !== expected.workflow_id ||
          !outcome.task_id || outcome.task_id === props.taskId || !canOpenTask(outcome)) {
          setError("时隙的任务关联已变化。请核对最新结果后再打开。");
          return;
        }
        props.onOpenTask({ taskId: outcome.task_id, workflowId: outcome.workflow_id });
      }
    } catch {
      setError("未能核验该时隙的持久状态。");
    } finally {
      inFlight.current = false;
      setBusy(false);
    }
  }

  return (
    <details>
      <summary>有限周期自动化</summary>
      <p>最多 8 次，全部时隙须在 24 小时内。确认只保存范围，不会启动任务；每次结果仍需人工验收。</p>
      <div role="status">{readingReceipt && (view ? "正在读取周期状态；下方显示上次核验结果。" : "正在读取周期状态…")}</div>
      <fieldset disabled={busy}>
        <label>周期 ID <input value={seriesId} onChange={(event) => { setSeriesId(event.target.value); invalidate(); }} /></label>
        <button type="button" disabled={!series} onClick={() => void perform("read")}>读取周期状态</button>
        <label>首次时间（本地） <input type="datetime-local" value={first} onChange={(event) => { setFirst(event.target.value); invalidate(); }} /></label>
        <label>间隔（分钟） <input type="number" min="1" max="1440" value={interval} onChange={(event) => { setInterval(event.target.value); invalidate(); }} /></label>
        <label>每次的启动窗口（分钟） <input type="number" min="1" max="1440" value={window} onChange={(event) => { setWindow(event.target.value); invalidate(); }} /></label>
        <label>次数 <input type="number" min="2" max="8" value={count} onChange={(event) => { setCount(event.target.value); invalidate(); }} /></label>
        <label><input type="checkbox" checked={linkDraft} onChange={(event) => { setLinkDraft(event.target.checked); invalidate(); }} /> 关联已冻结的工作流草案</label>
        {linkDraft && (
          <>
            <label>工作流草案 ID <input value={draftId} onChange={(event) => { setDraftId(event.target.value); invalidate(); }} /></label>
            <label>工作流草案版本 <input type="number" min="1" step="1" value={draftRevision} onChange={(event) => { setDraftRevision(event.target.value); invalidate(); }} /></label>
            <p>仅支持执行、程序验证、独立审查、人工验收四段直连流程。请核对草案意图与已审阅配方一致，不会执行草案文字。</p>
          </>
        )}
        <button type="button" disabled={!series || !first || !props.ready || (linkDraft && (!draftId.trim() || !draftRevision))} onClick={() => void perform("preview")}>预览周期</button>
        {view && (
          <>
            <p role="status">周期状态：{states[view.state] ?? "未知"}</p>
            {view.draft_id && (
              <>
                <p>冻结草案：{matchedDraft?.review.draft.name} {view.draft_id}，版本 {view.draft_revision}。运行使用上方已审阅的固定配方。</p>
                {matchedDraft && (
                  <ol aria-label="被冻结草案的节点">
                    {matchedDraft.review.draft.nodes.map((node) => <li key={node.id}>{node.id}：{node.goal}</li>)}
                  </ol>
                )}
              </>
            )}
            <ol aria-label="精确周期时隙 UTC">
              {view.slots.map((slot) => (
                <li key={slot.index}>
                  <time dateTime={slot.at}>{slot.at}</time> 至 <time dateTime={slot.expires_at}>{slot.expires_at}</time>（UTC）
                  {view.state !== "preview" && (
                    <button aria-label={`查看第 ${slot.index} 个时隙结果`} type="button" onClick={() => void readSlot(slot.index)}>查看结果</button>
                  )}
                  {slotResult?.index === slot.index && (
                    <div role="status">
                      <p>{slotStates[slotResult.state] ?? "状态未知"}</p>
                      {slotResult.task_id && <p>任务：{slotResult.task_id}</p>}
                      {slotResult.workflow_id && <p>工作流：{slotResult.workflow_id}（{slotResult.workflow_phase === "waiting_human" ? "等待人工验收" : slotResult.workflow_phase || "阶段未知"}）</p>}
                      {canOpenTask(slotResult) && <button type="button" onClick={() => void readSlot(slot.index, true)}>
                        {slotResult.workflow_phase === "waiting_human" ? "打开任务查看人工验收" : "打开此时隙的任务"}
                      </button>}
                    </div>
                  )}
                </li>
              ))}
            </ol>
            {view.state === "preview" && reviewed && props.ready && (
              <button type="button" onClick={() => void perform("confirm")}>确认这些时隙（不启动）</button>
            )}
            {view.state === "confirmed" && <>
              <button type="button" onClick={() => void reviewStart()}>审阅首启范围（不启动）</button>
              <button type="button" onClick={() => void perform("revoke")}>撤销周期授权</button>
            </>}
            {view.state !== "preview" && <button type="button" onClick={() => void controlForeground("observe")}>查看本机前台状态</button>}
            {foreground && <p role="status">{foregroundStates[foreground.state] ?? "前台状态未知"}</p>}
            {foreground?.state === "active" && <button type="button" onClick={() => void controlForeground("cancel")}>取消本次前台运行</button>}
            {startReview && <section aria-label="已审核周期首启范围">
              <h4>首启范围</h4>
              <p>源任务版本 {startReview.task_revision}，配方 {startReview.definition_id} 版本 {startReview.definition_revision}。只审阅仍在未来的窗口，不包含已错过时隙。</p>
              <ol>{startReview.slots.map((slot) => <li key={slot.index}>
                第 {slot.index} 次：<time dateTime={slot.at}>{slot.at}</time> 至 <time dateTime={slot.expires_at}>{slot.expires_at}</time>（UTC）
              </li>)}</ol>
              <p>下面只列直接模型目的地和可能发送的资料类别，不是逐条请求记录，也不代替工具审批。</p>
              <ul>{startReview.providers.map((provider) => <li key={provider.step_id}>
                <strong>{provider.step_id}</strong>：<code>{provider.base_url}</code> · {provider.model}（{provider.protocol}）。
                {provider.admitted ? "已找到匹配的模型准入" : "未核验到匹配的模型准入"}。
                可能发送：{provider.data_categories.map((source) => reviewSources[source] ?? source).join("、")}。
              </li>)}</ul>
              <p>审阅本身不发请求。明确启动后，Studio 必须保持运行；每轮按上面的范围运行并保留原工具审批，到人工验收处停下。</p>
              {!!startReview.start_blockers?.length && <ul aria-label="首启阻碍">{startReview.start_blockers.map((item) =>
                <li key={item}>{startBlockers[item] ?? "启动范围未核验"}</li>
              )}</ul>}
              <button type="button" disabled={!!startReview.start_blockers?.length || foreground?.state === "active"}
                onClick={() => void controlForeground("start")}>确认在本机前台运行这些时隙</button>
            </section>}
          </>
        )}
      </fieldset>
      {error && <p role="alert">{error}</p>}
    </details>
  );
}
