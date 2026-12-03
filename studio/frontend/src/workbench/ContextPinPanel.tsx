/**
 * [INPUT]: 当前选择的主 Run 和用户明确提交的 Pin 文字或撤销标识。
 * [OUTPUT]: 当前活动条目的来源、大小与实际操作反馈。
 * [POS]: 不进入会话输入框、不要求模型响应，App 仍校验在途状态。
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 * Author: fxbin
 */
import { useEffect, useRef, useState } from "react";
import { desktop } from "../desktop/client";
import type { ContextPinRecord } from "../desktop/types";

const maxPinBytes = 2048;

/** ContextPinPanel 仅在当前主 Run 处理显式操作，列表不展开正文制品。 */
export default function ContextPinPanel({ workspace, runId, canWrite }: { workspace: string; runId: string; canWrite: boolean }) {
  const [text, setText] = useState("");
  const [pins, setPins] = useState<ContextPinRecord[] | null>(null);
  const [busy, setBusy] = useState(false);
  const [status, setStatus] = useState("");
  const sequence = useRef(0);
  useEffect(() => () => { sequence.current++; }, []);
  const target = { workspace, run_id: runId };
  const bytes = new TextEncoder().encode(text.trim()).length;

  const refresh = async () => {
    const request = ++sequence.current;
    setBusy(true);
    setStatus("");
    try {
      const rows = await desktop.listContextPins(target);
      if (sequence.current === request) setPins(rows);
    } catch {
      if (sequence.current === request) setStatus("无法读取活动 Pin。");
    } finally {
      if (sequence.current === request) setBusy(false);
    }
  };

  const mutate = async (kind: "add" | "remove", pinID?: string) => {
    if (!canWrite || busy || (kind === "add" && (bytes === 0 || bytes > maxPinBytes)) ||
        (kind === "remove" && !pinID)) return;
    const request = ++sequence.current;
    setBusy(true);
    setStatus("");
    try {
      if (kind === "add") await desktop.addContextPin({ ...target, text: text.trim() });
      else await desktop.removeContextPin({ ...target, pin_id: pinID });
    } catch {
      if (sequence.current === request) {
        setStatus(kind === "add" ? "没有确认固定成功，请检查运行状态。" : "没有确认撤销成功，请刷新检查。");
        setBusy(false);
      }
      return;
    }
    if (sequence.current !== request) return;
    if (kind === "add") setText("");
    try {
      const rows = await desktop.listContextPins(target);
      if (sequence.current === request) {
        setPins(rows);
        setStatus(kind === "add" ? "已固定在当前运行。" : "已撤销，不会再加入后续请求。");
      }
    } catch {
      if (sequence.current === request) {
        setPins(null);
        setStatus("操作已确认，但活动列表读取失败。");
      }
    } finally {
      if (sequence.current === request) setBusy(false);
    }
  };

  return <section className="wb-compaction-card" aria-label="上下文 Pin">
    <div className="wb-label">上下文 Pin</div>
    <p>固定在当前运行的后续模型请求里，压缩时不会被省略。不授予新权限。</p>
    {!canWrite && <p>只能在主运行进行中固定或撤销。</p>}
    {canWrite && <form onSubmit={(event) => { event.preventDefault(); void mutate("add"); }}>
      <label>要固定的文字 <textarea value={text} disabled={busy} onChange={(event) => setText(event.target.value)} /></label>
      <small>{bytes} / {maxPinBytes} 字节 </small>
      <button type="submit" className="wb-secondary" disabled={busy || bytes === 0 || bytes > maxPinBytes}>固定到当前运行</button>
    </form>}
    <button type="button" className="wb-secondary" disabled={busy} onClick={() => void refresh()}>读取活动 Pin</button>
    {status && <p role="status">{status}</p>}
    {pins && pins.length === 0 && <p>没有活动 Pin。</p>}
    {pins && pins.length > 0 && <ul>{pins.map((pin) => <li key={pin.pin_id}>
      <span title={pin.pin_id}>事件 #{pin.source_seq} · {pin.content_ref.bytes} 字节 · {pin.pin_id.slice(7, 15)}</span>{" "}
      {canWrite && <button type="button" className="wb-secondary" aria-label={`撤销事件 #${pin.source_seq} 的 Pin`}
        disabled={busy} onClick={() => void mutate("remove", pin.pin_id)}>撤销</button>}
    </li>)}</ul>}
  </section>;
}
