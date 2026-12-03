// [INPUT]: 工作区、主 Run、旁路链尾和用户选中的原文片段。
// [OUTPUT]: Wails 旁路历史、独立运行控制和合并回执。
// [POS]: 持久事实经 App 读取。取消句柄只活在桌面进程中。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 旁路讨论的桌面桥接和进程内取消句柄。
// Author: fxbin
package desktop

import (
	"context"
	"encoding/json"
	"path/filepath"
	"sort"
	"sync"

	"github.com/fxbin/cairn/internal/app"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
)

// SideDiscussionRequest 将动作限制在指定工作区、主 Run 和旁路链。
type SideDiscussionRequest struct {
	Workspace       string   `json:"workspace"`
	StateDir        string   `json:"state_dir,omitempty"`
	SideSessionID   string   `json:"side_session_id,omitempty"`
	SideRunID       string   `json:"side_run_id,omitempty"`
	TargetRunID     string   `json:"target_run_id,omitempty"`
	SourceEventHash string   `json:"source_event_hash,omitempty"`
	Excerpts        []string `json:"excerpts,omitempty"`
	Question        string   `json:"question,omitempty"`
	Action          string   `json:"action,omitempty"`
	JobID           string   `json:"job_id,omitempty"`
	MergeID         string   `json:"merge_id,omitempty"`
}

// SideDiscussionJob 显示当前 Studio 进程跟踪的旁路操作。Run 状态从历史读取。
type SideDiscussionJob struct {
	ID            string `json:"id"`
	Status        string `json:"status"`
	Action        string `json:"action"`
	SideSessionID string `json:"side_session_id,omitempty"`
	SideRunID     string `json:"side_run_id,omitempty"`
	Error         string `json:"error,omitempty"`
}

// SideDiscussionRun 展示指定旁路 Run 的持久信息和已脱敏回复。
type SideDiscussionRun struct {
	History  RunHistoryView `json:"history"`
	Response string         `json:"response,omitempty"`
}

// SideDiscussionMergePreview 返回用户选段时使用的原文与精确来源。
type SideDiscussionMergePreview struct {
	SourceEventHash string `json:"source_event_hash"`
	SourceRunID     string `json:"source_run_id"`
	TargetRunID     string `json:"target_run_id"`
	Response        string `json:"response"`
}

// SideDiscussionMergeStatus 是桌面显示的合并接收或消费状态。
type SideDiscussionMergeStatus struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	Reason string `json:"reason,omitempty"`
}

// sideDiscussionKey 将取消句柄与规范工作区和状态根绑定。
type sideDiscussionKey struct {
	workspace string
	stateDir  string
}

// sideDiscussionJob 保存一个桌面操作的视图与独立取消句柄。
type sideDiscussionJob struct {
	view   SideDiscussionJob
	cancel context.CancelFunc
}

// sideDiscussionJobs 在应用生命周期内保留每工作区最后一个动作。
type sideDiscussionJobs struct {
	mu    sync.Mutex
	byKey map[sideDiscussionKey]sideDiscussionJob
}

// key 解析工作区与状态根，确保前端切换视图时不能更换动作的身份。
func (request SideDiscussionRequest) key() (sideDiscussionKey, error) {
	workspace, err := absWorkspace(request.Workspace)
	if err != nil {
		return sideDiscussionKey{}, err
	}
	workspace, err = filepath.EvalSymlinks(workspace)
	if err != nil {
		return sideDiscussionKey{}, err
	}
	stateDir, err := filepath.Abs(resolveStateDir(request.StateDir))
	if err != nil {
		return sideDiscussionKey{}, err
	}
	return sideDiscussionKey{workspace: workspace, stateDir: stateDir}, nil
}

// scope 在规范位置装载当前 Provider 配置。App 校验既有 Run 的冻结身份。
func (key sideDiscussionKey) scope() (app.SideSessionScope, error) {
	configuration, err := loadConfiguration(key.workspace, key.stateDir)
	if err != nil {
		return app.SideSessionScope{}, err
	}
	return app.SideSessionScope{Workspace: key.workspace, StateDir: key.stateDir, Config: configuration}, nil
}

// ListSideDiscussions 按工作区读取已持久化旁路目录。
func (service *Service) ListSideDiscussions(ctx context.Context, request SideDiscussionRequest) ([]string, error) {
	key, err := request.key()
	if err != nil {
		return nil, err
	}
	scope, err := key.scope()
	if err != nil {
		return nil, err
	}
	ids, err := service.api.service.ListSideSessions(ctx, scope)
	sort.Sort(sort.Reverse(sort.StringSlice(ids)))
	return ids, err
}

// SideDiscussionHistory 按旁路身份读取 Run 链，按创建时间倒序展示。
func (service *Service) SideDiscussionHistory(ctx context.Context, request SideDiscussionRequest) ([]RunHistoryView, error) {
	key, err := request.key()
	if err != nil {
		return nil, err
	}
	scope, err := key.scope()
	if err != nil {
		return nil, err
	}
	runs, err := service.api.service.SideSessionHistory(ctx, scope, request.SideSessionID)
	if err != nil {
		return nil, err
	}
	sort.SliceStable(runs, func(i, j int) bool { return runs[i].CreatedAt.After(runs[j].CreatedAt) })
	result := make([]RunHistoryView, 0, len(runs))
	for _, run := range runs {
		result = append(result, runHistoryViewFrom(run))
	}
	return result, nil
}

// InspectSideDiscussion 只读取指定旁路 Run 的最终回复和终态。
func (service *Service) InspectSideDiscussion(ctx context.Context, request SideDiscussionRequest) (SideDiscussionRun, error) {
	key, err := request.key()
	if err != nil {
		return SideDiscussionRun{}, err
	}
	scope, err := key.scope()
	if err != nil {
		return SideDiscussionRun{}, err
	}
	runID := domain.RunID(request.SideRunID)
	inspected, err := service.api.service.InspectSideSession(ctx, scope, request.SideSessionID, runID)
	if err != nil {
		return SideDiscussionRun{}, err
	}
	result := SideDiscussionRun{History: runHistoryViewFrom(app.RunHistoryItem{
		ID: runID, SessionID: inspected.Projection.SessionID, Task: inspected.Projection.Task,
		State: inspected.Projection.State, Phase: inspected.Projection.Phase(),
	})}
	for _, event := range inspected.Events {
		if event.Type != domain.EventRunCompleted {
			continue
		}
		var completed struct {
			Response string `json:"final_response"`
		}
		if err := json.Unmarshal(event.Payload, &completed); err != nil {
			return SideDiscussionRun{}, err
		}
		result.Response = completed.Response
	}
	return result, nil
}

// StartSideDiscussion 启动、续问、恢复或中止旁路 Run，返回即时取消身份。
func (service *Service) StartSideDiscussion(_ context.Context, request SideDiscussionRequest) (SideDiscussionJob, error) {
	key, err := request.key()
	if err != nil {
		return SideDiscussionJob{}, err
	}
	scope, err := key.scope()
	if err != nil {
		return SideDiscussionJob{}, err
	}
	controller := service.api.controller
	ctx, cancel, err := controller.runContext()
	if err != nil {
		return SideDiscussionJob{}, err
	}
	jobs := &service.sideDiscussions
	jobs.mu.Lock()
	defer jobs.mu.Unlock()
	if jobs.byKey[key].cancel != nil {
		cancel()
		return SideDiscussionJob{}, errInvalid("a side discussion is already active in this workspace")
	}
	if jobs.byKey == nil {
		jobs.byKey = make(map[sideDiscussionKey]sideDiscussionJob)
	}
	view := SideDiscussionJob{ID: domain.NewID("sidejob"), Status: "running", Action: request.Action}
	if request.Action == "resume" || request.Action == "abort" {
		view.SideSessionID, view.SideRunID = request.SideSessionID, request.SideRunID
	}
	jobs.byKey[key] = sideDiscussionJob{view: view, cancel: cancel}
	if err := controller.launch(func() {
		defer cancel()
		result, runErr := service.executeSideDiscussion(ctx, scope, request, func(event domain.Event) {
			jobs.noteCreated(key, view.ID, event)
		})
		jobs.mu.Lock()
		defer jobs.mu.Unlock()
		current := jobs.byKey[key].view
		if result.SessionID != "" {
			current.SideSessionID = result.SessionID
		}
		if result.Run.ID != "" {
			current.SideRunID = string(result.Run.ID)
		}
		current.Status = "finished"
		if runErr != nil && ctx.Err() == nil {
			current.Status = "failed"
			current.Error = string(contract.Redact([]byte(runErr.Error())))
		}
		jobs.byKey[key] = sideDiscussionJob{view: current}
	}); err != nil {
		delete(jobs.byKey, key)
		cancel()
		return SideDiscussionJob{}, err
	}
	return view, nil
}

// noteCreated 以已提交的创建事件保存新 Run 身份。启动中断仍能重新定位它。
func (jobs *sideDiscussionJobs) noteCreated(key sideDiscussionKey, jobID string, event domain.Event) {
	if event.Type != domain.EventRunCreated {
		return
	}
	var created domain.RunCreatedPayload
	if json.Unmarshal(event.Payload, &created) != nil || created.SessionID == "" {
		return
	}
	jobs.mu.Lock()
	defer jobs.mu.Unlock()
	job := jobs.byKey[key]
	if job.view.ID == jobID {
		job.view.SideSessionID, job.view.SideRunID = created.SessionID, string(event.RunID)
		jobs.byKey[key] = job
	}
}

// executeSideDiscussion 按冻结请求将动作交给 App 的旁路入口。
func (service *Service) executeSideDiscussion(ctx context.Context, scope app.SideSessionScope, request SideDiscussionRequest, onEvent app.EventSink) (app.SideSessionResult, error) {
	appService := service.api.service
	runID := domain.RunID(request.SideRunID)
	switch request.Action {
	case "start":
		return appService.StartSideSession(ctx, app.ContextSnapshotOptions{
			Workspace: scope.Workspace, StateDir: scope.StateDir, Config: scope.Config, RunID: domain.RunID(request.TargetRunID),
		}, request.Question, onEvent)
	case "continue":
		return appService.ContinueSideSession(ctx, scope, request.SideSessionID, runID, request.Question, onEvent)
	case "resume":
		return appService.ResumeSideSession(ctx, scope, request.SideSessionID, runID, nil)
	case "abort":
		return appService.AbortSideSession(ctx, scope, request.SideSessionID, runID, "Studio 用户结束旁路运行")
	default:
		return app.SideSessionResult{}, errInvalid("unsupported side discussion action")
	}
}

// SideDiscussionJobStatus 查询此工作区最后一次动作的进程内状态。
func (service *Service) SideDiscussionJobStatus(_ context.Context, request SideDiscussionRequest) (SideDiscussionJob, error) {
	key, err := request.key()
	if err != nil {
		return SideDiscussionJob{}, err
	}
	jobs := &service.sideDiscussions
	jobs.mu.Lock()
	defer jobs.mu.Unlock()
	return jobs.byKey[key].view, nil
}

// CancelSideDiscussion 只取消同工作区的精确旁路动作。
func (service *Service) CancelSideDiscussion(_ context.Context, request SideDiscussionRequest) (SideDiscussionJob, error) {
	key, err := request.key()
	if err != nil {
		return SideDiscussionJob{}, err
	}
	jobs := &service.sideDiscussions
	jobs.mu.Lock()
	defer jobs.mu.Unlock()
	job := jobs.byKey[key]
	if job.view.ID != request.JobID || job.cancel == nil {
		return SideDiscussionJob{}, errInvalid("side discussion is no longer active")
	}
	job.view.Status = "cancelling"
	jobs.byKey[key] = job
	job.cancel()
	return job.view, nil
}

// mergeOptions 保存确认时的来源哈希、选段和主 Run 身份。
func (request SideDiscussionRequest) mergeOptions() (app.ContextMergeOptions, error) {
	key, err := request.key()
	if err != nil {
		return app.ContextMergeOptions{}, err
	}
	scope, err := key.scope()
	if err != nil {
		return app.ContextMergeOptions{}, err
	}
	return app.ContextMergeOptions{
		Scope: scope, SideSessionID: request.SideSessionID, SideRunID: domain.RunID(request.SideRunID),
		TargetRunID: domain.RunID(request.TargetRunID), SourceEventHash: request.SourceEventHash, Excerpts: request.Excerpts,
	}, nil
}

// PreviewSideDiscussionMerge 读取同一主会话允许合并的回复。
func (service *Service) PreviewSideDiscussionMerge(ctx context.Context, request SideDiscussionRequest) (SideDiscussionMergePreview, error) {
	options, err := request.mergeOptions()
	if err != nil {
		return SideDiscussionMergePreview{}, err
	}
	view, err := service.api.service.PreviewContextMerge(ctx, options)
	return SideDiscussionMergePreview{
		SourceEventHash: view.SourceEventHash, SourceRunID: string(view.SourceRunID),
		TargetRunID: string(view.TargetRunID), Response: view.Response,
	}, err
}

// MergeSideDiscussion 在用户确认后提交选段，由 App 原子校验来源和目标。
func (service *Service) MergeSideDiscussion(ctx context.Context, request SideDiscussionRequest) (SideDiscussionMergeStatus, error) {
	options, err := request.mergeOptions()
	if err != nil {
		return SideDiscussionMergeStatus{}, err
	}
	receipt, err := service.api.service.MergeContext(ctx, options)
	return SideDiscussionMergeStatus{ID: receipt.ID, Status: receipt.Status, Reason: receipt.Reason}, err
}

// SideDiscussionMergeReceipt 查询已提交合并在指定主 Run 上的持久状态。
func (service *Service) SideDiscussionMergeReceipt(ctx context.Context, request SideDiscussionRequest) (SideDiscussionMergeStatus, error) {
	options, err := request.mergeOptions()
	if err != nil {
		return SideDiscussionMergeStatus{}, err
	}
	receipt, err := service.api.service.ContextMergeStatus(ctx, options.Scope, options.TargetRunID, request.MergeID)
	return SideDiscussionMergeStatus{ID: receipt.ID, Status: receipt.Status, Reason: receipt.Reason}, err
}
