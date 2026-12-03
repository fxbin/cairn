/**
 * [INPUT]: 当前主 Run、用户选择的已关闭范围及明确确认。
 * [OUTPUT]: 只读边界和排队回执，不承诺已执行或节省量。
 * [POS]: 不改历史，不绕过 App 的安全点与精确锚点校验。
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 * Author: fxbin
 */
import { useEffect, useRef, useState } from "react";
import { desktop } from "../desktop/client";
import type { ContextCompactPreview, ContextCompactRequest } from "../desktop/types";

type Mode = "prefix" | "tail" | "range";

/** parsedNumber 只把完整的安全整数交给关闭序号协议。 */
function parsedNumber(input: string) {
  return /^\d+$/.test(input) && Number.isSafeInteger(Number(input)) ? Number(input) : -1;
}

/** ContextCompactionPanel 将选择范围、检查锚点和确认排队分开。 */
export default function ContextCompactionPanel({ workspace, runId, active }: { workspace: string; runId: string; active: boolean }) {
  const [mode, setMode] = useState<Mode>("tail");
  const [first, setFirst] = useState("0");
  const [last, setLast] = useState("");
  const [preview, setPreview] = useState<ContextCompactPreview | null>(null);
  const [busy, setBusy] = useState(false);
  const [status, setStatus] = useState("");
  const generation = useRef(0);
  useEffect(() => () => { generation.current++; }, []);
  const target = { workspace, run_id: runId };
  const from = parsedNumber(first), to = parsedNumber(last);
  const valid = mode === "tail" ? from >= 0 : mode === "prefix" ? from > 0 : from > 0 && to >= from;

  const change = () => { setPreview(null); setStatus(""); };
  const inspect = async () => {
    if (!valid || busy) return;
    const request = ++generation.current;
    setBusy(true);
    setPreview(null);
    setStatus("");
    try {
      const options = mode === "tail" ? { keep_last: from } : mode === "prefix" ? { before_seq: from } : { first_seq: from, last_seq: to };
      const view = await desktop.previewContextCompaction({ ...target, ...options });
      if (generation.current !== request) return;
      if (view.prefix && view.prefix.run_id !== runId) setStatus("预览来源与所选运行不符。");
      else setPreview(view);
    } catch {
      if (generation.current === request) setStatus("无法预览这个范围，请检查已关闭事件序号。");
    } finally {
      if (generation.current === request) setBusy(false);
    }
  };

  const prefix = preview?.prefix, range = preview?.range;
  const confirmable = active && (range?.can_request || (prefix?.can_request && !!prefix.through_event_hash && prefix.through_seq > 0));
  const confirm = async () => {
    if (!confirmable || busy) return;
    const request = ++generation.current;
    setBusy(true);
    setStatus("");
    const options: ContextCompactRequest = range ? { ...target, first_seq: range.first.closed_seq,
      last_seq: range.last.closed_seq, first_hash: range.first.closed_event_hash, last_hash: range.last.closed_event_hash }
      : { ...target, through_seq: prefix?.through_seq, through_hash: prefix?.through_event_hash };
    try {
      const result = await desktop.queueContextCompaction(options);
      if (generation.current !== request) return;
      setPreview(null);
      setStatus(`事件 #${result.request_seq} 已排队，等待安全点；尚未确认压缩执行。`);
    } catch {
      if (generation.current !== request) return;
      setPreview(null);
      setStatus("没有确认排队成功。请检查运行状态并重新预览。");
    } finally {
      if (generation.current === request) setBusy(false);
    }
  };

  return <section className="wb-compaction-card" aria-label="历史压缩">
    <div className="wb-label">历史压缩</div>
    <p>只预览已关闭轮次。确认后排队；不删除原历史。</p>
    <form onSubmit={(event) => { event.preventDefault(); void inspect(); }}>
      <label>范围方式 <select value={mode} disabled={busy} onChange={(event) => { change(); setMode(event.target.value as Mode); setFirst(event.target.value === "tail" ? "0" : ""); setLast(""); }}>
        <option value="tail">保留最近轮次</option>
        <option value="prefix">指定事件之前</option>
        <option value="range">指定连续区间</option>
      </select></label>
      <label>{mode === "tail" ? "保留轮数" : mode === "prefix" ? "此关闭事件之前" : "首个关闭事件"} <input value={first} inputMode="numeric" disabled={busy} onChange={(event) => { change(); setFirst(event.target.value); }} /></label>
      {mode === "range" && <label>最后一个关闭事件 <input value={last} inputMode="numeric" disabled={busy} onChange={(event) => { change(); setLast(event.target.value); }} /></label>}
      <button type="submit" className="wb-secondary" disabled={!valid || busy}>预览压缩范围</button>
    </form>
    {prefix && <p title={prefix.through_event_hash}>新选 {prefix.new_closed_turns} 轮，保留末尾 {prefix.retained_closed_turns} 轮，截止事件 #{prefix.through_seq}。</p>}
    {range && <p title={`${range.first.closed_event_hash} · ${range.last.closed_event_hash}`}>事件 #{range.first.closed_seq} 至 #{range.last.closed_seq}，选中 {range.inside} 轮，区间外 {range.outside} 轮。</p>}
    {preview && <button type="button" className="wb-secondary" onClick={() => void confirm()} disabled={!confirmable || busy}>确认并排队</button>}
    {preview && !confirmable && <p>当前范围或运行状态不能排队。</p>}
    {status && <p role="status">{status}</p>}
  </section>;
}
