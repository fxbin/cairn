/**
 * 后续任务队列：提交仅记录候选，人工确认才创建真实 Run。
 * 所有动作经现有 desktop bridge；列表只采纳当前工作区最新读取，迟回确认不改变已退出面板后的导航。
 * Author: fxbin
 */
import { useCallback, useEffect, useLayoutEffect, useRef, useState } from "react";
import { desktop } from "../desktop/client";
import type { QueueItem } from "../desktop/types";

/**
 * 判断队列条目是否处于等待人工确认启动的候选状态。
 */
function isPendingQueueItem(state: string): boolean {
  return state === "pending" || state === "submitted";
}

/**
 * 根据队列状态生成语义化徽标类名与文案，清晰区分待确认草稿与已消费记录。
 */
function describeQueueBadge(item: QueueItem): { tone: string; label: string } {
  if (isPendingQueueItem(item.state)) {
    return { tone: "is-warn", label: "待人工确认 · " + item.state };
  }
  if (item.target_run_id) {
    return { tone: "is-ok", label: "已消费启动 · " + item.state };
  }
  return { tone: "is-muted", label: item.state };
}

interface QueuePanelProps {
  workspace: string;
  revision: number;
  onRun: (id: string) => void;
  onError: (message: string) => void;
}

/** 切换工作区立即丢弃旧队列，不继承旧列表或读取。 */
export function QueuePanel(props: QueuePanelProps) {
  return <WorkspaceQueue key={props.workspace} {...props} />;
}

/** 右侧候选队列保留「入队 ≠ 自动运行」的显式确认。 */
function WorkspaceQueue({ workspace, revision, onRun, onError }: QueuePanelProps) {
  const [items, setItems] = useState<QueueItem[]>([]);
  const [busy, setBusy] = useState("");
  const [loading, setLoading] = useState(false);
  // null 表示面板已退出；每次读取有唯一身份，重挂也不会误接旧响应。
  const readToken = useRef<symbol | null>(null);
  const mountedToken = useRef<symbol | null>(null);
  useLayoutEffect(() => {
    mountedToken.current = Symbol();
    readToken.current = Symbol();
    return () => { mountedToken.current = null; readToken.current = null; };
  }, []);

  const load = useCallback(async () => {
    if (!workspace || readToken.current === null) return;
    const token = Symbol();
    readToken.current = token;
    setLoading(true);
    try {
      const result = await desktop.listQueue({ workspace });
      if (token === readToken.current) setItems(result);
    } catch (e) {
      if (token === readToken.current) onError(e instanceof Error ? e.message : String(e));
    } finally {
      if (token === readToken.current) setLoading(false);
    }
  }, [workspace, onError]);

  useEffect(() => {
    void load();
  }, [load, revision]);

  const act = async (item: QueueItem, action: "confirm" | "cancel") => {
    const mount = mountedToken.current;
    if (busy || mount === null) return;
    const isCurrent = () => mountedToken.current === mount;
    setBusy(item.input_id);
    try {
      if (action === "confirm") {
        const ack = await desktop.confirmQueue({ workspace, input_id: item.input_id });
        if (isCurrent()) onRun(ack.run_id);
      } else {
        await desktop.cancelQueue({
          workspace,
          input_id: item.input_id,
          reason: "desktop user cancelled queued input",
        });
      }
      if (isCurrent()) await load();
    } catch (e) {
      if (isCurrent()) onError(e instanceof Error ? e.message : String(e));
    } finally {
      if (isCurrent()) setBusy("");
    }
  };

  const pendingCount = items.filter((item) => isPendingQueueItem(item.state)).length;

  return (
    <div className="wb-panel-body" data-testid="queue-panel">
      <div style={{ display: "flex", alignItems: "center", justifyContent: "space-between", gap: 8, flexWrap: "wrap" }}>
        <div className="wb-label">后续任务 · Submit ≠ Confirm</div>
        <span className={"wb-badge " + (pendingCount > 0 ? "is-warn" : "is-muted")}>
          {pendingCount > 0 ? pendingCount + " 项待确认" : "无待确认项"}
        </span>
      </div>
      <h2>任务队列</h2>
      <div className="wb-trust-banner is-unverified" style={{ marginBottom: 12 }}>
        <div>
          <strong>入队 ≠ 自动运行</strong>
          <p style={{ margin: "4px 0 0" }}>
            提交到队列仅保存后续候选草稿，不会自动触发副作用；只有人工点击「确认启动」后才会开始新的 Run。
          </p>
        </div>
      </div>
      <button type="button" className="wb-secondary" style={{ marginTop: 0, marginBottom: 12 }} onClick={() => void load()}>
        刷新队列
      </button>
      {loading && <p>读取中…</p>}
      {items.length === 0 && !loading && <div className="wb-empty">当前工作区没有待处理队列。</div>}
      {items.map((item) => {
        const badge = describeQueueBadge(item);
        const pending = isPendingQueueItem(item.state);
        return (
          <div className="wb-queue-entry" key={item.input_id}>
            <div style={{ display: "flex", alignItems: "center", justifyContent: "space-between", gap: 8, flexWrap: "wrap" }}>
              <span className={"wb-badge " + badge.tone}>{badge.label}</span>
              <span className="wb-hash-pill">{item.input_id}</span>
            </div>
            <p style={{ margin: "8px 0" }}>{item.content_preview || "（内容预览不可用）"}</p>
            {pending ? (
              <div className="wb-actions">
                <button
                  type="button"
                  className="wb-primary"
                  disabled={!!busy}
                  onClick={() => void act(item, "confirm")}
                >
                  确认启动
                </button>
                <button type="button" disabled={!!busy} onClick={() => void act(item, "cancel")}>
                  取消
                </button>
              </div>
            ) : (
              <div style={{ display: "flex", alignItems: "center", gap: 8, flexWrap: "wrap" }}>
                {item.target_run_id ? (
                  <>
                    <span className="wb-badge is-ok">✓ 已关联 Run: {item.target_run_id}</span>
                    <button
                      type="button"
                      className="wb-secondary"
                      style={{ marginTop: 0, padding: "5px 10px" }}
                      onClick={() => onRun(item.target_run_id!)}
                    >
                      查看关联运行
                    </button>
                  </>
                ) : (
                  <span className="wb-badge is-muted">该记录不可再次确认</span>
                )}
              </div>
            )}
          </div>
        );
      })}
    </div>
  );
}
