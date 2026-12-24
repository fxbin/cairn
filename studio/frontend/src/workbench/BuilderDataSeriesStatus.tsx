/**
 * [INPUT]: 当前工作区与用户明确填写的文本 DAG 周期 ID。
 * [OUTPUT]: 冷读已核验的槽位事实和回执摘要；失去前台控制证据时不保留过时取消入口。
 * [POS]: 只读已执行事实，可明确取消同进程系列；不恢复、补跑或批准。
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 * Author: fxbin
 */
import { useRef, useState } from "react";
import { desktop } from "../desktop/client";
import type { BuilderDataSeriesControlView, BuilderDataSeriesDesktopView } from "../desktop/types";

const controls: Record<string, string> = {
  active: "本机正在等待或处理，不表示时隙已经完成",
  cancel_requested: "已请求取消，等待收尾",
  canceled: "后续前台等待已结束，已产生的回执不会被改写",
  stopped_unverified: "前台循环已停止，请核对各轮回执",
  finished_with_missed_slots: "前台循环已结束，有时隙错过",
  finished: "前台循环已结束，各轮结果请以回执为准",
  not_observed: "当前进程没有观察到此系列，不代表没有历史",
};
const labels: Record<string, string> = {
  unclaimed: "尚未领取",
  missed: "时隙已过，未领取",
  claimed_no_receipt: "已领取，未找到可核验的结果",
  receipt_verified: "已有可核验的运行回执",
};

/** 读取明确已创建的系列，只呈现后端能证明的事实。 */
export default function BuilderDataSeriesStatus({ workspace }: { workspace: string }) {
  const [series, setSeries] = useState("");
  const [control, setControl] = useState<BuilderDataSeriesControlView | null>(null);
  const [controlError, setControlError] = useState(false);
  const [view, setView] = useState<BuilderDataSeriesDesktopView | null>(null);
  const [error, setError] = useState(false);
  const [busy, setBusy] = useState(false);
  const inFlight = useRef(false);

  async function read() {
    const id = series.trim();
    if (inFlight.current || !id) return;
    inFlight.current = true;
    setBusy(true);
    setError(false);
    setView(null);
    setControlError(false);
    setControl(null);
    try {
      const request = { workspace, series_id: id };
      const [result, live] = await Promise.allSettled([
        desktop.readBuilderDataSeriesStatus(request), desktop.observeStudioBuilderDataSeries(request),
      ]);
      if (live.status === "fulfilled" && live.value.series_id === id) setControl(live.value);
      else setControlError(true);
      if (result.status === "fulfilled" && result.value.series_id === id && Array.isArray(result.value.slots)) setView(result.value);
      else setError(true);
    } finally {
      inFlight.current = false;
      setBusy(false);
    }
  }

  async function cancel() {
    if (inFlight.current || !control?.digest || control.state !== "active" || control.series_id !== series.trim()) return;
    inFlight.current = true;
    setBusy(true);
    setControlError(false);
    try {
      const next = await desktop.cancelStudioBuilderDataSeries({ workspace, series_id: control.series_id, digest: control.digest });
      const validState = next.state === "not_observed"
        ? next.digest === undefined
        : next.digest === control.digest && ["cancel_requested", "canceled", "stopped_unverified", "finished_with_missed_slots", "finished"].includes(next.state);
      if (next.series_id !== control.series_id || !validState) throw new Error("series mismatch");
      setControl(next);
    } catch {
      setControl(null);
      setControlError(true);
    } finally {
      inFlight.current = false;
      setBusy(false);
    }
  }

  return (
    <details>
      <summary>文本 DAG 周期结果</summary>
      <p>按 ID 查看已从前台启动的周期。查询不会启动或补跑。</p>
      <label>数据周期 ID <input value={series} maxLength={128} disabled={busy} onChange={(e) => { setSeries(e.target.value); setView(null); setControl(null); setError(false); setControlError(false); }} /></label>
      <button type="button" disabled={busy || !series.trim()} onClick={() => void read()}>{busy ? "正在读取" : "读取运行记录"}</button>
      {control && <p role="status">{controls[control.state] ?? "前台状态未知"}</p>}
      {control?.state === "active" && <button type="button" disabled={busy} onClick={() => void cancel()}>取消后续前台等待</button>}
      {controlError && <p role="alert">无法确认前台控制状态，请刷新。</p>}
      {error && <p role="alert">无法核验这个周期。请检查当前工作区和周期 ID。</p>}
      {view?.state === "legacy_range_unavailable" && <p role="status">此周期早于时隙记录功能，不能还原原时间范围。</p>}
      {view?.state === "recorded" && (
        <ol aria-label="文本 DAG 时隙结果">
          {view.slots.map((slot) => (
            <li key={slot.index}>
              第 {slot.index} 槽：<time dateTime={slot.at}>{slot.at}</time> 至 <time dateTime={slot.expires_at}>{slot.expires_at}</time>（UTC），{labels[slot.state] ?? "未知"}
              {slot.state === "receipt_verified" && slot.receipt_digest && <p>回执：<code>{slot.receipt_digest}</code></p>}
            </li>
          ))}
        </ol>
      )}
    </details>
  );
}
