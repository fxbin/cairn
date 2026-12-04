/**
 * [INPUT]: 当前已保存源草案及用户填写的有限周期。
 * [OUTPUT]: 可核对时隙和精确的确认、查询、撤销状态。
 * [POS]: 仅管理授权，不启动前台 Runtime、后台服务或任务。
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 * Author: fxbin
 */
import { useRef, useState } from "react";
import { desktop } from "../desktop/client";
import type { RecurringScheduleRequest, RecurringScheduleDesktopView, RecurringSlotResultView } from "../desktop/types";

interface RecurringProps {
  workspace: string;
  taskId: string;
  taskRevision: number;
  definitionRevision: number;
  planDigest: string;
  ready: boolean;
}

const states: Record<string, string> = {
  preview: "待确认",
  confirmed: "已确认（不是运行状态）",
  revoked: "已撤销",
  expired: "已过期",
  clock_before_confirmation: "系统时间早于确认记录",
};

const slotStates: Record<string, string> = {
  unclaimed: "未找到领取记录",
  claimed_needs_reconciliation: "已领取，需核对后续状态",
  prepared: "任务已准备，尚未核验到关联工作流",
  workflow_linked: "已核验关联工作流",
};

/** 先展示实际时隙，再用完全相同的输入确认；读取和撤销不依赖预览。 */
export default function RecurringAutomationPanel(props: RecurringProps) {
  const [seriesId, setSeriesId] = useState("");
  const [first, setFirst] = useState("");
  const [interval, setInterval] = useState("60");
  const [window, setWindow] = useState("5");
  const [count, setCount] = useState("2");
  const [view, setView] = useState<RecurringScheduleDesktopView | null>(null);
  const [reviewed, setReviewed] = useState<RecurringScheduleRequest | null>(null);
  const [slotResult, setSlotResult] = useState<RecurringSlotResultView | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const inFlight = useRef(false);
  const series = seriesId.trim();

  function invalidate() {
    setView(null);
    setReviewed(null);
    setSlotResult(null);
    setError("");
  }

  async function perform(action: "preview" | "confirm" | "read" | "revoke") {
    if (inFlight.current || !series) return;
    inFlight.current = true;
    setBusy(true);
    setError("");
    setSlotResult(null);
    const lookup = { workspace: props.workspace, task_id: props.taskId, series_id: series };
    try {
      let next: RecurringScheduleDesktopView;
      if (action === "preview") {
        const firstAt = new Date(first);
        if (!props.ready || !Number.isFinite(firstAt.getTime())) {
          setError("请先核验源草案，并选择有效的本地开始时间。");
          return;
        }
        const request = {
          ...lookup, task_revision: props.taskRevision, definition_revision: props.definitionRevision,
          plan_digest: props.planDigest, first_at: firstAt.toISOString(), interval_minutes: Number(interval),
          window_minutes: Number(window), count: Number(count),
        };
        next = await desktop.previewRecurringAutomation(request);
        setReviewed(request);
      } else if (action === "confirm" && reviewed && view?.state === "preview" && props.ready) {
        next = await desktop.confirmRecurringAutomation({ ...reviewed, digest: view.digest });
        setReviewed(null);
      } else if (action === "revoke" && view?.state === "confirmed") {
        next = await desktop.revokeRecurringAutomation({ ...lookup, digest: view.digest });
      } else if (action === "read") {
        next = await desktop.readRecurringAutomation(lookup);
        setReviewed(null);
      } else {
        return;
      }
      if (next.series_id !== series || next.task_id !== props.taskId) throw new Error("scope mismatch");
      setView(next);
    } catch {
      invalidate();
      setError("未能核验本次操作。请读取最新状态，或复查源草案和时隙范围。");
    } finally {
      inFlight.current = false;
      setBusy(false);
    }
  }

  async function readSlot(index: number) {
    if (inFlight.current || !view || view.state === "preview") return;
    inFlight.current = true;
    setBusy(true);
    setError("");
    setSlotResult(null);
    try {
      const outcome = await desktop.readRecurringAutomationSlot({
        workspace: props.workspace, task_id: props.taskId, series_id: series, index,
      });
      if (outcome.index !== index) throw new Error("slot mismatch");
      setSlotResult(outcome);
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
      <fieldset disabled={busy}>
        <label>周期 ID <input value={seriesId} onChange={(event) => { setSeriesId(event.target.value); invalidate(); }} /></label>
        <button type="button" disabled={!series} onClick={() => void perform("read")}>读取周期状态</button>
        <label>首次时间（本地） <input type="datetime-local" value={first} onChange={(event) => { setFirst(event.target.value); invalidate(); }} /></label>
        <label>间隔（分钟） <input type="number" min="1" max="1440" value={interval} onChange={(event) => { setInterval(event.target.value); invalidate(); }} /></label>
        <label>每次的启动窗口（分钟） <input type="number" min="1" max="1440" value={window} onChange={(event) => { setWindow(event.target.value); invalidate(); }} /></label>
        <label>次数 <input type="number" min="2" max="8" value={count} onChange={(event) => { setCount(event.target.value); invalidate(); }} /></label>
        <button type="button" disabled={!series || !first || !props.ready} onClick={() => void perform("preview")}>预览周期</button>
        {view && (
          <>
            <p role="status">周期状态：{states[view.state] ?? "未知"}</p>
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
                    </div>
                  )}
                </li>
              ))}
            </ol>
            {view.state === "preview" && reviewed && props.ready && (
              <button type="button" onClick={() => void perform("confirm")}>确认这些时隙（不启动）</button>
            )}
            {view.state === "confirmed" && <button type="button" onClick={() => void perform("revoke")}>撤销周期授权</button>}
          </>
        )}
      </fieldset>
      {error && <p role="alert">{error}</p>}
    </details>
  );
}
