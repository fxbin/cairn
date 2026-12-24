/**
 * [INPUT]: 精确草案与用户同意提供的文本、周期 ID 和有限时窗。
 * [OUTPUT]: 总时窗预检、独立周期预览与前台启动请求，不把请求当作执行成功。
 * [POS]: 只在 Studio 进程存活时等待，不安装、不补跑。
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 * Author: fxbin
 */
import { useRef, useState } from "react";
import { desktop } from "../desktop/client";
import type { BuilderDataRunRequest, BuilderDataSeriesRunPreview, BuilderDataSeriesRunRequest } from "../desktop/types";

/** 从明确文本形成独立周期审核；父组件对文本变化做失效。 */
export default function WorkflowBuilderDataSchedule({ data, setParentLocked }: {
  data: BuilderDataRunRequest;
  setParentLocked: (locked: boolean) => void;
}) {
  const [id, setID] = useState("");
  const [first, setFirst] = useState("");
  const [interval, setInterval] = useState("60");
  const [window, setWindow] = useState("5");
  const [count, setCount] = useState("2");
  const [pending, setPending] = useState(false);
  const [preview, setPreview] = useState<{ request: BuilderDataSeriesRunRequest; view: BuilderDataSeriesRunPreview } | null>(null);
  const [status, setStatus] = useState("");
  const [error, setError] = useState("");
  const busy = useRef(false);
  const fields = [
    { label: "间隔（分钟）", value: interval, set: setInterval, min: 1, max: 1440 },
    { label: "窗口（分钟）", value: window, set: setWindow, min: 1, max: Math.max(1, Number(interval)) },
    { label: "次数", value: count, set: setCount, min: 2, max: 8 },
  ];
  const fieldsValid = fields.every(({ value, min, max }) =>
    Number.isSafeInteger(Number(value)) && Number(value) >= min && Number(value) <= max);
  const spanMinutes = (Number(count) - 1) * Number(interval) + Number(window);
  const valid = id.trim() !== "" && fieldsValid && spanMinutes < 1440;

  function change(set: (next: string) => void, next: string) {
    if (busy.current) return;
    set(next);
    setPreview(null);
    setError("");
  }

  async function submit(start: boolean) {
    if (busy.current || !valid || (start && !preview)) return;
    const firstAt = new Date(first);
    if (!Number.isFinite(firstAt.getTime())) {
      setError("请填写有效的首次运行时间。");
      return;
    }
    const request = {
      ...data, series_id: id.trim(), first_at: firstAt.toISOString(),
      interval_minutes: Number(interval), window_minutes: Number(window), count: Number(count),
    };
    busy.current = true;
    setPending(true);
    setParentLocked(true);
    setError("");
    setPreview(null);
    try {
      if (start && preview) {
        const result = await desktop.startStudioBuilderDataSeries({ ...preview.request, confirmed_digest: preview.view.digest });
        if (result.series_id !== request.series_id || result.digest !== preview.view.digest || result.state !== "active") {
          throw new Error("unexpected acknowledgement");
        }
        setStatus(`已提交系列 ${result.series_id}。这不表示任何一轮已经完成。可在「文本 DAG 周期结果」查看状态或取消。`);
      } else {
        const view = await desktop.previewStudioBuilderDataSeries(request);
        const review = view.review;
        if (view.series_id !== request.series_id || view.slots.length !== request.count || !view.digest ||
          review.draft_id !== data.draft_id || review.draft_revision !== data.revision || review.draft_digest !== data.draft_digest) {
          throw new Error("unexpected series preview");
        }
        setPreview({ request, view });
      }
    } catch {
      setError(start ? "未能确认启动。先按系列 ID 查看状态，不要重复提交。" : "无法预览。检查参数，并将全部窗口安排在未来 24 小时内。");
    } finally {
      busy.current = false;
      setPending(false);
      setParentLocked(false);
    }
  }

  return <details>
    <summary>设置有限周期</summary>
    <p>本机 Studio 必须保持运行。每轮保存不含原文的回执；错过不补跑，不调用模型。每个系列 ID 只使用一次。</p>
    <fieldset disabled={pending}>
      <label>系列 ID <input value={id} maxLength={128} onChange={(e) => change(setID, e.target.value)} /></label>
      <label>首次时间（本地） <input type="datetime-local" value={first} onChange={(e) => change(setFirst, e.target.value)} /></label>
      {fields.map(({ label, value, set, min, max }) => <label key={label}>{label}
        <input type="number" min={min} max={max} step="1" value={value} onChange={(e) => change(set, e.target.value)} />
      </label>)}
      {fieldsValid && spanMinutes >= 1440 && <p role="alert">全部时隙跨度 {spanMinutes} 分钟。首次须在未来且全部窗口须在未来 24 小时内，因此总跨度必须小于 1440 分钟。</p>}
      <button type="button" disabled={!valid || !first} onClick={() => void submit(false)}>预览有限周期</button>
      {preview && <>
        <p>固定草案版本 {preview.view.review.draft_revision}，每轮使用相同的文本与操作。</p>
        <ul aria-label="固定文本计划">{preview.view.review.steps.map((step) => <li key={step.node_id}>
          {step.node_id}：{step.operation ?? "等待人工"}
          {step.input_bytes !== undefined && <span>，输入 {step.input_bytes} 字节 <code>{step.input_digest}</code></span>}
        </li>)}</ul>
        <ol aria-label="待确认的前台周期窗口">{preview.view.slots.map((slot) => <li key={slot.index}>
          <time dateTime={slot.at}>{new Date(slot.at).toLocaleString()}</time> 至 <time dateTime={slot.expires_at}>{new Date(slot.expires_at).toLocaleString()}</time>
        </li>)}</ol>
        <button type="button" onClick={() => void submit(true)}>确认在本机运行此周期</button>
      </>}
    </fieldset>
    {status && <p role="status">{status}</p>}
    {error && <p role="alert">{error}</p>}
  </details>;
}
