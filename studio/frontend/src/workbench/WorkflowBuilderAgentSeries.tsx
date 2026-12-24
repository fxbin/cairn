/**
 * [INPUT]: 已固定 Agent 草案、手填未来窗口和独立周期授权。
 * [OUTPUT]: 同进程等待与取消状态、前台观察失败提示及已核验的每槽 Workflow/Run。
 * [POS]: 不注册后台调度、不补发、不把等待状态当成持久回执。
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 * Author: fxbin
 */
import { useEffect, useRef, useState } from "react";
import { desktop } from "../desktop/client";
import type { BuilderAgentSeriesPreview, BuilderAgentSeriesRequest, BuilderAgentSeriesStatus, BuilderReviewView } from "../desktop/types";

const stems: Record<string, string> = {
  disabled: "原生 Agent 预设未启用",
  not_observed: "本进程没有可观察的周期",
  active: "前台等待或推进中",
  cancel_requested: "已请求取消，等待停止",
  canceled: "已取消",
  stopped_unverified: "已停止，未确认完成",
  finished_with_missed_slots: "已停止，有错过的时隙",
  finished: "周期已结束",
};
const running = (state?: string) => state === "active" || state === "cancel_requested";

export default function WorkflowBuilderAgentSeries({ workspace, draft, onOpenRun, onOutcome }: {
  workspace: string;
  draft: BuilderReviewView | null;
  onOpenRun?: (id: string) => void;
  onOutcome?: () => void;
}) {
  const [first, setFirst] = useState("");
  const [interval, setIntervalMinutes] = useState("60");
  const [windowMinutes, setWindowMinutes] = useState("5");
  const [count, setCount] = useState("2");
  const [opened, setOpened] = useState(false);
  const [status, setStatus] = useState<BuilderAgentSeriesStatus | null>(null);
  const [review, setReview] = useState<{ request: BuilderAgentSeriesRequest; view: BuilderAgentSeriesPreview } | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [observationFailed, setObservationFailed] = useState(false);
  const lock = useRef(false);
  const outcome = useRef(onOutcome);
  outcome.current = onOutcome;
  const active = running(status?.state);
  useEffect(() => {
    if (!opened) return;
    let disposed = false;
    let pending = false;
    async function read() {
      if (pending || lock.current) return;
      pending = true;
      try {
        const current = await desktop.observeStudioBuilderAgentSeries(workspace);
        if (disposed || lock.current) return;
        setStatus(current);
        setObservationFailed(false);
        if (active && !running(current.state)) outcome.current?.();
      } catch {
        if (!disposed && !lock.current) setObservationFailed(true);
      } finally {
        pending = false;
      }
    }
    void read();
    const timer = active ? globalThis.setInterval(() => void read(), 1500) : undefined;
    return () => {
      disposed = true;
      if (timer !== undefined) globalThis.clearInterval(timer);
    };
  }, [workspace, opened, active]);

  function reset() {
    setReview(null); setError("");
  }

  async function perform(action: "preview" | "start" | "cancel") {
    if (lock.current) return;
    if (action === "preview" && (!draft || !first || active)) return;
    if (action === "start" && (!review || active)) return;
    if (action === "cancel" && (!status?.digest || status.state !== "active")) return;
    lock.current = true; setBusy(true); setError("");
    try {
      if (action === "preview" && draft) {
        setReview(null);
        const request = {
          workspace, draft_id: draft.id, revision: draft.revision, series_id: "studio-series-" + crypto.randomUUID(),
          first_at: new Date(first).toISOString(), interval_minutes: Number(interval), window_minutes: Number(windowMinutes), count: Number(count),
        };
        const view = await desktop.previewStudioBuilderAgentSeries(request);
        if (view.series_id !== request.series_id || !view.digest || view.review.draft_digest !== draft.review.digest ||
            view.review.selection.draft_id !== draft.id || view.review.selection.revision !== draft.revision ||
            view.slots.length !== request.count) throw new Error("invalid series review");
        setReview({ request, view });
      } else if (action === "start" && review) {
        setReview(null);
        const receipt = await desktop.startStudioBuilderAgentSeries({ ...review.request, confirmed_digest: review.view.digest });
        if (receipt.series_id !== review.request.series_id || receipt.digest !== review.view.digest || receipt.state !== "active") {
          throw new Error("invalid series acknowledgement");
        }
        setStatus(receipt);
      } else if (action === "cancel" && status?.digest) {
        setStatus(await desktop.cancelStudioBuilderAgentSeries({ workspace, series_id: status.series_id, digest: status.digest }));
      }
    } catch {
      setError(action === "preview" ? "无法预览。请核对 Agent 预设、草案和未来 24 小时内的 2–8 个窗口。"
        : "未能确认本次操作结果，请先重新读取前台状态或核对工作流历史，不要重复提交。");
      if (action !== "preview") {
        try {
          setStatus(await desktop.observeStudioBuilderAgentSeries(workspace));
          setObservationFailed(false);
        } catch { /* 保留已知回执 */ }
      }
    } finally {
      lock.current = false; setBusy(false);
    }
  }

  return <details onToggle={(event) => setOpened(event.currentTarget.open)}>
    <summary>有限前台 Agent 周期</summary>
    <p>Studio 进程须保持打开；不会在退出后补跑。每个时隙仍停在本次流程的人工验收。</p>
    {draft && status?.state !== "disabled" && <fieldset disabled={busy || active}>
      <label>首次执行（本地） <input type="datetime-local" value={first} onChange={(e) => { setFirst(e.target.value); reset(); }} /></label>
      <label>间隔（分钟） <input type="number" min="1" max="1440" value={interval} onChange={(e) => { setIntervalMinutes(e.target.value); reset(); }} /></label>
      <label>窗口（分钟） <input type="number" min="1" max="1440" value={windowMinutes} onChange={(e) => { setWindowMinutes(e.target.value); reset(); }} /></label>
      <label>次数 <input type="number" min="2" max="8" value={count} onChange={(e) => { setCount(e.target.value); reset(); }} /></label>
      <button type="button" disabled={!first} onClick={() => void perform("preview")}>审阅所有时隙及发送范围</button>
      {review && <div>
        <p>工作区：{review.view.review.workspace}；草案：{draft.id} / 版本 {draft.revision}</p>
        <p>目的地：{review.view.review.destination}；模型：{review.view.review.model}</p>
        <p>{review.view.review.data_scope}</p>
        <ol>{review.view.review.nodes.map((node) => <li key={node.id}>
          {node.id}：{node.prompt}{node.inputs?.length ? "（输入：" + node.inputs.join("、") + "）" : ""}
        </li>)}</ol>
        <ol>{review.view.slots.map((slot) => <li key={slot.index}>
          <time dateTime={slot.at}>{new Date(slot.at).toLocaleString()}</time> 至 <time dateTime={slot.expires_at}>{new Date(slot.expires_at).toLocaleString()}</time>（不含结束时刻）
        </li>)}</ol>
        <button type="button" onClick={() => void perform("start")}>确认范围并开始前台等待</button>
      </div>}
    </fieldset>}
    {status && <p role="status">{stems[status.state] ?? status.state}{status.series_id ? " · " + status.series_id : ""}</p>}
    {status?.state === "active" && <button type="button" disabled={busy} onClick={() => void perform("cancel")}>取消此周期</button>}
    {status?.slots?.length ? <ul>{status.slots.map((slot) => <li key={slot.index}>
      时隙 {slot.index} · {slot.workflow_id ?? "未取得工作流回执"}{slot.waiting_for_human ? " · 等待人工验收" : ""}
      {slot.run_ids?.map((id) => onOpenRun
        ? <button key={id} type="button" onClick={() => onOpenRun(id)}>查看 Run {id}</button>
        : <code key={id}>{id}</code>)}
    </li>)}</ul> : null}
    {status?.skipped?.length ? <p>未执行的时隙：{status.skipped.join("、")}</p> : null}
    {observationFailed && <p role="alert">暂时无法读取前台状态。已发生的 Run 请查工作流历史。</p>}
    {error && <p role="alert">{error}</p>}
  </details>;
}
