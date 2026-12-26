/**
 * [INPUT]: Studio Go 请求和响应合同。
 * [OUTPUT]: 个人关注清单、传输 DTO、旁路会话与选段回执、实例状态、Host 只读观察、目标交接核验及阻塞项复查线索和任务历史分页及显式创建回执。
 * [POS]: WebView 透传 Journal 和实例视图。
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 * Author: fxbin
 */

export interface AttentionItem {
  id: string;
  title: string;
  detail: string;
  status: string;
}

export interface AttentionView {
  at: string;
  agenda: AttentionItem[];
  mandates: AttentionItem[];
  opportunities: AttentionItem[];
  issues: AttentionItem[];
  gaps: string[];
}

export interface ErrorBody {
  code: string;
  message: string;
  run_id?: string;
  operation_id?: string;
  fingerprint?: string;
  summary?: string;
}

export interface OKResult {
  ok: boolean;
}

export interface HealthResult {
  ok: boolean;
  app_name: string;
  version: string;
  go_version: string;
  user_root?: string;
}

export interface WorkspaceStatus {
  path: string;
  exists: boolean;
  is_workspace: boolean;
  has_agent_dir: boolean;
  has_config: boolean;
  git_root?: string;
  branch?: string;
  dirty: boolean;
  state_dir: string;
  config_path: string;
  config_loaded: boolean;
  config_error?: string;
  config_source?: string;
  config_fingerprint?: string;
  active_run_id?: string;
  active_run_note?: string;
}

export interface RecentProject {
  path: string;
  name: string;
  last_used: string;
  pinned: boolean;
  archived: boolean;
}

export interface RunHistoryView {
  run_id: string;
  session_id?: string;
  prev_run_id?: string;
  task: string;
  state: string;
  phase: string;
  created_at: string;
  updated_at: string;
  title: string;
  pinned: boolean;
  archived: boolean;
  waiting_approval: boolean;
  waiting_reconcile: boolean;
  operation_liveness?: "in_flight" | "unknown" | "owner_lost";
  /** 阶段展示词，由 Go 侧统一词表下发；前端只渲染。 */
  phase_label?: string;
  batch_workflow_read_only?: boolean;
}

export interface SideDiscussionRequest {
  workspace: string;
  side_session_id?: string;
  side_run_id?: string;
  target_run_id?: string;
  source_event_hash?: string;
  excerpts?: string[];
  question?: string;
  action?: "start" | "continue" | "resume" | "abort";
  job_id?: string;
  merge_id?: string;
}

export interface SideDiscussionJob {
  id: string;
  status: "" | "running" | "cancelling" | "finished" | "failed";
  action?: SideDiscussionRequest["action"];
  side_session_id?: string;
  side_run_id?: string;
  error?: string;
}

export interface SideDiscussionRun {
  history: RunHistoryView;
  response?: string;
}

export interface SideDiscussionMergePreview {
  source_event_hash: string;
  source_run_id: string;
  target_run_id: string;
  response: string;
}

export interface SideDiscussionMergeStatus {
  id: string;
  status: "queued" | "applied" | "rejected";
  reason?: string;
}

export interface StartRunRequest {
  workspace: string;
  state_dir?: string;
  task: string;
  model?: string;
  session_id?: string;
  prev_run_id?: string;
  fork_source?: string;
  fork_source_run_id?: string;
  mode?: string;
  require_session_tail?: boolean;
}

export interface StartRunAck {
  run_id: string;
  session_id?: string;
  state: string;
}

export interface ResumeRequest {
  workspace: string;
  state_dir?: string;
  run_id: string;
  approve: boolean;
  fingerprint: string;
  reason?: string;
  model?: string;
  mode?: string;
}

export interface AbortRequest {
  workspace: string;
  state_dir?: string;
  run_id: string;
  reason: string;
}

export interface ResolveRequest {
  workspace: string;
  state_dir?: string;
  run_id: string;
  operation_id: string;
  verdict: string;
  note: string;
  evidence: string;
}

export interface CancelRequest {
  run_id: string;
  reason?: string;
}

export interface WorkspaceRequest {
  workspace: string;
  state_dir?: string;
  query?: string;
  include_archived?: boolean;
}

export interface ContextPinRequest {
  workspace: string;
  run_id: string;
  pin_id?: string;
  text?: string;
}

export interface ContextPinRecord {
  pin_id: string;
  content_ref: { sha256: string; media_type: string; bytes: number };
  source_seq: number;
}

export interface ContextCompactRequest {
  workspace: string;
  run_id: string;
  before_seq?: number;
  keep_last?: number;
  through_seq?: number;
  through_hash?: string;
  first_seq?: number;
  last_seq?: number;
  first_hash?: string;
  last_hash?: string;
}

interface CompactionEnd {
  closed_seq: number;
  closed_event_hash: string;
}

export interface ContextCompactPreview {
  prefix?: {
    run_id: string;
    through_seq: number;
    through_event_hash?: string;
    new_closed_turns: number;
    retained_closed_turns: number;
    can_request: boolean;
  };
  range?: { first: CompactionEnd; last: CompactionEnd; inside: number; outside: number; can_request: boolean };
}

export interface ContextCompactAck {
  request_seq: number;
}

export interface RuntimeHostObservationRequest {
  workspace: string;
  run_id: string;
}

export interface RuntimeHostObservation {
  run_id: string;
  phase_label: string;
  run_terminal: boolean;
  journal_sequence: number;
  pending_approval: boolean;
  workflow_binding: string;
  workflow_basis: string;
  host_liveness: string;
  pending_operation?: {
    id: string;
    started_event_hash: string;
    liveness: string;
    basis: string;
  };
}

export interface ContextInspectionSource {
  seq: number;
  event_hash: string;
}

export interface ContextPromptMeasurement extends ContextInspectionSource {
  tokens: number;
}

export interface ContextCheckpointInspection extends ContextInspectionSource {
  first_seq: number;
  last_seq: number;
  estimated_before: number;
  estimated_after: number;
  units_source?: string;
}

export interface ContextInspection {
  run_id: string;
  observed_at: ContextInspectionSource;
  last_provider?: ContextPromptMeasurement;
  last_estimated?: ContextPromptMeasurement;
  prefix?: ContextCheckpointInspection;
  range?: ContextCheckpointInspection;
  active_pins: number;
  pending_compaction_seq?: number;
}

export interface ContextRecallCursor {
  run_id: string;
  before_seq?: number;
}

export interface ContextRecallRequest {
  workspace: string;
  run_id: string;
  query: string;
  include_chain?: boolean;
  cursor?: ContextRecallCursor;
}

export interface ContextRecallHit extends ContextInspectionSource {
  run_id: string;
  source: "task" | "assistant";
  excerpt: string;
}

export interface ContextRecallPage {
  run_id: string;
  hits: ContextRecallHit[];
  next?: ContextRecallCursor;
  chain_limited?: boolean;
}

export interface InspectRequest {
  workspace: string;
  state_dir?: string;
  run_id: string;
  include_events?: boolean;
}

export interface RunStatusView {
  run_id: string;
  session_id?: string;
  state: string;
  phase?: string;
  waiting_approval: boolean;
  waiting_reconcile: boolean;
  response_preview?: string;
  error_code?: string;
  error_message?: string;
  /** 阶段与状态的展示词，由 Go 侧统一词表下发；前端只渲染。 */
  phase_label?: string;
  state_label?: string;
}

export interface DomainEvent {
  schema_version: number;
  event_id: string;
  run_id: string;
  workspace_hash: string;
  seq: number;
  occurred_at: string;
  type: string;
  turn_id?: string;
  operation_id?: string;
  attempt_id?: string;
  payload: unknown;
  prev_hash: string;
  event_hash: string;
}

export interface StreamEvent {
  workflow_id?: string;
  workflow?: WorkflowInstanceView;
  next_action?: string;
  workspace?: string;
  kind: string;
  run_id?: string;
  session_id?: string;
  seq?: number;
  occurred_at?: string;
  event?: DomainEvent;
  status?: RunStatusView;
  error?: ErrorBody;
}

export interface FileNode {
  name: string;
  relative: string;
  path: string;
  kind: string;
  size?: number;
  children?: FileNode[];
  reason?: string;
}

export interface FilePreview {
  relative: string;
  path: string;
  language?: string;
  size: number;
  truncated: boolean;
  binary: boolean;
  text?: string;
  reason?: string;
}

export interface ChangeEntry {
  relative: string;
  status: string;
  agent_owned: boolean;
  evidence?: string;
  additions?: number;
  deletions?: number;
}

export interface ChangeSet {
  root: string;
  branch?: string;
  base_branch?: string;
  entries: ChangeEntry[];
  added: number;
  deleted: number;
  modified: number;
  untracked: number;
  total_additions?: number;
  total_deletions?: number;
}

export interface QueueItem {
  input_id: string;
  state: string;
  target_run_id?: string;
  reason?: string;
  content_preview?: string;
}

export interface QueueSubmitRequest {
  workspace: string;
  state_dir?: string;
  content: string;
  input_id?: string;
}

export interface QueueActionRequest {
  model?: string;
  mode?: string;
  workspace: string;
  state_dir?: string;
  input_id: string;
  reason?: string;
}

export interface SessionNode {
  run_id: string;
  session_id?: string;
  prev_run_id?: string;
  task: string;
  state: string;
  phase?: string;
  children?: string[];
}

export interface SessionTreeView {
  nodes: Record<string, SessionNode>;
  roots: string[];
}

export interface EvidenceVerification {
  verification_seq?: number;
  verification_ok: boolean;
}

export interface EvidenceMetrics {
  turns: number;
  tool_calls: number;
  input_tokens: number;
  output_tokens: number;
  usage_estimated: boolean;
  context_compactions: number;
  wall_time_ms: number;
}

export interface EvidenceView {
  state: string;
  outcome: string;
  failure_class?: string;
  stop_reason?: string;
  trusted: boolean;
  verification: EvidenceVerification;
  metrics: EvidenceMetrics;
  /** 状态、结果与完成证据可信度的展示词，由 Go 侧统一词表下发；前端只渲染。 */
  state_label?: string;
  outcome_label?: string;
  trust_label?: string;
}

export interface RunSummary {
  // 与 app.RunSummary 对齐的宽松投影；未知字段在桥接层省略。
  [key: string]: unknown;
}

export interface RunDetail {
  run_id: string;
  session_id?: string;
  state: string;
  phase?: string;
  task?: string;
  summary: RunSummary;
  events?: DomainEvent[];
  /** 阶段与状态的展示词，由 Go 侧统一词表下发；前端只渲染。 */
  phase_label?: string;
  state_label?: string;
}

export interface SteeringRequest {
  run_id: string;
  input_id?: string;
  content: string;
}

/** Provider 探测回执保留非敏感身份绑定，供用户明确确认准入。 */
export interface ProviderProbeView {
 result: string;
 provider_kind?: string;
 model?: string;
 error?: string;
 evidence_fingerprint?: string;
 config_fingerprint?: string;
 request_profile_fingerprint?: string;
 tool_roundtrip?: string;
 usage_streamed: boolean;
}

/** 准入确认必须携带所见配置与证据，不能由模型或展示状态推导授权。 */
export interface ProviderAdmissionRequest {
 workspace: string;
 state_dir?: string;
 evidence_fingerprint: string;
 config_fingerprint: string;
 request_profile_fingerprint: string;
 reason: string;
 supersedes?: string;
}

/**
 * models.dev 模型目录查询与过滤条件。
 */
export interface ModelCatalogRequest {
  provider?: string;
  query?: string;
  tool_call_only?: boolean;
  reasoning_only?: boolean;
  refresh?: boolean;
  limit?: number;
}

/**
 * models.dev 目录中单个供应商的非敏感摘要投影；仅供预填参考。
 */
export interface ModelCatalogProviderView {
  id: string;
  name: string;
  api_base_url?: string;
  env_names?: string[];
  model_count: number;
}

/**
 * models.dev 目录中单个模型的元数据建议投影；目录建议不构成已验证能力。
 */
export interface ModelCatalogEntryView {
  provider: string;
  id: string;
  name: string;
  family?: string;
  tool_call: boolean;
  reasoning: boolean;
  temperature: boolean;
  context_tokens: number;
  output_tokens: number;
  input_usd_per_million: number;
  output_usd_per_million: number;
}

/**
 * models.dev 模型目录查询的完整返回结果。
 */
export interface ModelCatalogView {
  providers: ModelCatalogProviderView[];
  models: ModelCatalogEntryView[];
  fetched_at?: string;
  from_stale_cache: boolean;
  total_providers: number;
  total_models: number;
}

/**
 * 已保存命名 Provider 连接预设的非敏感投影。
 */
export interface ProviderPresetView {
  name: string;
  protocol: string;
  model: string;
  base_url: string;
  api_key_env: string;
  admission: string;
  active: boolean;
}

/**
 * 保存命名 Provider 连接预设的显式请求；仅携带环境变量标识符。
 */
export interface SaveProviderPresetRequest {
  workspace: string;
  name: string;
  base_url: string;
  model: string;
  api_key_env: string;
  protocol?: string;
  admission?: string;
  overwrite?: boolean;
  user_scope?: boolean;
}

/**
 * Provider 连接配置向导的显式输入；可选同步保存为命名预设。
 */
export interface ProviderSetupRequest {
  base_url: string;
  model: string;
  api_key_env: string;
  workspace: string;
  admission?: string;
  overwrite?: boolean;
  user_scope?: boolean;
  catalog_url?: string;
  catalog_cache?: string;
  save_preset?: string;
  overwrite_preset?: boolean;
}

/**
 * Provider 连接配置向导生成结果的非敏感投影。
 */
export interface ProviderSetupView {
  config_path: string;
  api_key_env: string;
  catalog_matched: boolean;
  probe_ran: boolean;
  notes?: string[];
}

export type WorkflowNodeKind = "execute" | "script" | "verify" | "accept";

export interface WorkflowStepSpec {
  task: string;
  id?: string;
  kind?: WorkflowNodeKind;
  model?: string;
  mode?: string;
  argv?: string[];
  inputs?: string[];
  max_attempts?: number;
  retry_from?: string;
}

export interface WorkflowDefinitionItem {
  id: string;
  workspace?: string;
  name: string;
  steps: WorkflowStepSpec[];
  max_steps?: number;
  revision?: number;
  legacy?: boolean;
}

export interface WorkflowAttemptView {
  number: number;
  started_seq: number;
  run_id?: string;
  state: string;
  error_class?: string;
  decision?: string;
  reason?: string;
  terminal?: { seq: number; event_hash: string };
  output?: { ref?: string };
}

export interface WorkflowInstanceStep {
  id: string;
  index?: number;
  kind: string;
  state: string;
  input?: unknown;
  output?: unknown;
  started_at?: string;
  ended_at?: string;
  run_id?: string;
  run_phase?: string;
  attempts?: WorkflowAttemptView[];
}

export interface WorkflowVerificationView {
  worker_run_id: string;
  program_run_id?: string;
  review_run_id?: string;
  evaluation: {
    verdict: string;
    criteria: Array<{ criterion_id: string; verdict: string; reason?: string }>;
  };
  coverage: {
    entries: Array<{ object_id: string; status: string; reason?: string }>;
  };
  findings: {
    confirmed?: WorkflowFindingView[] | null;
    inconclusive?: WorkflowFindingView[] | null;
  };
}

interface WorkflowFindingView {
  id: string;
  status: string;
  description: string;
}

export type TaskState = "active" | "paused" | "completed" | "cancelled";

export interface ScheduleCatalogRequest extends WorkspaceRequest {
  limit?: number;
  cursor?: string;
}

export interface ScheduleCatalogItem {
  id: string;
  task_id: string;
  task_revision: number;
  first_at: string;
}

export interface ScheduleCatalogPage {
  registrations: ScheduleCatalogItem[];
  next_cursor?: string;
}

export interface ScheduleDetailRequest extends WorkspaceRequest {
  schedule_id: string;
}

export interface ScheduleDetailView {
  registration: ScheduleCatalogItem;
  confirmation?: {
    state: string;
    confirmed_at: string;
    expires_at: string;
    revoked_at?: string;
  };
  dispatch?: {
    slot: string;
    claimed_at: string;
    state: string;
    reason?: string;
    first_run_id?: string;
    run_id?: string;
    run_phase?: string;
  };
}

export interface ScheduleContinuationRequest extends ScheduleDetailRequest {
  digest: string;
  expires_at?: string;
}

export interface ScheduleContinuationView {
  can_run?: boolean;
  state: string;
  digest?: string;
  first_run_id?: string;
  task_id?: string;
  task_revision?: number;
  steps?: { id: string; kind: string }[];
  expires_at?: string;
}

export interface BuilderReviewLookup {
  workspace: string;
  draft_id: string;
  revision: number;
}

export interface BuilderCandidateView {
  digest: string;
  review_only: boolean;
  dependency_waves: string[][];
  draft: { name: string; nodes: Array<{ id: string; kind: string; goal: string; depends_on?: string[] }> };
}

export interface BuilderSourceReviewRequest {
  workspace: string;
  intent: string;
}

export interface BuilderSourceReviewView {
  destination: string;
  model: string;
  intent: string;
  digest: string;
}

export interface BuilderSourceGenerateRequest extends BuilderSourceReviewRequest {
  confirmed_digest: string;
}

export interface BuilderSourceGenerateView {
  review: BuilderCandidateView;
  proposal: string;
}

export interface BuilderCandidateRequest {
  workspace: string;
  intent: string;
  proposal: string;
}

// Only preview may interpret the single proposal payload as temporary role input.
export interface BuilderCandidatePreviewRequest extends BuilderCandidateRequest {
  preview_mode?: "case-assignment";
}

export interface BuilderCandidateSaveRequest extends BuilderCandidateRequest {
  draft_id: string;
  expected_revision: number;
  confirmed_digest: string;
}

export interface BuilderReviewView {
  id: string;
  revision: number;
  review: BuilderCandidateView;
}

export interface BuilderDataRunRequest extends BuilderReviewLookup {
  draft_digest: string;
  bindings: { node_id: string; operation: string; text?: string }[];
}

export interface BuilderDataRunConfirmation extends BuilderDataRunRequest {
  confirmed_digest: string;
  record_receipt: boolean;
}

export interface BuilderDataReview {
  draft_id: string;
  draft_revision: number;
  draft_digest: string;
  digest: string;
  steps: { node_id: string; operation?: string; depends_on?: string[]; input_bytes?: number; input_digest?: string }[];
}

export interface BuilderDataExecution {
  review: BuilderDataReview;
  receipt_digest?: string;
  results: { node_id: string; state: string; output?: string; output_digest?: string; blocked_by?: string[]; reason?: string }[];
}

export interface BuilderDataSeriesRunRequest extends BuilderDataRunRequest {
  series_id: string;
  first_at: string;
  interval_minutes: number;
  window_minutes: number;
  count: number;
}

export interface BuilderDataSeriesRunConfirmation extends BuilderDataSeriesRunRequest {
  confirmed_digest: string;
}

export interface BuilderDataSeriesRunPreview {
  series_id: string;
  review: BuilderDataReview;
  slots: BuilderTimingReviewView["slots"];
  digest: string;
}

export interface BuilderDataSeriesControlRequest extends BuilderDataSeriesRequest {
  digest: string;
}

export interface BuilderDataSeriesControlView {
  series_id: string;
  digest?: string;
  state: string;
}

export interface BuilderAgentSeriesRequest extends BuilderReviewLookup {
  series_id: string;
  first_at: string;
  interval_minutes: number;
  window_minutes: number;
  count: number;
}

export interface BuilderAgentSeriesConfirmation extends BuilderAgentSeriesRequest {
  confirmed_digest: string;
}

export interface BuilderAgentSeriesPreview {
  series_id: string;
  review: BuilderAgentReview;
  digest: string;
  slots: { index: number; at: string; expires_at: string }[];
}

export interface BuilderAgentSeriesControlRequest {
  workspace: string;
  series_id: string;
  digest: string;
}

export interface BuilderAgentSeriesStatus {
  series_id: string;
  digest?: string;
  state: string;
  slots?: { index: number; workflow_id?: string; run_ids?: string[]; waiting_for_human: boolean }[];
  skipped?: number[];
}

export interface BuilderAgentRequest extends BuilderReviewLookup {
  launch_id: string;
}

export interface BuilderAgentConfirmation extends BuilderAgentRequest {
  confirmed_digest: string;
}

export interface BuilderAgentReview {
  selection: { draft_id: string; revision: number; launch_id: string; preset: string };
  workspace: string;
  draft_digest: string;
  destination: string;
  model: string;
  data_scope: string;
  nodes: { id: string; kind: string; prompt?: string; inputs?: string[] }[];
  digest: string;
}

export interface StudioBuilderAgentResult {
  outcome: {
    view: {
      workflow_id: string;
      finish_state?: string;
      phase?: string;
      steps: { id: string; state: string; run_id?: string }[];
    };
  };
  interrupted: boolean;
}

export interface BuilderModelDataConfirmation extends BuilderDataRunRequest {
  confirmed_digest: string;
}

export interface BuilderModelDataReview {
  data: BuilderDataReview;
  preset: string;
  destination: string;
  model: string;
  instruction: string;
  payload: string;
  digest: string;
  output_format?: string;
}

export interface BuilderArtifactInputRequest extends BuilderDataRunRequest {
  artifact_digest: string;
  target_node_id: string;
  source_field?: string;
}

export interface BuilderArtifactInputConfirmation extends BuilderArtifactInputRequest {
  confirmed_digest: string;
}

export interface BuilderArtifactInputReview {
  data: BuilderDataReview;
  artifact_digest: string;
  source_attempt_id: string;
  source_draft_id: string;
  source_draft_revision: number;
  source_node_id: string;
  source_output_digest: string;
  target_node_id: string;
  digest: string;
  source_field?: string;
  projected_input_digest?: string;
}

export interface BuilderArtifactModelReview extends BuilderArtifactInputReview {
  preset: string;
  destination: string;
  model: string;
  instruction: string;
  payload: string;
}

export interface BuilderArtifactInputExecution {
  review_digest: string;
  results: BuilderDataExecution["results"];
}

export interface BuilderModelAttemptRequest {
  workspace: string;
  attempt_id: string;
}

export interface SaveBuilderModelArtifactRequest extends BuilderModelAttemptRequest {
  text: string;
}

export interface ReadBuilderModelArtifactRequest extends BuilderModelAttemptRequest {
  digest: string;
}

export interface BuilderModelArtifactRef {
  digest: string;
  attempt_id: string;
  output_digest: string;
}

export interface BuilderModelArtifact {
  version: number;
  attempt_id: string;
  draft_id: string;
  draft_revision: number;
  draft_digest: string;
  node_id: string;
  output_digest: string;
  text: string;
  output_format?: string;
}

export interface BuilderModelAttemptPreviewRequest extends BuilderDataRunRequest {
  attempt_id: string;
  output_format?: string;
}

export interface BuilderModelAttemptReview {
  model: BuilderModelDataReview;
  attempt_id: string;
  digest: string;
}

export interface BuilderModelAttemptConfirmation extends BuilderModelDataConfirmation {
  attempt_id: string;
  output_format?: string;
}

export interface BuilderModelAttemptResult {
  attempt_id: string;
  draft_id: string;
  draft_revision: number;
  model_node_id: string;
  state: string;
  started_at: string;
  finished_at?: string;
  nodes?: { node_id: string; state: string; output_digest?: string; blocked_by?: string[]; reason?: string }[];
  output_format?: string;
}

export interface BuilderModelDataExecution {
  review_digest: string;
  results: BuilderDataExecution["results"];
}

export interface BuilderDataSeriesRequest {
  workspace: string;
  series_id: string;
}

export interface BuilderDataSeriesDesktopView {
  series_id: string;
  state: string;
  slots: { index: number; at: string; expires_at: string; state: string; receipt_digest?: string }[];
}

export interface BuilderTimingReviewRequest extends BuilderReviewLookup {
  draft_digest: string;
  first_at: string;
  interval_minutes: number;
  window_minutes: number;
  count: number;
}

export interface BuilderTimingReviewView {
  digest: string;
  slots: Array<{ index: number; at: string; expires_at: string }>;
}

export interface BuilderRehearsalRequest extends BuilderTimingReviewRequest {
  preview_digest: string;
  observe_at: string;
  results: Array<{ node_id: string; outcome: "passed" | "failed" }>;
}

export interface BuilderRehearsalView {
  slot_index: number;
  graph: {
    simulated: boolean;
    human_state: string;
    nodes: Array<{ id: string; state: string; blocked_by?: string[] }>;
  };
}

export interface RecurringScheduleLookup extends WorkspaceRequest {
  series_id: string;
  task_id: string;
  digest?: string;
}

export interface RecurringScheduleRequest extends RecurringScheduleLookup {
  task_revision: number;
  definition_revision: number;
  plan_digest: string;
  draft_id?: string;
  draft_revision?: number;
  draft_digest?: string;
  first_at: string;
  interval_minutes: number;
  window_minutes: number;
  count: number;
}

export interface RecurringScheduleDesktopView {
  series_id: string;
  task_id: string;
  state: string;
  digest: string;
  draft_id?: string;
  draft_revision?: number;
  draft_digest?: string;
  slots: { index: number; at: string; expires_at: string }[];
}

export interface RecurringStartReview {
  series_id: string;
  consent_digest: string;
  task_id: string;
  task_revision: number;
  definition_id: string;
  definition_revision: number;
  definition_digest: string;
  draft_id?: string;
  draft_revision?: number;
  draft_digest?: string;
  slots: RecurringScheduleDesktopView["slots"];
  start_blockers?: string[];
  providers: {
    step_id: string;
    base_url: string;
    model: string;
    protocol: string;
    admitted: boolean;
    data_categories: string[];
  }[];
  digest: string;
}

export interface RecurringAutomationStartRequest extends RecurringScheduleLookup {
  review_digest: string;
}

export interface RecurringAutomationControlView {
  series_id: string;
  task_id: string;
  review_digest?: string;
  state: string;
}

export interface RecurringSlotResultRequest extends RecurringScheduleLookup {
  index: number;
}

export interface RecurringSlotResultView {
  index: number;
  state: string;
  task_id?: string;
  workflow_id?: string;
  workflow_phase?: string;
}

export interface TaskPlanPreviewRequest extends WorkspaceRequest {
  task_id: string;
  task_revision: number;
}

export interface TaskPlanBudgetSelection {
  mode: "preserve" | "set" | "remove";
  expected_definition_revision: number;
  prior_limit: string;
  proposed_limit: string;
}

export interface TaskPlanRevisionPreviewRequest extends TaskPlanPreviewRequest {
  budget_selection?: TaskPlanBudgetSelection;
}

export interface TaskPlanBudgetReview {
  editable: boolean;
  mode: "" | TaskPlanBudgetSelection["mode"];
  prior_limit: string;
  proposed_limit: string;
}

export interface TaskPlannerCandidateRequest extends TaskPlanPreviewRequest {
  baseline_digest: string;
  proposal: string;
}

export interface TaskPlannerCandidateView {
  task_id: string;
  task_revision: number;
  baseline_digest: string;
  candidate_digest: string;
  review_only: boolean;
  suggestions: { phase: string; goal: string; checkpoint: string }[];
}

export interface ReviewedTaskPlanSaveRequest extends TaskPlanPreviewRequest {
  expected_definition_revision: number;
  digest: string;
  budget_selection?: TaskPlanBudgetSelection;
}

export interface ReviewedTaskPlanSaveReceipt {
  task_id: string;
  definition_revision: number;
}

export interface InitialGoalPlanSelection {
  task_id: string;
  task_revision: string;
  definition_revision: string;
}

export interface InitialGoalHandoffRequest {
  workspace: string;
  goal_task_id: string;
  goal_revision: string;
  children: InitialGoalPlanSelection[];
}

export interface InitialGoalHandoffView {
  handoff_json: string;
}

export interface GoalHandoffInspectionRequest {
  workspace: string;
  handoff: string;
}

/** 以当前原生工作区和已选交接查询草案，预算保持十进制字符串。 */
export interface GoalBatchDraftRequest extends GoalHandoffInspectionRequest {
  proposed_max_model_requests: string;
}

/** 仅显示可交给人工复核的简报和未配置检查，不含运行或审批命令。 */
export interface GoalBatchDraftRow {
  criterion_id: string;
  statement: string;
  goal: string;
  deliverable: string;
  stop_condition: string;
  proposed_max_model_requests: string;
  missing_checks?: string[];
}

/** 宿主重验的已验收前缀及建议，不用于启动或批准。 */
export interface GoalBatchDraftView {
  status: "drafted" | "no_required_gaps";
  review_only: boolean;
  accepted_prefix: number;
  remaining_required: number;
  items: GoalBatchDraftRow[];
}

/** 后续冻结计划的只读检查，仅包含与原核验对齐的标识和观察。 */
export interface GoalHandoffRemainingView {
  sequence_digest: string;
  accepted_prefix: number;
  total: number;
  current_task_id: string;
  current_status: string;
  remaining_plan_checks: { position: number; task_id: string; criterion_id: string; observation: string }[];
}

export interface GoalHandoffInspection {
  progress: {
    preview: {
      goal_task_id: string; goal_revision: number; accepted_prefix: number; total: number; status: string;
      task_id?: string; review_only: boolean; sequence_digest?: string;
    };
    items: {
      position: number; task_id: string; criterion_id: string; status: string;
      blocker?: {
        reason: string; task_state: string; workflow_id?: string;
        next_review?: { kind: string; step_id?: string; run_id?: string };
      };
    }[];
  };
  coverage: {
    uncovered_criteria: number;
    uncovered_required_criteria?: number;
    criteria: {
      criterion_id: string; statement: string; listed: number; verified_accepted: number; uncovered: boolean;
    }[];
  };
}

export interface SavedTaskPlanReviewRequest extends TaskPlanPreviewRequest {
  definition_revision: number;
}

export interface ReviewedTaskPlanPrepareRequest extends SavedTaskPlanReviewRequest {
  digest: string;
  config_fingerprint: string;
}

export interface ReviewedTaskPlanPrepareReceipt {
  task_id: string;
  definition_revision: number;
  workflow_id: string;
}

export interface SavedTaskPlanReviewView {
  config_fingerprint?: string;
  frozen_limit?: string;
  plan: TaskPlanPreviewView;
  ready: boolean;
  reason?: string;
}

export interface TaskPlanPreviewView {
  task_id: string;
  budget_review?: TaskPlanBudgetReview;
  task_revision: number;
  expected_definition_revision: number;
  acceptance: string[] | null;
  definition: {
    revision: number;
    nodes: Array<{ id: string; kind: string; prompt?: string; inputs?: string[] }>;
    verification?: { criteria: Array<{ id: string; statement: string; required: boolean; checks: string[] | null }> };
  };
  digest: string;
}

export interface TaskCreationCriterion {
  id: string;
  statement: string;
  required: boolean;
  checks: string[];
}

export interface TaskCreateRequest extends WorkspaceRequest {
  goal: string;
  acceptance: string[];
  criteria?: TaskCreationCriterion[];
}

export interface TaskCreateReceipt {
  id: string;
  workspace_hash: string;
  revision: number;
  state: TaskState;
  definition: { goal: string; acceptance: string[]; criteria?: TaskCreationCriterion[] };
}

export interface TaskListRequest extends WorkspaceRequest {
  limit?: number;
  cursor?: string;
}

export interface TaskListItem {
  id: string;
  goal?: string;
  state?: TaskState;
  revision?: number;
  source_state: "known" | "unknown" | "blocked";
  reason?: string;
  latest_run?: { run_id: string; state?: string; verification_failed?: boolean };
  workflow_id?: string;
}

export interface TaskListPage {
  tasks: TaskListItem[];
  next_cursor?: string;
}

export interface TaskAssignment {
  run_id: string;
  session_id: string;
  run_state?: string;
  phase: string;
  verification: { trusted?: boolean; verification_seq?: number; verification_ok?: boolean };
  evidence?: { run_id: string; evidence_ref?: { sha256: string } };
}

/** Batch-v1 第一项准备绑定的独立制品引用；不从普通 V2 字段推断。 */
export interface BatchArtifactRefV1 { sha256: string; bytes: number; media_type: string; truncated_preview: string }

/** 第二项准备绑定保存的原来源坐标；不等于当前 Goal/前项状态或执行授权。 */
export interface GoalParallelBatchSecondSourceBindingV1 {
  version: number;
  goal_task_id: string;
  goal_revision: number;
  source_task_id: string;
  source_task_revision: number;
  source_workflow_id: string;
  source_receipt_ref: BatchArtifactRefV1;
  source_review_domain_digest: string;
  accepted_proof_digest: string;
  material_ref: BatchArtifactRefV1;
  material_domain_digest: string;
  recipient: string;
  recipient_prompt_sha256: string;
}
export interface GoalParallelBatchBindingV1 {
  version: number;
  batch_plan_ref: { sha256: string; bytes: number; media_type: string; truncated_preview: string };
  batch_plan_domain_digest: string;
  ordinal: number;
  target_pin_digest: string;
  /** 第二项已准备时的限定来源坐标；第一项不允许残留。 */
  second_source?: GoalParallelBatchSecondSourceBindingV1;
}

export interface TaskDetail {
  id: string;
  schema_version?: number;
  workspace_hash?: string;
  state: TaskState;
  revision: number;
  definition: { goal: string; acceptance: string[]; criteria?: TaskCreationCriterion[]; acceptance_digest?: string };
  progress?: { summary?: string; remaining?: string[] };
  created_at?: string;
  updated_at?: string;
  assignments: TaskAssignment[];
  workflow_binding?: {
    workflow_id: string;
    attached: boolean;
    plan_mode?: string;
    goal_parallel_batch_v1?: GoalParallelBatchBindingV1;
    max_model_requests?: number;
    authorized_revision?: number;
    rework_attempts?: number;
    definition_id?: string;
    definition_artifact?: { sha256: string; bytes: number; media_type: string; truncated_preview: string };
    prepared_goal_sequence_digest?: string;
    goal_sequence_digest?: string;
    config_fingerprint?: string;
    reviewed_plan_digest?: string;
    definition_revision?: number;
    recurring_series_id?: string;
    recurring_slot_index?: number;
  };
  workflow?: WorkflowInstanceView;
  completion?: { run_id: string; workflow_id?: string; sequence?: number; seq?: number; event_hash?: string; acceptance_digest?: string; evidence_ref?: Partial<BatchArtifactRefV1> };
}

export interface PreparedTaskBindingReviewRequest {
  workspace: string;
  task_id: string;
  task_revision: number;
  workflow_id: string;
  definition_revision: number;
}

export interface PreparedTaskBindingFacts extends Omit<PreparedTaskBindingReviewRequest, "workspace"> {
  reviewed_task_revision: number;
  definition_id: string;
  reviewed_plan_digest: string;
  frozen_artifact_digest: string;
  max_model_requests?: number;
  instance_observation: string;
  config_matches: boolean;
  stages: { id: string; kind: string }[];
}

export interface PreparedTaskBindingReview {
  status: "verified" | "missing" | "stale";
  facts?: PreparedTaskBindingFacts;
}

export interface PreparedTaskFirstStartRequest extends TaskContextReadRequest {
  revision: number;
  workflow_id: string;
  definition_revision: number;
}

export interface TaskControlRequest extends TaskContextReadRequest {
  action: "run" | "pause" | "resume" | "complete";
  revision: number;
  run_id?: string;
  assignment_id?: string;
  session_id?: string;
  review_recurring_series_id?: string;
}

export interface TaskRecurringReviewHint {
  task_id: string;
  accepted_revision: string;
  workflow_id: string;
  series_id: string;
  event_key: string;
  slot_index: number;
  at: string;
  review_only: boolean;
}

export interface TaskControlResult {
  error?: ErrorBody;
  recurring_review_observation_id?: string;
}

export interface TaskRecurringReviewReadRequest {
  workspace: string;
  task_id: string;
  series_id: string;
  accepted_revision: string;
  observation_id: string;
}

export interface TaskRecurringReviewReadAck {
  hint?: TaskRecurringReviewHint;
}

export interface TaskContextReadRequest {
  workspace: string;
  task_id: string;
  state_dir?: string;
}

export interface TaskTimelineRequest extends TaskContextReadRequest {
  cursor?: string;
}

export interface TaskTimelineEntry {
  id: string;
  source: "task" | "workflow" | "run";
  kind: string;
  at: string;
  sequence: number;
  event_hash?: string;
  workflow_id?: string;
  run_id?: string;
  session_id?: string;
  operation_id?: string;
  step?: string;
  attempt?: number;
  state?: string;
  artifact_sha256?: string;
}

export interface TaskTimelinePage {
  entries: TaskTimelineEntry[];
  gaps: Array<{ source: string; reason: string }>;
  next_cursor?: string;
}

export interface TaskContextResponse {
  context: {
    digest: string;
    runs: {
      status: "known" | "unknown" | "blocked";
      value?: Array<{ run_id: string; role: string }>;
    };
  };
  summary: string;
}

/** V2 原 Run 锚点沿用 App JSON 的 seq 字段。 */
export interface TaskParallelRunAnchorV2 {
  seq: number;
  event_hash: string;
}

export interface TaskParallelNodeStatusV2 {
  step_id: string;
  state: string;
  run_id?: string;
  claim_event_hash?: string;
  creation_event_id?: string;
  session_id?: string;
  creation_anchor?: TaskParallelRunAnchorV2;
  run_head?: TaskParallelRunAnchorV2;
  allowance?: number;
  model_requests?: number;
  output?: { sha256: string; bytes: number; media_type: string; truncated_preview?: string };
  run_phase?: string;
}

export interface TaskParallelStatusV2 {
  head_hash: string;
  ready_nodes: string[];
  active_nodes: string[];
  nodes: TaskParallelNodeStatusV2[];
  verification_digest?: string;
  research_provenance_digest?: string;
  workspace_observation?: string;
}

/** JSON 独立批次投影，不借旧单任务并行的身份。 */
export interface TaskParallelBatchStatusV1 extends TaskParallelStatusV2 {
  execution_digest: string;
  batch: {
    version: number;
    batch_plan_ref: BatchArtifactRefV1;
    batch_plan_domain_digest: string;
    ordinal: number;
    target: {
      path: string;
      expected_before_sha256: string;
      expected_after_sha256: string;
      expected_after_bytes: number;
      check_id: string;
      verification_arguments_sha256: string;
    };
    target_pin_digest: string;
    row_cap: number;
    total_cap: number;
    predecessor_source_ref: BatchArtifactRefV1 | null;
    root_prompts: { research_a: string; research_b: string };
  };
}
/** 第二项专属投影：当前仅同一真实 Task 绑定的 head1（原始 Created）可正向展示。 */
export interface TaskParallelBatchSecondStatusV2 extends TaskParallelStatusV2 {
  execution_digest: string;
  batch: {
    version: number;
    batch_plan_ref: BatchArtifactRefV1;
    batch_plan_domain_digest: string;
    ordinal: number;
    target: TaskParallelBatchStatusV1["batch"]["target"];
    target_pin_digest: string;
    row_cap: number;
    total_cap: number;
    source: GoalParallelBatchSecondSourceBindingV1;
    root_prompts: { research_a: string; research_b: string };
  };
}
export interface WorkflowInstanceView {
  workflow_id: string;
  plan_mode?: string;
  parallel_v2?: TaskParallelStatusV2;
  parallel_batch_v1?: TaskParallelBatchStatusV1;
  /** 第二项专属投影；不完整时仍保留负向标记及已知 Run 防护。 */
  parallel_batch_second_v2?: TaskParallelBatchSecondStatusV2;
  config_fingerprint?: string;
  plan_sha256?: string;
  authorization_source?: string;
  host_launch_v1?: { launch_sha256: string; prepared_revision: number };
  workspace_hash?: string;
  task_id?: string;
  task_state?: string;
  verification?: WorkflowVerificationView;
  verification_criteria?: Array<{ id: string; statement: string }>;
  definition?: { id: string; revision: number; artifact?: BatchArtifactRefV1 };
  definition_name?: string;
  session_id?: string;
  sequence?: number;
  phase?: string;
  created_at: string;
  finished: boolean;
  finish_state?: string;
  finish_reason?: string;
  resume_index: number;
  paused?: boolean;
  retry_targets?: string[];
  pending_approval?: { run_id: string; operation_id: string; fingerprint: string; summary?: string };
  operation_liveness?: "in_flight" | "unknown" | "owner_lost";
  pending_reconcile?: { run_id: string; operation_id: string; tool_name: string; side_effect_class: string };
  steps: WorkflowInstanceStep[];
}

export type WorkflowAction = "advance" | "pause" | "resume" | "cancel" | "retry" | "approve" | "reject" | "reconcile";

export interface WorkflowControlRequest extends WorkspaceRequest {
  workflow_id: string;
  action: WorkflowAction;
  sequence: number;
  step_id?: string;
  run_id?: string;
  operation_id?: string;
  fingerprint?: string;
  reason?: string;
  verdict?: string;
  evidence?: string;
}

export interface WorkflowStartRequest extends WorkspaceRequest {
  definition_id: string;
  revision: number;
  dry_run?: boolean;
}

export interface WorkflowRunAck {
  workflow_id: string;
  state: string;
  run_ids?: string[];
  session_id?: string;
  status?: WorkflowInstanceView;
}

export interface WorkflowControlResult {
  view: WorkflowInstanceView;
  next_action?: string;
  error?: ErrorBody;
}

/** 独立团队：用户明确提供的本地冻结包，工作区必须与本页选择一致。 */
export interface DecisionAcceptanceBundleRequest {
  workspace: string;
  bundle_json: string;
}

/** 再次明确人工接受同一原审阅，只完成已核验 Task。 */
export interface DecisionAcceptanceCommitRequest extends DecisionAcceptanceBundleRequest {
  review_json: string;
  review_digest: string;
  task_id: string;
  task_revision: number;
  accept_and_complete: true;
}

export interface DecisionAcceptanceRunView {
  step_id: string;
  run_id: string;
  creation_anchor: { seq: number; event_hash: string };
  run_head: { seq: number; event_hash: string };
  model_requests: number;
  physical_requests: number;
  output_ref: { sha256: string; bytes: number; media_type: string };
}

/** 专属实际冷核或完成回执；缺少证据时宿主拒绝，不能回退普通控制。 */
export interface DecisionAcceptanceView {
  version: number;
  status: "waiting_human" | "completed";
  task_id: string;
  task_revision: number;
  reviewed_task_revision: number;
  goal_id: string;
  goal_revision: number;
  workflow_id: string;
  workspace_hash: string;
  workflow_head_sequence: number;
  workflow_head_hash: string;
  review_digest: string;
  acceptance_digest: string;
  verification_digest: string;
  research_provenance_digest: string;
  workspace_observation: string;
  marker_sha256: string;
  marker_bytes: number;
  actual_model_requests: number;
  report_ref: { sha256: string; bytes: number; media_type: string };
  report: WorkflowVerificationView;
  runs: DecisionAcceptanceRunView[];
  human_accepted: boolean;
  task_completed: boolean;
  goal_advanced: boolean;
  workflow_finished: boolean;
  review_json?: string;
  task_digest?: string;
}

/** 仅原生明确提供的 schema7 非密钥冻结包；不接受外部 Host 标识。 */
export interface NativeBoundedConsentBundleRequest {
  workspace: string;
  bundle_json: string;
}

/** 明确既有准入、原交接与独立工作区的非密钥准备包。 */
export interface NativeBoundedPreparationRequest {
  workspace: string;
  packet_json: string;
}
/** 只提交同进程真实准备审阅摘要。 */
export interface NativeBoundedPreparationCommitRequest extends NativeBoundedPreparationRequest {
  review_digest: string;
}
/** 实际 Task1 审阅或 Task2 冷读回执，不授予运行许可。 */
export interface NativeBoundedPreparationView {
  version: 3;
  state: "reviewed"|"prepared";
  workspace: string;
  task_id: string;
  task_revision: 1|2;
  goal_id: string;
  goal_revision: 1;
  workflow_id: string;
  review_digest: string;
  provider_model: string;
  provider_review_digest: string;
  bundle_json?: string;
  launch_review_digest?: string;
  cold_only: boolean;
}

/** 同进程原挑战定位，不承载同意值、认证证明或执行权限。 */
export interface NativeBoundedConsentChoiceRequest {
  workspace: string;
  challenge_id: string;
  review_digest: string;
}

/** 两个已冻结操作槽的只读元数据。 */
export interface BoundedConsentSlotView {
  index: number;
  step_id: string;
  attempt: number;
  tool_name: string;
  arguments_sha256: string;
  arguments_bytes: number;
  approval_scope_digest: string;
  expected_before: string;
  expected_target_sha256: string;
  expected_target_bytes: number;
}

/** 原生控制器可见状态的只读元数据，不承载许可。 */
export interface BoundedConsentView {
  version: 3;
  state: "unselected" | "unconfirmed" | "pending" | "authenticating" | "issued" | "cancelled" | "revoked" | "burned" | "revoking" | "expired";
  workspace: string;
  challenge_id?: string;
  review_digest?: string;
  host_id?: string;
  workflow_id?: string;
  task_id?: string;
  task_revision?: number;
  goal_id?: string;
  goal_revision?: number;
  workspace_hash?: string;
  host_launch_sha256?: string;
  process_epoch_digest?: string;
  launch_review_digest?: string;
  prepared_task_digest?: string;
  goal_digest?: string;
  grant_digest?: string;
  start_attempted?: boolean;
  issued_at?: string;
  expires_at?: string;
  slots?: BoundedConsentSlotView[];
}

// 专属原宿主定位只用于冷读；不承载权限。
export interface NativeBoundedRunReadRequest {
  workspace: string;
  bundle_json: string;
  host_id: string;
}
export interface NativeBoundedRunStartRequest extends NativeBoundedRunReadRequest {
  challenge_id: string;
  review_digest: string;
  grant_digest: string;
}
export interface NativeBoundedRunAck {
  workspace: string;
  host_id: string;
  workflow_id: string;
  task_id: string;
  state: "attempt_registered" | "stop_requested";
}
/** 持久宿主回执与本进程回调分别展示，不推断实际进程状态。 */
export interface NativeBoundedRunView {
  version: 3;
  workspace: string;
  host_id: string;
  workflow_id: string;
  task_id: string;
  goal_id: string;
  launch_review_digest: string;
  state: "host_receipt_only" | "waiting_human";
  stop_request_recorded: boolean;
  close_recorded: boolean;
  local_start_attempted: boolean;
  local_callback_active: boolean;
  local_stop_available: boolean;
  grant_digest?: string;
  grant_event_hashes?: string[];
  workflow_head_sequence?: number;
  workflow_head_hash?: string;
  verified_runs?: DecisionAcceptanceRunView[];
  actual_model_requests?: number;
  report_ref?: {sha256:string;bytes:number;media_type:string};
}

// 专属人工验收报告，独立于授权和运行回执。
export interface NativeBoundedAcceptanceRequest extends NativeBoundedRunReadRequest {
  task_id: string;
  review_digest: string;
  accept_and_complete: boolean;
}
export interface NativeBoundedAcceptanceView {
  version: 3;
  workspace: string;
  host_id: string;
  task_id: string;
  task_revision: number;
  goal_id: string;
  goal_revision: number;
  workflow_id: string;
  launch_review_digest: string;
  state: "waiting_human" | "completed";
  review_digest: string;
  grant_digest: string;
  grant_event_hashes: [string,string];
  workflow_head_sequence: number;
  workflow_head_hash: string;
  report_ref: {sha256:string;bytes:number;media_type:string};
  report: WorkflowVerificationView;
  acceptance_attempted: boolean;
  human_accepted: boolean;
  task_completed: boolean;
  goal_advanced: boolean;
  workflow_finished: boolean;
  task_digest?: string;
}
