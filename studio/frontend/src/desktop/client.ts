/**
 * [INPUT]: 生成绑定与传输 DTO。
 * [OUTPUT]: 仅在原生端读取个人清单。统一调用工作台宿主方法，包括显式目标交接查询与持久任务创建。
 * [POS]: 组件通过此处连接 App 和事件出口。
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 * Author: fxbin
 */
import { Bindings as DesktopAPI, bridgeMode } from "./wails-api";
import type {
  AttentionView,
  ModelCatalogRequest,
  ModelCatalogView,
  ProviderPresetView,
  ProviderProbeView,
  ProviderAdmissionRequest,
  ProviderSetupRequest,
  ProviderSetupView,
  SaveProviderPresetRequest,
  AbortRequest,
  SteeringRequest,
  CancelRequest,
  ChangeSet,
  ErrorBody,
  EvidenceView,
  FileNode,
  FilePreview,
  HealthResult,
  ContextCompactAck,
  ContextCompactPreview,
  ContextCompactRequest,
  ContextInspection,
  RuntimeHostObservation,
  RuntimeHostObservationRequest,
  ContextPinRecord,
  ContextPinRequest,
  ContextRecallPage,
  ContextRecallRequest,
  InspectRequest,
  OKResult,
  QueueActionRequest,
  QueueItem,
  QueueSubmitRequest,
  RecentProject,
  ResolveRequest,
  ResumeRequest,
  RunDetail,
  SideDiscussionRequest,
  SideDiscussionJob,
  SideDiscussionRun,
  SideDiscussionMergePreview,
  SideDiscussionMergeStatus,
  RunHistoryView,
  SessionTreeView,
  StartRunAck,
  StartRunRequest,
  StreamEvent,
  WorkflowDefinitionItem,
  WorkflowStepSpec,
  WorkflowStartRequest,
  WorkflowRunAck,
  WorkflowInstanceView,
  TaskContextReadRequest,
  TaskControlRequest,
  PreparedTaskFirstStartRequest,
  TaskControlResult,
  TaskRecurringReviewReadAck,
  TaskRecurringReviewReadRequest,
  DecisionAcceptanceBundleRequest,
  DecisionAcceptanceCommitRequest,
  DecisionAcceptanceView,
  BoundedConsentView,
  NativeBoundedAcceptanceRequest,
  NativeBoundedAcceptanceView,
  NativeBoundedRunReadRequest,
  NativeBoundedRunStartRequest,
  NativeBoundedRunAck,
  NativeBoundedRunView,
  NativeBoundedPreparationRequest,
  NativeBoundedPreparationCommitRequest,
  NativeBoundedPreparationView,
  NativeBoundedConsentBundleRequest,
  NativeBoundedConsentChoiceRequest,
  TaskDetail,
  RecurringSlotResultRequest,
  RecurringSlotResultView,
  BuilderSourceReviewRequest,
  BuilderSourceReviewView,
  BuilderSourceGenerateRequest,
  BuilderSourceGenerateView,
  BuilderCandidatePreviewRequest,
  BuilderCandidateSaveRequest,
  BuilderCandidateView,
  BuilderRehearsalRequest,
  BuilderRehearsalView,
  BuilderReviewLookup,
  BuilderReviewView,
  BuilderDataRunRequest,
  BuilderDataRunConfirmation,
  BuilderDataReview,
  BuilderDataExecution,
  BuilderDataSeriesRunRequest,
  BuilderDataSeriesRunConfirmation,
  BuilderDataSeriesRunPreview,
  BuilderDataSeriesControlRequest,
  BuilderDataSeriesControlView,
  BuilderAgentSeriesRequest,
  BuilderAgentSeriesConfirmation,
  BuilderAgentSeriesPreview,
  BuilderAgentSeriesControlRequest,
  BuilderAgentSeriesStatus,
  BuilderAgentRequest,
  BuilderAgentConfirmation,
  BuilderAgentReview,
  StudioBuilderAgentResult,
  BuilderModelDataConfirmation,
  BuilderModelDataReview,
  SaveBuilderModelArtifactRequest,
  ReadBuilderModelArtifactRequest,
  BuilderModelArtifactRef,
  BuilderModelArtifact,
  BuilderArtifactInputRequest,
  BuilderArtifactInputConfirmation,
  BuilderArtifactModelReview,
  BuilderArtifactInputReview,
  BuilderArtifactInputExecution,
  BuilderModelAttemptRequest,
  BuilderModelAttemptPreviewRequest,
  BuilderModelAttemptReview,
  BuilderModelAttemptConfirmation,
  BuilderModelAttemptResult,
  BuilderModelDataExecution,
  BuilderDataSeriesRequest,
  BuilderDataSeriesDesktopView,
  BuilderTimingReviewRequest,
  BuilderTimingReviewView,
  RecurringScheduleLookup,
  RecurringAutomationStartRequest,
  RecurringAutomationControlView,
  RecurringStartReview,
  RecurringScheduleRequest,
  RecurringScheduleDesktopView,
  ScheduleCatalogPage,
  ScheduleCatalogRequest,
  ScheduleContinuationRequest,
  ScheduleContinuationView,
  ScheduleDetailRequest,
  ScheduleDetailView,
  TaskListPage,
  TaskPlannerCandidateRequest,
  TaskPlannerCandidateView,
  TaskPlanRevisionPreviewRequest,
  TaskPlanPreviewView,
  InitialGoalHandoffRequest,
  InitialGoalHandoffView,
  GoalHandoffInspectionRequest,
  GoalHandoffInspection,
  GoalHandoffRemainingView,
  GoalBatchDraftRequest,
  GoalBatchDraftView,
  PreparedTaskBindingReviewRequest,
  PreparedTaskBindingReview,
  SavedTaskPlanReviewRequest,
  SavedTaskPlanReviewView,
  ReviewedTaskPlanPrepareRequest,
  ReviewedTaskPlanPrepareReceipt,
  ReviewedTaskPlanSaveRequest,
  ReviewedTaskPlanSaveReceipt,
  TaskCreateRequest,
  TaskCreateReceipt,
  TaskListRequest,
  TaskTimelinePage,
  TaskTimelineRequest,
  TaskContextResponse,
  WorkflowControlRequest,
  WorkflowControlResult,
  WorkspaceRequest,
  WorkspaceStatus,
} from "./types";
import { subscribeStream } from "./events";

export class DesktopError extends Error {
  readonly body: ErrorBody;

  constructor(body: ErrorBody) {
    super(body.message || body.code);
    this.name = "DesktopError";
    this.body = body;
  }
}

function toErrorBody(error: unknown): ErrorBody {
  if (error && typeof error === "object") {
    const anyErr = error as Record<string, unknown>;
    if (typeof anyErr.code === "string" && typeof anyErr.message === "string") {
      return anyErr as unknown as ErrorBody;
    }
    if (typeof anyErr.message === "string") {
      return { code: "internal", message: anyErr.message };
    }
  }
  return { code: "internal", message: String(error) };
}

async function call<T>(fn: () => Promise<T>): Promise<T> {
  try {
    return await fn();
  } catch (error) {
    throw new DesktopError(toErrorBody(error));
  }
}

export const desktop = {
  readAttention: (): Promise<AttentionView> =>
    bridgeMode() === "wails" ? call(() => DesktopAPI.ReadAttention())
      : Promise.reject(new Error("个人关注清单仅在原生桌面端提供。")),
  listSideDiscussions: (request: SideDiscussionRequest): Promise<string[]> =>
    call(() => DesktopAPI.ListSideDiscussions(request)),
  sideDiscussionHistory: (request: SideDiscussionRequest): Promise<RunHistoryView[]> =>
    call(() => DesktopAPI.SideDiscussionHistory(request)),
  inspectSideDiscussion: (request: SideDiscussionRequest): Promise<SideDiscussionRun> =>
    call(() => DesktopAPI.InspectSideDiscussion(request)),
  startSideDiscussion: (request: SideDiscussionRequest): Promise<SideDiscussionJob> =>
    call(() => DesktopAPI.StartSideDiscussion(request)),
  sideDiscussionJobStatus: (request: SideDiscussionRequest): Promise<SideDiscussionJob> =>
    call(() => DesktopAPI.SideDiscussionJobStatus(request)),
  cancelSideDiscussion: (request: SideDiscussionRequest): Promise<SideDiscussionJob> =>
    call(() => DesktopAPI.CancelSideDiscussion(request)),
  previewSideDiscussionMerge: (request: SideDiscussionRequest): Promise<SideDiscussionMergePreview> =>
    call(() => DesktopAPI.PreviewSideDiscussionMerge(request)),
  mergeSideDiscussion: (request: SideDiscussionRequest): Promise<SideDiscussionMergeStatus> =>
    call(() => DesktopAPI.MergeSideDiscussion(request)),
  sideDiscussionMergeReceipt: (request: SideDiscussionRequest): Promise<SideDiscussionMergeStatus> =>
    call(() => DesktopAPI.SideDiscussionMergeReceipt(request)),
  readScheduleDetail: (request: ScheduleDetailRequest): Promise<ScheduleDetailView> =>
    call(() => DesktopAPI.ReadScheduleDetail(request)),
  readScheduleContinuation: (request: ScheduleDetailRequest): Promise<ScheduleContinuationView> =>
    call(() => DesktopAPI.ReadScheduleContinuation(request)),
  confirmScheduleContinuation: (request: ScheduleContinuationRequest): Promise<ScheduleContinuationView> =>
    call(() => DesktopAPI.ConfirmScheduleContinuation(request)),
  revokeScheduleContinuation: (request: ScheduleContinuationRequest): Promise<ScheduleContinuationView> =>
    call(() => DesktopAPI.RevokeScheduleContinuation(request)),
  runScheduleContinuation: (request: ScheduleContinuationRequest): Promise<WorkflowControlResult> =>
    call(() => DesktopAPI.RunScheduleContinuation(request)),
  previewWorkflowBuilderSource: (request: BuilderSourceReviewRequest): Promise<BuilderSourceReviewView> =>
    call(() => DesktopAPI.PreviewWorkflowBuilderSource(request)),
  generateWorkflowBuilderSource: (request: BuilderSourceGenerateRequest): Promise<BuilderSourceGenerateView> =>
    call(() => DesktopAPI.GenerateWorkflowBuilderSource(request)),
  previewWorkflowBuilderCandidate: (request: BuilderCandidatePreviewRequest): Promise<BuilderCandidateView> =>
    call(() => DesktopAPI.PreviewWorkflowBuilderCandidate(request)),
  saveWorkflowBuilderCandidate: (request: BuilderCandidateSaveRequest): Promise<BuilderReviewView> =>
    call(() => DesktopAPI.SaveWorkflowBuilderCandidate(request)),
  readWorkflowBuilderReview: (request: BuilderReviewLookup): Promise<BuilderReviewView> =>
    call(() => DesktopAPI.ReadWorkflowBuilderReview(request)),
  rehearseWorkflowBuilderTiming: (request: BuilderRehearsalRequest): Promise<BuilderRehearsalView> =>
    call(() => DesktopAPI.RehearseWorkflowBuilderTiming(request)),
  previewWorkflowBuilderTiming: (request: BuilderTimingReviewRequest): Promise<BuilderTimingReviewView> =>
    call(() => DesktopAPI.PreviewWorkflowBuilderTiming(request)),
  previewStudioBuilderData: (request: BuilderDataRunRequest): Promise<BuilderDataReview> =>
    call(() => DesktopAPI.PreviewStudioBuilderData(request)),
  runStudioBuilderData: (request: BuilderDataRunConfirmation): Promise<BuilderDataExecution> =>
    call(() => DesktopAPI.RunStudioBuilderData(request)),
  previewStudioBuilderDataSeries: (request: BuilderDataSeriesRunRequest): Promise<BuilderDataSeriesRunPreview> =>
    call(() => DesktopAPI.PreviewStudioBuilderDataSeries(request)),
  startStudioBuilderDataSeries: (request: BuilderDataSeriesRunConfirmation): Promise<BuilderDataSeriesControlView> =>
    call(() => DesktopAPI.StartStudioBuilderDataSeries(request)),
  observeStudioBuilderDataSeries: (request: BuilderDataSeriesRequest): Promise<BuilderDataSeriesControlView> =>
    call(() => DesktopAPI.ObserveStudioBuilderDataSeries(request)),
  cancelStudioBuilderDataSeries: (request: BuilderDataSeriesControlRequest): Promise<BuilderDataSeriesControlView> =>
    call(() => DesktopAPI.CancelStudioBuilderDataSeries(request)),
  previewStudioBuilderAgentSeries: (request: BuilderAgentSeriesRequest): Promise<BuilderAgentSeriesPreview> =>
    call(() => DesktopAPI.PreviewStudioBuilderAgentSeries(request)),
  startStudioBuilderAgentSeries: (request: BuilderAgentSeriesConfirmation): Promise<BuilderAgentSeriesStatus> =>
    call(() => DesktopAPI.StartStudioBuilderAgentSeries(request)),
  observeStudioBuilderAgentSeries: (workspace: string): Promise<BuilderAgentSeriesStatus> =>
    call(() => DesktopAPI.ObserveStudioBuilderAgentSeries({ workspace })),
  cancelStudioBuilderAgentSeries: (request: BuilderAgentSeriesControlRequest): Promise<BuilderAgentSeriesStatus> =>
    call(() => DesktopAPI.CancelStudioBuilderAgentSeries(request)),
  previewStudioBuilderAgent: (request: BuilderAgentRequest): Promise<BuilderAgentReview> =>
    call(() => DesktopAPI.PreviewStudioBuilderAgent(request)),
  startStudioBuilderAgent: (request: BuilderAgentConfirmation): Promise<StudioBuilderAgentResult> =>
    call(() => DesktopAPI.StartStudioBuilderAgent(request)),
  previewStudioBuilderModelData: (request: BuilderDataRunRequest): Promise<BuilderModelDataReview> =>
    call(() => DesktopAPI.PreviewStudioBuilderModelData(request)),
  previewStudioStructuredBuilderModelData: (request: BuilderDataRunRequest): Promise<BuilderModelDataReview> =>
    call(() => DesktopAPI.PreviewStudioStructuredBuilderModelData(request)),
  runStudioStructuredBuilderModelData: (request: BuilderModelDataConfirmation): Promise<BuilderModelDataExecution> =>
    call(() => DesktopAPI.RunStudioStructuredBuilderModelData(request)),
  runStudioBuilderModelData: (request: BuilderModelDataConfirmation): Promise<BuilderModelDataExecution> =>
    call(() => DesktopAPI.RunStudioBuilderModelData(request)),
  previewStudioBuilderModelAttempt: (request: BuilderModelAttemptPreviewRequest): Promise<BuilderModelAttemptReview> =>
    call(() => DesktopAPI.PreviewStudioBuilderModelAttempt(request)),
  runStudioBuilderModelAttempt: (request: BuilderModelAttemptConfirmation): Promise<BuilderModelDataExecution> =>
    call(() => DesktopAPI.RunStudioBuilderModelAttempt(request)),
  saveStudioBuilderModelArtifact: (request: SaveBuilderModelArtifactRequest): Promise<BuilderModelArtifactRef> =>
    call(() => DesktopAPI.SaveStudioBuilderModelArtifact(request)),
  readStudioBuilderModelArtifact: (request: ReadBuilderModelArtifactRequest): Promise<BuilderModelArtifact> =>
    call(() => DesktopAPI.ReadStudioBuilderModelArtifact(request)),
  previewStudioBuilderArtifactInput: (request: BuilderArtifactInputRequest): Promise<BuilderArtifactInputReview> =>
    call(() => DesktopAPI.PreviewStudioBuilderArtifactInput(request)),
  runStudioBuilderArtifactInput: (request: BuilderArtifactInputConfirmation): Promise<BuilderArtifactInputExecution> =>
    call(() => DesktopAPI.RunStudioBuilderArtifactInput(request)),
  previewStudioBuilderArtifactModelInput: (request: BuilderArtifactInputRequest): Promise<BuilderArtifactModelReview> =>
    call(() => DesktopAPI.PreviewStudioBuilderArtifactModelInput(request)),
  runStudioBuilderArtifactModelInput: (request: BuilderArtifactInputConfirmation): Promise<BuilderModelDataExecution> =>
    call(() => DesktopAPI.RunStudioBuilderArtifactModelInput(request)),
  readStudioBuilderModelAttempt: (request: BuilderModelAttemptRequest): Promise<BuilderModelAttemptResult> =>
    call(() => DesktopAPI.ReadStudioBuilderModelAttempt(request)),
  readBuilderDataSeriesStatus: (request: BuilderDataSeriesRequest): Promise<BuilderDataSeriesDesktopView> =>
    call(() => DesktopAPI.ReadBuilderDataSeriesStatus(request)),
  previewRecurringAutomation: (request: RecurringScheduleRequest): Promise<RecurringScheduleDesktopView> =>
    call(() => DesktopAPI.PreviewRecurringAutomation(request)),
  confirmRecurringAutomation: (request: RecurringScheduleRequest): Promise<RecurringScheduleDesktopView> =>
    call(() => DesktopAPI.ConfirmRecurringAutomation(request)),
  readRecurringAutomation: (request: RecurringScheduleLookup): Promise<RecurringScheduleDesktopView> =>
    call(() => DesktopAPI.ReadRecurringAutomation(request)),
  reviewRecurringAutomationStart: (request: RecurringScheduleLookup): Promise<RecurringStartReview> =>
    call(() => DesktopAPI.ReviewRecurringAutomationStart(request)),
  startRecurringAutomationForeground: (request: RecurringAutomationStartRequest): Promise<RecurringAutomationControlView> =>
    call(() => DesktopAPI.StartRecurringAutomationForeground(request)),
  observeRecurringAutomationForeground: (request: RecurringScheduleLookup): Promise<RecurringAutomationControlView> =>
    call(() => DesktopAPI.ObserveRecurringAutomationForeground(request)),
  cancelRecurringAutomationForeground: (request: RecurringAutomationStartRequest): Promise<RecurringAutomationControlView> =>
    call(() => DesktopAPI.CancelRecurringAutomationForeground(request)),
  readRecurringAutomationSlot: (request: RecurringSlotResultRequest): Promise<RecurringSlotResultView> =>
    call(() => DesktopAPI.ReadRecurringAutomationSlot(request)),
  revokeRecurringAutomation: (request: RecurringScheduleLookup): Promise<RecurringScheduleDesktopView> =>
    call(() => DesktopAPI.RevokeRecurringAutomation(request)),
  listScheduleRegistrations: (request: ScheduleCatalogRequest): Promise<ScheduleCatalogPage> =>
    call(() => DesktopAPI.ListScheduleRegistrations(request)),
  prepareReviewedTaskPlan: (request: ReviewedTaskPlanPrepareRequest): Promise<ReviewedTaskPlanPrepareReceipt> =>
    call(() => DesktopAPI.PrepareReviewedTaskPlan(request)),
  nativeInitialGoalHandoffAvailable: () => bridgeMode() === "wails",
  buildInitialGoalHandoff: (request: InitialGoalHandoffRequest): Promise<InitialGoalHandoffView> =>
    bridgeMode() === "wails" ? call(() => DesktopAPI.BuildInitialGoalHandoff(request))
      : Promise.reject(new Error("生成目标交接仅在原生 Studio 可用。")),
  inspectGoalHandoff: (request: GoalHandoffInspectionRequest): Promise<GoalHandoffInspection> =>
    call(() => DesktopAPI.InspectGoalHandoff(request)),
  nativeGoalRemainingCheckAvailable: () => bridgeMode() === "wails",
  checkGoalHandoffRemaining: (request: GoalHandoffInspectionRequest): Promise<GoalHandoffRemainingView> =>
    bridgeMode() === "wails" ? call(() => DesktopAPI.CheckGoalHandoffRemaining(request))
      : Promise.reject(new Error("后续计划锚点核对仅在原生 Studio 可用。")),
  nativeGoalDraftAvailable: () => bridgeMode() === "wails",
  previewGoalBatchDraft: (request: GoalBatchDraftRequest): Promise<GoalBatchDraftView> =>
    call(() => DesktopAPI.PreviewGoalBatchDraft(request)),
  readPreparedTaskBinding: (request: PreparedTaskBindingReviewRequest): Promise<PreparedTaskBindingReview> =>
    call(() => DesktopAPI.ReadPreparedTaskBinding(request)),
  readSavedTaskPlanReview: (request: SavedTaskPlanReviewRequest): Promise<SavedTaskPlanReviewView> =>
    call(() => DesktopAPI.ReadSavedTaskPlanReview(request)),
  saveReviewedTaskPlan: (request: ReviewedTaskPlanSaveRequest): Promise<ReviewedTaskPlanSaveReceipt> =>
    call(() => DesktopAPI.SaveReviewedTaskPlan(request)),
  previewPlannerCandidate: (request: TaskPlannerCandidateRequest): Promise<TaskPlannerCandidateView> =>
    call(() => DesktopAPI.PreviewPlannerCandidate(request)),
  previewTaskPlan: (request: TaskPlanRevisionPreviewRequest): Promise<TaskPlanPreviewView> =>
    call(() => DesktopAPI.PreviewTaskPlan(request)),
  taskCreationAvailable: () => bridgeMode() === "wails" || bridgeMode() === "http",
  createTask: (request: TaskCreateRequest): Promise<TaskCreateReceipt> =>
    bridgeMode() === "wails" || bridgeMode() === "http" ? call(() => DesktopAPI.CreateTask(request))
      : Promise.reject(new Error("当前连接不支持创建持久任务。")),
  listTasks: (request: TaskListRequest): Promise<TaskListPage> =>
    call(() => DesktopAPI.ListTasks(request)),
  getTask: (request: TaskContextReadRequest): Promise<TaskDetail> =>
    call(() => DesktopAPI.GetTask(request)),
  startPreparedTask: (request: PreparedTaskFirstStartRequest): Promise<TaskControlResult> =>
    call(() => DesktopAPI.StartPreparedTask(request)),
  nativeDecisionAcceptanceAvailable: () => bridgeMode() === "wails",
  decisionAcceptanceAvailable: (): Promise<boolean> =>
    bridgeMode() === "wails" ? call(() => DesktopAPI.DecisionAcceptanceAvailable()) : Promise.resolve(false),
  readDecisionAcceptance: (request: DecisionAcceptanceBundleRequest): Promise<DecisionAcceptanceView> =>
    bridgeMode() === "wails" ? call(() => DesktopAPI.ReadDecisionAcceptance(request))
      : Promise.reject(new Error("当前连接不支持团队专属验收。")),
  acceptDecisionAndComplete: (request: DecisionAcceptanceCommitRequest): Promise<DecisionAcceptanceView> =>
    bridgeMode() === "wails" ? call(() => DesktopAPI.AcceptDecisionAndComplete(request))
      : Promise.reject(new Error("当前连接不支持团队专属验收。")),
  nativeBoundedConsentAvailable: () => bridgeMode() === "wails",
  readNativeBoundedAcceptance: (request: NativeBoundedRunReadRequest): Promise<NativeBoundedAcceptanceView> =>
    bridgeMode() === "wails" ? call(() => DesktopAPI.ReadNativeBoundedAcceptance(request)) : Promise.reject(new Error("当前连接不支持本机限定验收。")),
  acceptNativeBoundedTask: (request: NativeBoundedAcceptanceRequest): Promise<NativeBoundedAcceptanceView> =>
    bridgeMode() === "wails" ? call(() => DesktopAPI.AcceptNativeBoundedTask(request)) : Promise.reject(new Error("当前连接不支持本机限定验收。")),
  readNativeBoundedRun: (request: NativeBoundedRunReadRequest): Promise<NativeBoundedRunView> =>
    bridgeMode() === "wails" ? call(() => DesktopAPI.ReadNativeBoundedRun(request)) : Promise.reject(new Error("当前连接不支持本机限定运行。")),
  startNativeBoundedRun: (request: NativeBoundedRunStartRequest): Promise<NativeBoundedRunAck> =>
    bridgeMode() === "wails" ? call(() => DesktopAPI.StartNativeBoundedRun(request)) : Promise.reject(new Error("当前连接不支持本机限定运行。")),
  stopNativeBoundedRun: (request: NativeBoundedRunReadRequest): Promise<NativeBoundedRunAck> =>
    bridgeMode() === "wails" ? call(() => DesktopAPI.StopNativeBoundedRun(request)) : Promise.reject(new Error("当前连接不支持本机限定运行。")),
  boundedConsentAvailable: (): Promise<boolean> =>
    bridgeMode() === "wails" ? call(() => DesktopAPI.NativeBoundedConsentAvailable()) : Promise.resolve(false),
  reviewNativeBoundedPreparation: (request: NativeBoundedPreparationRequest): Promise<NativeBoundedPreparationView> =>
    bridgeMode() === "wails" ? call(() => DesktopAPI.ReviewNativeBoundedPreparation(request)) : Promise.reject(new Error("当前连接不支持本机限定准备。")),
  prepareNativeBoundedTask: (request: NativeBoundedPreparationCommitRequest): Promise<NativeBoundedPreparationView> =>
    bridgeMode() === "wails" ? call(() => DesktopAPI.PrepareNativeBoundedTask(request)) : Promise.reject(new Error("当前连接不支持本机限定准备。")),
  readNativeBoundedPreparation: (request: NativeBoundedPreparationRequest): Promise<NativeBoundedPreparationView> =>
    bridgeMode() === "wails" ? call(() => DesktopAPI.ReadNativeBoundedPreparation(request)) : Promise.reject(new Error("当前连接不支持本机限定准备。")),
  readNativeBoundedConsent: (request: NativeBoundedConsentBundleRequest): Promise<BoundedConsentView> =>
    bridgeMode() === "wails" ? call(() => DesktopAPI.ReadNativeBoundedConsent(request)) : Promise.reject(new Error("当前连接不支持本机限定授权。")),
  prepareNativeBoundedConsent: (request: NativeBoundedConsentBundleRequest): Promise<BoundedConsentView> =>
    bridgeMode() === "wails" ? call(() => DesktopAPI.PrepareNativeBoundedConsent(request)) : Promise.reject(new Error("当前连接不支持本机限定授权。")),
  requestNativeBoundedConsent: (request: NativeBoundedConsentChoiceRequest): Promise<BoundedConsentView> =>
    bridgeMode() === "wails" ? call(() => DesktopAPI.RequestNativeBoundedConsent(request)) : Promise.reject(new Error("当前连接不支持本机限定授权。")),
  cancelNativeBoundedConsent: (request: NativeBoundedConsentChoiceRequest): Promise<BoundedConsentView> =>
    bridgeMode() === "wails" ? call(() => DesktopAPI.CancelNativeBoundedConsent(request)) : Promise.reject(new Error("当前连接不支持本机限定授权。")),
  revokeNativeBoundedConsent: (request: NativeBoundedConsentChoiceRequest): Promise<BoundedConsentView> =>
    bridgeMode() === "wails" ? call(() => DesktopAPI.RevokeNativeBoundedConsent(request)) : Promise.reject(new Error("当前连接不支持本机限定授权。")),
  nativeTaskRecurringReviewAvailable: () => bridgeMode() === "wails",
  readTaskRecurringReviewHint: (request: TaskRecurringReviewReadRequest): Promise<TaskRecurringReviewReadAck> =>
    bridgeMode() === "wails" ? call(() => DesktopAPI.ReadTaskRecurringReviewHint(request)) : Promise.resolve({}),
  controlTask: (request: TaskControlRequest): Promise<TaskControlResult> =>
    call(() => DesktopAPI.ControlTask(request)),
  taskTimeline: (request: TaskTimelineRequest): Promise<TaskTimelinePage> =>
    call(() => DesktopAPI.TaskTimeline(request)),
  taskContext: (request: TaskContextReadRequest): Promise<TaskContextResponse> =>
    call(() => DesktopAPI.TaskContext(request)),
  health: (): Promise<HealthResult> => call(() => DesktopAPI.Health()),
  observeWorkspace: (workspace: string): Promise<WorkspaceStatus> =>
    call(() => DesktopAPI.ObserveWorkspace(workspace)),
  pickDirectory: (title: string, defaultPath = ""): Promise<string> =>
    call(() => DesktopAPI.PickDirectory(title, defaultPath)),
  listRecentProjects: (includeArchived = false): Promise<RecentProject[]> =>
    call(() => DesktopAPI.ListRecentProjects(includeArchived)),
  rememberProject: (workspace: string): Promise<OKResult> =>
    call(() => DesktopAPI.RememberProject(workspace)),
  archiveProject: (workspace: string, archived: boolean): Promise<OKResult> =>
    call(() => DesktopAPI.ArchiveProject(workspace, archived)),
  listRuns: (request: WorkspaceRequest): Promise<RunHistoryView[]> =>
    call(() => DesktopAPI.ListRuns(request)),
  renameSession: (sessionId: string, title: string): Promise<OKResult> =>
    call(() => DesktopAPI.RenameSession(sessionId, title)),
  setSessionFlags: (sessionId: string, pinned: boolean, archived: boolean): Promise<OKResult> =>
    call(() => DesktopAPI.SetSessionFlags(sessionId, pinned, archived)),
  inspectRun: (request: InspectRequest): Promise<RunDetail> =>
    call(() => DesktopAPI.InspectRun(request)),
  inspectRuntimeHost: (request: RuntimeHostObservationRequest): Promise<RuntimeHostObservation> =>
    call(() => DesktopAPI.InspectRuntimeHost(request)),
  inspectContext: (request: InspectRequest): Promise<ContextInspection> =>
    call(() => DesktopAPI.InspectContext(request)),
  listContextPins: (request: ContextPinRequest): Promise<ContextPinRecord[]> =>
    call(() => DesktopAPI.ListContextPins(request)),
  addContextPin: (request: ContextPinRequest): Promise<ContextPinRecord> =>
    call(() => DesktopAPI.AddContextPin(request)),
  removeContextPin: (request: ContextPinRequest): Promise<OKResult> =>
    call(() => DesktopAPI.RemoveContextPin(request)),
  previewContextCompaction: (request: ContextCompactRequest): Promise<ContextCompactPreview> =>
    call(() => DesktopAPI.PreviewContextCompaction(request)),
  queueContextCompaction: (request: ContextCompactRequest): Promise<ContextCompactAck> =>
    call(() => DesktopAPI.QueueContextCompaction(request)),
  recallContext: (request: ContextRecallRequest): Promise<ContextRecallPage> =>
    call(() => DesktopAPI.RecallContext(request)),
  evidence: (request: InspectRequest): Promise<EvidenceView> =>
    call(() => DesktopAPI.Evidence(request)),
  startRun: (request: StartRunRequest): Promise<StartRunAck> =>
    call(() => DesktopAPI.StartRun(request)),
  resumeRun: (request: ResumeRequest): Promise<StartRunAck> =>
    call(() => DesktopAPI.ResumeRun(request)),
  abortRun: (request: AbortRequest): Promise<unknown> =>
    call(() => DesktopAPI.AbortRun(request)),
  resolveReconcile: (request: ResolveRequest): Promise<unknown> =>
    call(() => DesktopAPI.ResolveReconcile(request)),
  cancelRun: (request: CancelRequest): Promise<OKResult> =>
    call(() => DesktopAPI.CancelRun(request)),
  listQueue: (request: WorkspaceRequest): Promise<QueueItem[]> =>
    call(() => DesktopAPI.ListQueue({ workspace: request.workspace, state_dir: request.state_dir })),
  submitQueue: (request: QueueSubmitRequest): Promise<QueueItem> =>
    call(() => DesktopAPI.SubmitQueue(request)),
  confirmQueue: (request: QueueActionRequest): Promise<StartRunAck> =>
    call(() => DesktopAPI.ConfirmQueue(request)),
  cancelQueue: (request: QueueActionRequest): Promise<QueueItem> =>
    call(() => DesktopAPI.CancelQueue(request)),
  sessionTree: (request: WorkspaceRequest): Promise<SessionTreeView> =>
    call(() => DesktopAPI.SessionTree({ workspace: request.workspace, state_dir: request.state_dir })),
  doctor: (request: WorkspaceRequest): Promise<unknown> =>
    call(() => DesktopAPI.Doctor(request)),
  mcpStatus: (request: WorkspaceRequest): Promise<unknown> =>
    call(() => DesktopAPI.MCPStatus(request)),
  listSkills: (request: WorkspaceRequest): Promise<unknown> =>
    call(() => DesktopAPI.ListSkills(request)),
  listFileTree: (workspace: string): Promise<FileNode> =>
    call(() => DesktopAPI.ListFileTree(workspace)),
  previewFile: (workspace: string, relative: string): Promise<FilePreview> =>
    call(() => DesktopAPI.PreviewFile(workspace, relative)),
  listChanges: (workspace: string): Promise<ChangeSet> =>
    call(() => DesktopAPI.ListChanges(workspace)),
  diffFile: (workspace: string, relative: string, scope = "all"): Promise<string> =>
    call(() => DesktopAPI.DiffFile(workspace, relative, scope)),
  openPathInEditor: (workspace: string, relative: string): Promise<OKResult> =>
    call(() => DesktopAPI.OpenPathInEditor(workspace, relative)),
  listOpenLocations: (workspace: string): Promise<Array<{ id: string; label: string; available: boolean }>> =>
    call(() => DesktopAPI.ListOpenLocations(workspace)),
  openInLocation: (workspace: string, relative: string, target: string): Promise<OKResult> =>
    call(() => DesktopAPI.OpenInLocationWithTarget(workspace, relative, target)),
  submitSteering: (request: SteeringRequest): Promise<OKResult> =>
    call(() => DesktopAPI.SubmitSteering(request)),
  listHooks: (workspace: string): Promise<Array<{ id: string; event: string; enabled: boolean; actions: Array<{ kind: string; content?: string }> }>> =>
    call(() => DesktopAPI.ListHooks(workspace)),
  upsertHook: (rule: { id?: string; workspace: string; event?: string; enabled?: boolean; actions: Array<{ kind: string; content?: string }> }): Promise<OKResult> =>
    call(() => DesktopAPI.UpsertHook(rule)),
  disableHook: (id: string): Promise<OKResult> =>
    call(() => DesktopAPI.DisableHook(id)),
  listProjectInstructions: (workspace: string): Promise<{ documents: Array<{ source?: string; path: string; sha256?: string; bytes?: number; excerpt?: string }> }> =>
    call(() => DesktopAPI.ListProjectInstructions(workspace)),
  listWorkflows: (workspace: string): Promise<WorkflowDefinitionItem[]> =>
    call(() => DesktopAPI.ListWorkflows(workspace)),
  saveWorkflow: (def: { id?: string; workspace: string; name: string; revision?: number; steps: WorkflowStepSpec[] }): Promise<OKResult & { definition?: WorkflowDefinitionItem }> =>
    call(() => DesktopAPI.SaveWorkflow(def)),
  runWorkflow: (workspace: string, workflowID: string, dryRun: boolean): Promise<WorkflowRunAck> =>
    call(() => DesktopAPI.RunWorkflow(workspace, workflowID, dryRun)),
  startWorkflowInstance: (request: WorkflowStartRequest): Promise<WorkflowRunAck> =>
    call(() => DesktopAPI.StartWorkflowInstance(request)),
  listWorkflowInstances: (request: WorkspaceRequest): Promise<WorkflowInstanceView[]> =>
    call(() => DesktopAPI.ListWorkflowInstances(request)),
  controlWorkflow: (request: WorkflowControlRequest): Promise<WorkflowControlResult> =>
    call(() => DesktopAPI.ControlWorkflow(request)),
  listMemories: (request: WorkspaceRequest): Promise<Array<{ id: string; kind: string; run_id?: string; outcome: string; status: string; trusted_verification: boolean; created_at?: string }>> =>
    call(() => DesktopAPI.ListMemories(request)),
  listModelCatalog: (request: ModelCatalogRequest = {}): Promise<ModelCatalogView> =>
    call(async () => {
      const view = await DesktopAPI.ListModelCatalog(request);
      return {
        ...view,
        providers: view.providers ?? [],
        models: view.models ?? [],
      };
    }),
  listProviderPresets: (request: WorkspaceRequest): Promise<ProviderPresetView[]> =>
    call(async () => (await DesktopAPI.ListProviderPresets(request)) ?? []),
  useProviderPreset: (workspace: string, name: string): Promise<OKResult> =>
    call(() => DesktopAPI.UseProviderPreset(workspace, name)),
  saveProviderPreset: (request: SaveProviderPresetRequest): Promise<OKResult> =>
    call(() => DesktopAPI.SaveProviderPreset(request)),
  removeProviderPreset: (workspace: string, name: string): Promise<OKResult> =>
    call(() => DesktopAPI.RemoveProviderPreset(workspace, name)),
  runProviderSetup: (request: ProviderSetupRequest): Promise<ProviderSetupView> =>
    call(() => DesktopAPI.RunProviderSetup(request)),
  revokeMemory: (request: { workspace: string; candidate_id: string; reason: string }): Promise<unknown> =>
    call(() => DesktopAPI.RevokeMemory(request)),
  listCommands: (): Promise<Array<{ name: string; description: string; scope: string }>> =>
    call(() => DesktopAPI.ListCommands()),
  installSkill: (workspace: string, scope: string, source: string): Promise<{ name: string }> =>
    call(() => DesktopAPI.InstallSkill(workspace, scope, source)),
  setSkillEnabled: (workspace: string, scope: string, name: string, enabled: boolean): Promise<OKResult> =>
    call(() => DesktopAPI.SetSkillEnabled(workspace, scope, name, enabled)),
  removeSkill: (workspace: string, scope: string, name: string): Promise<OKResult> =>
    call(() => DesktopAPI.RemoveSkill(workspace, scope, name)),
  consolidateMemories: (request: WorkspaceRequest): Promise<number> =>
    call(() => DesktopAPI.ConsolidateMemories(request)),
  saveReviewNote: (note: { workspace: string; relative: string; line?: string; body: string }): Promise<OKResult> =>
    call(() => DesktopAPI.SaveReviewNote(note)),
  listReviewNotes: (workspace: string, relative: string): Promise<Array<{ id: string; relative: string; line?: string; body: string }>> =>
    call(() => DesktopAPI.ListReviewNotes(workspace, relative)),
  probeProvider: (request: WorkspaceRequest): Promise<ProviderProbeView> =>
    call(() => DesktopAPI.ProbeProvider(request)),
  confirmProviderAdmission: (request: ProviderAdmissionRequest): Promise<OKResult> =>
    call(() => DesktopAPI.ConfirmProviderAdmission(request)),
  writeProjectInstructions: (workspace: string, content: string): Promise<OKResult> =>
    call(() => DesktopAPI.WriteProjectInstructions(workspace, content)),
  inspectMemory: (workspace: string, candidateID: string): Promise<{ candidate: { id: string; run_id?: string; outcome: string; status: string }; audit?: string[] }> =>
    call(() => DesktopAPI.InspectMemory(workspace, candidateID)),
  onStream: (handler: (event: StreamEvent) => void): (() => void) => subscribeStream(handler),
};

export type DesktopClient = typeof desktop;
