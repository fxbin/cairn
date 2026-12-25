/**
 * INPUT: 工作区状态、运行列表、模型预设列表与各导航/面板/动作回调。
 * OUTPUT: 全局 ⌘K / Ctrl+K 命令面板，以稳定标识保存已显示选择，聚合快捷动作、会话、模型预设与文件搜索。
 * POS: studio/frontend/src/workbench 全局键盘神经中枢，只读消费桥接数据并分发既有安全动作。
 *
 * Author: fxbin
 */
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { desktop } from "../desktop/client";
import type { ProviderPresetView, RunHistoryView } from "../desktop/types";
import type { SidecarTabKind } from "./SidecarWorkbench";
import {
  flattenWorkspaceFiles,
  matchWorkspaceFiles,
  type AttachedFileChip,
} from "./composerContext";

type PaletteGroupKey = "actions" | "sessions" | "presets" | "files";

type WorkspaceFileIndex = { workspace: string } & (
  | { status: "loading" | "failed" }
  | { status: "ready"; files: AttachedFileChip[] }
);

interface PaletteItem {
  id: string;
  group: PaletteGroupKey;
  title: string;
  subtitle?: string;
  badge?: string;
  badgeTone?: "is-ok" | "is-warn" | "is-accent" | "is-muted";
  shortcut?: string;
  dotColor?: string;
  keywords: string;
  onSelect: () => void;
}

const GROUP_LABELS: ReadonlyArray<{ key: PaletteGroupKey; label: string }> = [
  { key: "actions", label: "快捷动作" },
  { key: "sessions", label: "最近会话" },
  { key: "presets", label: "模型预设" },
  { key: "files", label: "工作区文件" },
];

const TERMINAL_STATES = new Set(["completed", "failed", "cancelled"]);

/**
 * 解析运行状态对应的语义圆点颜色与简短徽标文案。
 */
function resolvePaletteRunMeta(run: RunHistoryView): {
  dotColor: string;
  badge?: string;
  badgeTone?: "is-ok" | "is-warn" | "is-accent" | "is-muted";
} {
  if (run.operation_liveness === "unknown") {
    return { dotColor: "var(--wb-amber)", badge: "执行状况未知", badgeTone: "is-warn" };
  }
  if (run.waiting_reconcile) {
    return { dotColor: "var(--wb-amber)", badge: "待对账", badgeTone: "is-warn" };
  }
  if (run.waiting_approval) {
    return { dotColor: "var(--wb-amber)", badge: "待授权", badgeTone: "is-warn" };
  }
  if (!TERMINAL_STATES.has(run.state)) {
    return {
      dotColor: "var(--wb-action)",
      badge: run.phase_label || "运行中",
      badgeTone: "is-accent",
    };
  }
  if (run.state === "failed") {
    return { dotColor: "var(--wb-danger)", badge: "失败", badgeTone: "is-warn" };
  }
  if (run.state === "completed") {
    return { dotColor: "var(--wb-moss)", badge: "完成", badgeTone: "is-ok" };
  }
  return { dotColor: "var(--wb-subtle)", badge: "已取消", badgeTone: "is-muted" };
}

/**
 * CommandPaletteProps 描述全局命令面板所需的态势投影与调度回调。
 */
export interface CommandPaletteProps {
  open: boolean;
  workspace: string;
  runId: string | null;
  batchRunReadOnly?: boolean;
  runs: RunHistoryView[];
  providerPresets: ProviderPresetView[];
  changesCount: number;
  pendingQueueCount: number;
  readOnly: boolean;
  onClose: () => void;
  onNewTask: () => void;
  onSelectRun: (id: string) => void;
  onToggleSidecar: () => void;
  onOpenSidecarTab: (kind: Exclude<SidecarTabKind, "file">) => void;
  onOpenFileTab: (relativePath: string) => void;
  onForkCurrentRun: () => void;
  onToggleReadOnly: () => void;
  onToggleTheme: () => void;
  onOpenWorkflow: () => void;
  onConverseWorkflow?: () => void;
  onOpenSettingsTab: (tab: "models" | "about" | "general") => void;
  onRunDoctor: () => void;
  onActivatePreset: (preset: ProviderPresetView) => void;
}

/**
 * 渲染全局 ⌘K 命令面板模态框，支持中英文关键词筛选、IME 防误触与全键盘导航。
 */
export default function CommandPalette({
  open,
  workspace,
  runId,
  batchRunReadOnly = false,
  runs,
  providerPresets,
  changesCount,
  pendingQueueCount,
  readOnly,
  onClose,
  onNewTask,
  onSelectRun,
  onToggleSidecar,
  onOpenSidecarTab,
  onOpenFileTab,
  onForkCurrentRun,
  onToggleReadOnly,
  onToggleTheme,
  onOpenWorkflow,
  onConverseWorkflow,
  onOpenSettingsTab,
  onRunDoctor,
  onActivatePreset,
}: CommandPaletteProps) {
  const [query, setQuery] = useState("");
  const [activeId, setActiveId] = useState<string | null>(null);
  const [fileIndex, setFileIndex] = useState<WorkspaceFileIndex | null>(null);
  const inputRef = useRef<HTMLInputElement>(null);
  const fileRequestRef = useRef<symbol | null>(null);
  const currentIndex = fileIndex?.workspace === workspace ? fileIndex : null;
  const flatFiles = currentIndex?.status === "ready" ? currentIndex.files : null;
  const shouldSearchFiles = !batchRunReadOnly && open && Boolean(workspace && query.trim()) &&
    typeof desktop.listFileTree === "function";
  const fileIndexStatus = shouldSearchFiles ? currentIndex?.status ?? "loading" : null;

  // 切换工作区时立即清除旧索引；即使切回原路径，也不接受前次请求的结果。
  useLayoutEffect(() => {
    setFileIndex(null);
    return () => { fileRequestRef.current = null; };
  }, [workspace]);

  useEffect(() => {
    if (!open) {
      setQuery("");
      setActiveId(null);
      return;
    }
    const timer = window.setTimeout(() => {
      inputRef.current?.focus();
      inputRef.current?.select();
    }, 0);
    return () => window.clearTimeout(timer);
  }, [open]);

  const loadWorkspaceFiles = useCallback(() => {
    const token = Symbol();
    fileRequestRef.current = token;
    setFileIndex({ workspace, status: "loading" });
    void Promise.resolve().then(async () => {
      if (fileRequestRef.current !== token) return;
      try {
        const tree = await desktop.listFileTree(workspace);
        if (fileRequestRef.current === token) {
          setFileIndex({ workspace, status: "ready", files: flattenWorkspaceFiles(tree) });
        }
      } catch {
        if (fileRequestRef.current === token) {
          setFileIndex({ workspace, status: "failed" });
        }
      }
    });
  }, [workspace]);

  // 首次有查询时加载整棵只读索引；换关键词或收起面板不取消同工作区的读取。
  useEffect(() => {
    if (shouldSearchFiles && fileRequestRef.current === null) loadWorkspaceFiles();
  }, [shouldSearchFiles, loadWorkspaceFiles]);

  const flatItems = useMemo<PaletteItem[]>(() => {
    if (!open) return [];
    const normalizedQuery = query.trim().toLowerCase();
    const tokens = normalizedQuery ? normalizedQuery.split(/\s+/).filter(Boolean) : [];
    const matchesTokens = (text: string) =>
      tokens.length === 0 || tokens.every((tok) => text.toLowerCase().includes(tok));

    const rawActionItems: PaletteItem[] = [
      {
        id: "act:new-task",
        group: "actions",
        title: "新建任务",
        subtitle: "回到空白指令舱开启新会话",
        shortcut: "⌘N",
        keywords: "new task 新建 任务 空白",
        onSelect: onNewTask,
      },
      ...(workspace
        ? [
            {
              id: "act:toggle-sidecar",
              group: "actions" as const,
              title: "切换右侧工作台",
              subtitle: "展开或收起右侧多标签伴随面板",
              shortcut: "⌘B",
              keywords: "sidecar workbench panel 切换 右侧 工作台 面板",
              onSelect: onToggleSidecar,
            },
            {
              id: "act:changes",
              group: "actions" as const,
              title: "检查工作区变更（Diff）",
              subtitle: "打开连续代码变更审查视图",
              badge: changesCount > 0 ? `${changesCount} 项` : undefined,
              badgeTone: changesCount > 0 ? ("is-accent" as const) : undefined,
              shortcut: "⌃⇧G",
              keywords: "diff changes review 变更 审查 代码 差异",
              onSelect: () => onOpenSidecarTab("changes"),
            },
            {
              id: "act:files",
              group: "actions" as const,
              title: "浏览项目文件",
              subtitle: "只读文件树与内建源码阅读器",
              shortcut: "⌘P",
              keywords: "files tree project 文件 目录 源码",
              onSelect: () => onOpenSidecarTab("files"),
            },
            {
              id: "act:discussion",
              group: "actions" as const,
              title: "打开旁路讨论",
              subtitle: "从主 Run 单独讨论，选择回复原文合并",
              keywords: "side discussion 旁路 讨论 快照 合并",
              onSelect: () => onOpenSidecarTab("discussion"),
            },
            {
              id: "act:queue",
              group: "actions" as const,
              title: "查看候选任务队列",
              subtitle: "入队不等于启动，需人工显式确认",
              badge: pendingQueueCount > 0 ? `${pendingQueueCount} 待确认` : undefined,
              badgeTone: pendingQueueCount > 0 ? ("is-warn" as const) : undefined,
              keywords: "queue 队列 候选 任务",
              onSelect: () => onOpenSidecarTab("queue"),
            },
          ]
        : []),
      ...(workspace && runId
        ? [
            {
              id: "act:evidence",
              group: "actions" as const,
              title: "查看验证与证据",
              subtitle: "核查 Verifier 可信状态与 Event Journal 时间线",
              shortcut: "⌘E",
              keywords: "evidence verifier journal 证据 验证 时间线",
              onSelect: () => onOpenSidecarTab("evidence"),
            },
            {
              id: "act:fork",
              group: "actions" as const,
              title: "从当前 Run 创建分支",
              subtitle: "派生独立分支试探方案，不污染原会话",
              shortcut: "⌘⇧S",
              keywords: "fork branch 分支 对话",
              onSelect: onForkCurrentRun,
            },
          ]
        : []),
      {
        id: "act:readonly",
        group: "actions",
        title: readOnly ? "切换为默认审批 ask 模式" : "切换为只读探索模式",
        subtitle: readOnly
          ? "当前：只读探索（禁止写与命令副作用）"
          : "当前：默认审批 ask（副作用需经授权）",
        badge: readOnly ? "只读中" : "ask",
        badgeTone: readOnly ? "is-warn" : "is-muted",
        keywords: "readonly mode permission 只读 权限 审批",
        onSelect: onToggleReadOnly,
      },
      {
        id: "act:theme",
        group: "actions",
        title: "切换明暗主题",
        subtitle: "在宣纸暖石（浅色）与玄武岩夜色（深色）间切换",
        keywords: "theme dark light appearance 主题 深色 浅色 外观",
        onSelect: onToggleTheme,
      },
      ...(onConverseWorkflow
        ? [
            {
              id: "act:workflow-converse",
              group: "actions" as const,
              title: "通过对话创建工作流",
              subtitle: "向 Agent 描述流程需求或调试已有工作流并保存草案",
              keywords: "workflow create chat converse 工作流 对话 创建 调试 编排",
              onSelect: onConverseWorkflow,
            },
          ]
        : []),
      {
        id: "act:workflow",
        group: "actions",
        title: "查看工作流目录",
        subtitle: "只读检视已保存工作流、运行历史或立即触发",
        keywords: "workflow 工作流 流程 目录",
        onSelect: onOpenWorkflow,
      },
      {
        id: "act:models",
        group: "actions",
        title: "模型与供应商设置",
        subtitle: "管理预设、环境变量引用与两阶段工具准入",
        shortcut: "⌘,",
        keywords: "model provider settings 模型 供应商 设置 准入",
        onSelect: () => onOpenSettingsTab("models"),
      },
      {
        id: "act:doctor",
        group: "actions",
        title: "执行环境诊断（Doctor）",
        subtitle: "跳转到环境与关于页并运行只读健康自检",
        keywords: "doctor health diagnostics 诊断 健康 检查",
        onSelect: onRunDoctor,
      },
    ];
    const actionItems = rawActionItems.filter((item) =>
      (!batchRunReadOnly || !["act:toggle-sidecar","act:changes","act:files","act:discussion","act:queue","act:evidence","act:fork"].includes(item.id)) &&
      matchesTokens(`${item.title} ${item.subtitle ?? ""} ${item.keywords}`),
    );

    const sessionItems: PaletteItem[] = runs
      .filter((r) => !r.archived)
      .filter((r) => matchesTokens(`${r.title} ${r.task} ${r.run_id}`))
      .slice(0, normalizedQuery ? 8 : 5)
      .map((r) => {
        const meta = resolvePaletteRunMeta(r);
        return {
          id: `ses:${r.run_id}`,
          group: "sessions",
          title: r.title || r.task || r.run_id,
          subtitle: r.run_id,
          badge: meta.badge,
          badgeTone: meta.badgeTone,
          dotColor: meta.dotColor,
          keywords: `${r.title} ${r.task} ${r.run_id}`,
          onSelect: () => onSelectRun(r.run_id),
        };
      });

    const presetItems: PaletteItem[] = providerPresets
      .filter((p) => matchesTokens(`${p.name} ${p.model} ${p.base_url}`))
      .map((p) => ({
        id: `pre:${p.name}`,
        group: "presets",
        title: `${p.name}${p.model ? ` · ${p.model}` : ""}`,
        subtitle: p.base_url,
        badge: p.active ? "当前激活" : undefined,
        badgeTone: p.active ? "is-ok" : undefined,
        keywords: `${p.name} ${p.model} ${p.base_url}`,
        onSelect: () => onActivatePreset(p),
      }));

    const fileItems: PaletteItem[] =
      !batchRunReadOnly && normalizedQuery && flatFiles
        ? matchWorkspaceFiles(flatFiles, query, 8).map((file) => ({
            id: `file:${file.relative}`,
            group: "files",
            title: file.name,
            subtitle: file.dir || "工作区根目录",
            keywords: file.relative,
            onSelect: () => onOpenFileTab(file.relative),
          }))
        : [];

    return [...actionItems, ...sessionItems, ...presetItems, ...fileItems];
  }, [
    open,
    query,
    workspace,
    runId,
    batchRunReadOnly,
    runs,
    providerPresets,
    changesCount,
    pendingQueueCount,
    readOnly,
    flatFiles,
    onNewTask,
    onSelectRun,
    onToggleSidecar,
    onOpenSidecarTab,
    onOpenFileTab,
    onForkCurrentRun,
    onToggleReadOnly,
    onToggleTheme,
    onOpenWorkflow,
    onOpenSettingsTab,
    onRunDoctor,
    onActivatePreset,
  ]);

  useLayoutEffect(() => {
    setActiveId(flatItems[0]?.id ?? null);
  }, [query, open, workspace]);

  useLayoutEffect(() => {
    if (open && activeId === null && flatItems.length > 0) setActiveId(flatItems[0].id);
  }, [open, activeId, flatItems]);

  const activeIndex = activeId === null ? (flatItems.length ? 0 : -1) : flatItems.findIndex((item) => item.id === activeId);
  const moveActive = (direction: 1 | -1) => {
    const size = flatItems.length;
    if (!size) return;
    setActiveId((id) => {
      const index = id === null ? 0 : flatItems.findIndex((item) => item.id === id);
      const next = index < 0 ? (direction === 1 ? 0 : size - 1) : (index + direction + size) % size;
      return flatItems[next].id;
    });
  };

  if (!open) return null;

  const executeItem = (item: PaletteItem | undefined) => {
    if (!item) return;
    onClose();
    item.onSelect();
  };

  return (
    <div
      className="wb-cmdk-backdrop"
      onMouseDown={(e) => {
        if (e.target === e.currentTarget) {
          onClose();
        }
      }}
    >
      <div
        className="wb-cmdk-dialog"
        role="dialog"
        aria-modal="true"
        aria-label="全局命令面板"
        data-testid="command-palette"
      >
        <div className="wb-cmdk-head">
          <svg
            width="15"
            height="15"
            viewBox="0 0 16 16"
            fill="none"
            stroke="currentColor"
            strokeWidth="1.5"
            strokeLinecap="round"
            aria-hidden="true"
          >
            <circle cx="7" cy="7" r="4.6" />
            <path d="m10.5 10.5 3.1 3.1" />
          </svg>
          <input
            ref={inputRef}
            type="search"
            aria-label="搜索命令、会话或文件"
            placeholder="输入命令、会话标题、模型预设或工作区文件名…"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            onKeyDown={(e) => {
              const ime = e.nativeEvent.isComposing || e.nativeEvent.keyCode === 229;
              if (ime) return;
              if (e.key === "Escape") {
                e.preventDefault();
                e.stopPropagation();
                onClose();
                return;
              }
              if (e.key === "ArrowDown" && flatItems.length > 0) {
                e.preventDefault();
                moveActive(1);
                return;
              }
              if (e.key === "ArrowUp" && flatItems.length > 0) {
                e.preventDefault();
                moveActive(-1);
                return;
              }
              if (e.key === "Enter" && flatItems.length > 0) {
                e.preventDefault();
                executeItem(flatItems[activeIndex]);
              }
            }}
          />
          <kbd className="wb-launcher-kbd">Esc</kbd>
        </div>

        <div className="wb-cmdk-list" role="listbox" aria-label="命令面板结果">
          {flatItems.length === 0 ? (
            fileIndexStatus !== "loading" && fileIndexStatus !== "failed" && (
              <div className="wb-cmdk-empty">
                未找到与「{query.trim()}」匹配的命令、会话或文件
              </div>
            )
          ) : (
            GROUP_LABELS.map((group) => {
              const itemsInGroup = flatItems.filter((item) => item.group === group.key);
              if (itemsInGroup.length === 0) return null;
              return (
                <div className="wb-cmdk-group" key={group.key}>
                  <div className="wb-cmdk-group-title">{group.label}</div>
                  {itemsInGroup.map((item) => {
                    const globalIdx = flatItems.indexOf(item);
                    const isActive = globalIdx === activeIndex;
                    return (
                      <button
                        key={item.id}
                        type="button"
                        role="option"
                        aria-selected={isActive}
                        className={"wb-cmdk-item" + (isActive ? " is-active" : "")}
                        onMouseEnter={() => setActiveId(item.id)}
                        onClick={() => executeItem(item)}
                      >
                        {item.dotColor && (
                          <span
                            className="wb-cmdk-dot"
                            style={{ background: item.dotColor }}
                            aria-hidden="true"
                          />
                        )}
                        <span className="wb-cmdk-item-copy">
                          <strong>{item.title}</strong>
                          {item.subtitle && <small>{item.subtitle}</small>}
                        </span>
                        {item.badge && (
                          <span className={"wb-badge " + (item.badgeTone || "is-muted")}>
                            {item.badge}
                          </span>
                        )}
                        {item.shortcut && <kbd className="wb-launcher-kbd">{item.shortcut}</kbd>}
                      </button>
                    );
                  })}
                </div>
              );
            })
          )}
        </div>

        {activeId !== null && activeIndex < 0 && flatItems.length > 0 && <p role="status">选中的结果已变化，请重新选择。</p>}
        {fileIndexStatus === "loading" && (
          <div className="wb-cmdk-empty" role="status">正在检索工作区文件索引…</div>
        )}
        {fileIndexStatus === "failed" && (
          <div className="wb-cmdk-empty">
            <span role="status">无法读取工作区文件索引。</span>{" "}
            <button
              type="button"
              onClick={() => {
                loadWorkspaceFiles();
                inputRef.current?.focus();
              }}
            >
              重试文件搜索
            </button>
          </div>
        )}

        <div className="wb-cmdk-foot">
          <span>↑↓ 选择 · Enter 执行 · Esc 关闭</span>
          <span>Cairn Command Deck</span>
        </div>
      </div>
    </div>
  );
}
