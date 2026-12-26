// [INPUT]: 宿主控制用例提供本机身份核验。原普通 Goal 已验收交接、独立冻结 B 子任务与新限额、显式审阅选择。
// [OUTPUT]: 一次严格限定的准备及首启尝试、不可覆盖领取回执和原任务冷读。
// [POS]: 不移交原审批或记忆，不自动审批、恢复、重试、验收或派发其它任务。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	hostctrl "github.com/fxbin/cairn/internal/app/internal/host"
	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/capabilities/task"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

const (
	goalContinuationVersion      = 1
	goalContinuationTTL          = 15 * time.Minute
	goalContinuationReceiptLimit = 8192
)

// GoalContinuationReviewV1 固定原验收及独立下一项条件，不是执行凭证。预算是逻辑请求数而非物理传输次数。
type GoalContinuationReviewV1 struct {
	Version           int                            `json:"version"`
	ScopeDigest       string                         `json:"scope_digest"`
	Accepted          GoalHandoff                    `json:"accepted"`
	Next              GoalHandoff                    `json:"next"`
	Predecessor       GoalDraftSource                `json:"predecessor"`
	PredecessorDigest string                         `json:"predecessor_digest"`
	GoalDigest        string                         `json:"goal_digest"`
	Admission         ReviewedTaskExecutionAdmission `json:"admission"`
	Digest            string                         `json:"digest"`
}

// GoalContinuationDecisionV1 由显式操作者选择原审阅及新开始时限，不代表下游工具或验收授权。
type GoalContinuationDecisionV1 struct {
	ReviewDigest string    `json:"review_digest"`
	AcceptedAt   time.Time `json:"accepted_at"`
	Reason       string    `json:"reason"`
}

// GoalContinuationObservationV1 只展示已消费首启尝试及原任务当前事实；不推断某次调用已执行或安全可重试。
type GoalContinuationObservationV1 struct {
	AttemptRecorded bool     `json:"attempt_recorded"`
	ReviewDigest    string   `json:"review_digest"`
	Current         TaskView `json:"current"`
}

// goalContinuationReceiptV1 不可变单次意图；不根据后续状态覆写或补造结果。
type goalContinuationReceiptV1 struct {
	Version  int                        `json:"version"`
	Decision GoalContinuationDecisionV1 `json:"decision"`
}

// goalContinuationReviewDigestV1 绑定完整规范审阅而非调用者声明的摘要。
func goalContinuationReviewDigestV1(review GoalContinuationReviewV1) (string, error) {
	review.Digest = ""
	return canonicaljson.Fingerprint("cairn.goal-continuation.review.v1", review)
}

// goalContinuationScopeV1 只接明确规范、彼此独立的实际本机目录。
func goalContinuationScopeV1(input TaskScope) (TaskScope, RuntimeHostControlScope, string, error) {
	control, err := ResolveRuntimeHostControlScope(input.Workspace, input.StateDir)
	if err != nil {
		return TaskScope{}, RuntimeHostControlScope{}, "", err
	}
	if input.Workspace != control.Workspace || input.StateDir != control.StateDir {
		return TaskScope{}, RuntimeHostControlScope{}, "", ErrTaskConflict
	}
	input, _, err = input.resolve()
	if err != nil || input.Workspace != control.Workspace || input.StateDir != control.StateDir {
		return TaskScope{}, RuntimeHostControlScope{}, "", errors.Join(ErrTaskConflict, err)
	}
	digest, err := goalContinuationPhysicalScopeV1(control)
	return input, control, digest, err
}

// goalContinuationPriorV1 重验普通原交接唯一验收项和 Goal 行；禁止专属工作流及未验收前缀。
func (service Service) goalContinuationPriorV1(ctx context.Context, scope TaskScope, raw []byte) (GoalHandoff, GoalDraftSource, string, string, error) {
	scan, err := service.scanGoalHandoff(ctx, scope, raw)
	if err != nil {
		return GoalHandoff{}, GoalDraftSource{}, "", "", err
	}
	p := scan.preview
	if p.Status != goalNextListAccepted || p.AcceptedPrefix != 1 || p.Total != 1 || scan.predecessor == nil || scan.predecessor.Completion == nil {
		return GoalHandoff{}, GoalDraftSource{}, "", "", ErrTaskConflict
	}
	old := scan.predecessor
	b := old.WorkflowBinding
	if old.Task.WorkerDecisionThroughReviewAcceptance != nil || b == nil || b.PlanMode != "" || !b.Attached || b.GoalSequenceDigest != p.SequenceDigest || b.RecurringSeriesID != "" {
		return GoalHandoff{}, GoalDraftSource{}, "", "", ErrTaskConflict
	}
	goal, err := service.GetTask(ctx, scope, p.GoalTaskID)
	if err != nil {
		return GoalHandoff{}, GoalDraftSource{}, "", "", err
	}
	if goal.Revision != p.GoalRevision || goal.State != task.Active || goal.WorkflowBinding != nil || goal.Completion != nil || len(goal.Assignments) != 0 {
		return GoalHandoff{}, GoalDraftSource{}, "", "", ErrTaskConflict
	}
	contract, structured, err := goal.Definition.Contract()
	if err != nil || !structured || len(contract.Criteria) < 2 {
		return GoalHandoff{}, GoalDraftSource{}, "", "", errors.Join(ErrTaskConflict, err)
	}
	oldDigest, err := canonicaljson.Fingerprint("cairn.goal-continuation.predecessor.v1", old.Task)
	if err != nil {
		return GoalHandoff{}, GoalDraftSource{}, "", "", err
	}
	goalDigest, err := canonicaljson.Fingerprint("cairn.goal-continuation.goal.v1", goal.Task)
	if err != nil {
		return GoalHandoff{}, GoalDraftSource{}, "", "", err
	}
	packed, err := packGoalHandoff(scan)
	return packed, GoalDraftSource{TaskID: old.ID, RunID: old.Completion.RunID, Sequence: old.Completion.Sequence, EventHash: old.Completion.EventHash}, oldDigest, goalDigest, err
}

// ReviewGoalContinuationV1 只选原草案的首个必需未覆盖项，用明确准备好的独立子任务及当前配置重验，不写任何事实。
func (service Service) ReviewGoalContinuationV1(ctx context.Context, input TaskScope, accepted []byte, next GoalSequenceItem, maxRequests uint64) (GoalContinuationReviewV1, error) {
	scope, _, scopeDigest, err := goalContinuationScopeV1(input)
	if err != nil {
		return GoalContinuationReviewV1{}, err
	}
	// 旧配置即使允许自动执行也不能被本续批入口用来跳过原独立工具权限。
	if maxRequests == 0 || next.CriterionID != "" || scope.Config.Policy.Write != "ask" || scope.Config.Policy.Exec != "ask" || scope.Config.Context.TaskHandoff != nil {
		return GoalContinuationReviewV1{}, ErrTaskConflict
	}
	prev, source, oldDigest, goalDigest, err := service.goalContinuationPriorV1(ctx, scope, accepted)
	if err != nil {
		return GoalContinuationReviewV1{}, err
	}
	oldRaw, err := canonicaljson.Marshal(prev)
	if err != nil {
		return GoalContinuationReviewV1{}, err
	}
	draft, err := service.DraftGoalNextBatch(ctx, scope, oldRaw, 1, maxRequests)
	if err != nil {
		return GoalContinuationReviewV1{}, err
	}
	if draft.Status != "drafted" || len(draft.Items) != 1 || len(draft.Items[0].MissingChecks) != 0 || draft.LastAccepted != source {
		return GoalContinuationReviewV1{}, ErrTaskConflict
	}
	extended, err := service.ExtendMatchingGoalPlans(ctx, scope, oldRaw, []GoalSequenceItem{next})
	if err != nil {
		return GoalContinuationReviewV1{}, err
	}
	p := extended.Checkpoint
	if p.AcceptedPrefix != 1 || p.Total != 2 || p.Status != goalNextReview || p.TaskID != next.TaskID || p.CriterionID != draft.Items[0].Criterion.ID {
		return GoalContinuationReviewV1{}, ErrTaskConflict
	}
	newRaw, err := canonicaljson.Marshal(extended)
	if err != nil {
		return GoalContinuationReviewV1{}, err
	}
	gate, err := service.ReviewGoalNextAdmission(ctx, scope, newRaw)
	if err != nil {
		return GoalContinuationReviewV1{}, err
	}
	if gate.Preview != p || gate.Admission.MaxModelRequests != maxRequests || gate.Admission.ConfigFingerprint != scope.Config.Fingerprint() {
		return GoalContinuationReviewV1{}, ErrTaskConflict
	}
	r := GoalContinuationReviewV1{Version: goalContinuationVersion, ScopeDigest: scopeDigest, Accepted: prev, Next: extended, Predecessor: source, PredecessorDigest: oldDigest, GoalDigest: goalDigest, Admission: gate.Admission}
	r.Digest, err = goalContinuationReviewDigestV1(r)
	return r, err
}

// checkGoalContinuationPriorV1 冷读验证原证据仍为同一来源，并绑定本机目录和配置。
func (service Service) checkGoalContinuationPriorV1(ctx context.Context, scope TaskScope, review GoalContinuationReviewV1) error {
	digest, err := goalContinuationReviewDigestV1(review)
	if err != nil || review.Version != goalContinuationVersion || digest != review.Digest || !validResidentDigest(review.Digest) || review.Admission.ConfigFingerprint != scope.Config.Fingerprint() {
		return errors.Join(ErrTaskConflict, err)
	}
	raw, err := canonicaljson.Marshal(review.Accepted)
	if err != nil {
		return err
	}
	_, source, old, goal, err := service.goalContinuationPriorV1(ctx, scope, raw)
	if err != nil || source != review.Predecessor || old != review.PredecessorDigest || goal != review.GoalDigest {
		return errors.Join(ErrTaskConflict, err)
	}
	return nil
}

// goalContinuationClaimNameV1 领取槽只依赖物理状态根内的工作区、Goal 修订和标准；更换候选、配置或理由不会重置槽。
func goalContinuationClaimNameV1(review GoalContinuationReviewV1) string {
	p := review.Next.Checkpoint
	raw, _ := canonicaljson.Marshal(struct {
		Goal      TaskID
		Revision  uint64
		Criterion string
	}{p.GoalTaskID, p.GoalRevision, p.CriterionID})
	return fmt.Sprintf("goal-continuation-%s.v1", residentDigest(raw)[7:])
}

// goalContinuationDecisionBytesV1 检查原决定形状，规范回执不含任何授权凭据。
func goalContinuationDecisionBytesV1(review GoalContinuationReviewV1, choice GoalContinuationDecisionV1) ([]byte, error) {
	if choice.ReviewDigest != review.Digest || choice.AcceptedAt.IsZero() || choice.AcceptedAt.Location() != time.UTC || !taskPlannerTextAllowed(choice.Reason) {
		return nil, ErrTaskConflict
	}
	body, err := canonicaljson.Marshal(goalContinuationReceiptV1{goalContinuationVersion, choice})
	if err != nil || len(body) > goalContinuationReceiptLimit {
		return nil, errors.Join(ErrTaskConflict, err)
	}
	return body, nil
}

// goalContinuationGuardV1 在本次调用内持有原目录对象和确切领取身份；不存储可复用的执行权限。
type goalContinuationGuardV1 struct {
	control             RuntimeHostControlScope
	workspace, state    *os.File
	baseInfo, claimInfo os.FileInfo
	review              GoalContinuationReviewV1
	decision            GoalContinuationDecisionV1
	body                []byte
}

// freshGoalContinuationV1 只按原明确决定的有限时段准入首次派发。
func freshGoalContinuationV1(choice GoalContinuationDecisionV1) bool {
	now := time.Now().UTC()
	return !now.Before(choice.AcceptedAt) && now.Before(choice.AcceptedAt.Add(goalContinuationTTL))
}

// pinGoalContinuationGuardV1 持原目录描述符，拒绝在此阶段已经被替换的范围。
func pinGoalContinuationGuardV1(control RuntimeHostControlScope, review GoalContinuationReviewV1, choice GoalContinuationDecisionV1, body []byte) (*goalContinuationGuardV1, error) {
	w, err := os.Open(control.Workspace)
	if err != nil {
		return nil, err
	}
	state, err := os.Open(control.StateDir)
	if err != nil {
		_ = w.Close()
		return nil, err
	}
	if !control.ResidentHostOriginalDirectories(w, state) {
		_ = w.Close()
		_ = state.Close()
		return nil, ErrTaskConflict
	}
	return &goalContinuationGuardV1{control: control, workspace: w, state: state, review: review, decision: choice, body: body}, nil
}

// close 只释放本次持有的原目录，不移除领取或候选状态。
func (g *goalContinuationGuardV1) close() error {
	return errors.Join(g.workspace.Close(), g.state.Close())
}

// pinClaim 在独占领取并同步后记录同一普通回执及其目录身份。
func (g *goalContinuationGuardV1) pinClaim(base *os.Root) error {
	b, err := base.Stat(".")
	if err != nil {
		return err
	}
	c, err := base.Lstat(goalContinuationClaimNameV1(g.review))
	if err != nil || !c.Mode().IsRegular() || c.Mode().Perm() != 0600 {
		return errors.Join(ErrTaskConflict, err)
	}
	g.baseInfo, g.claimInfo = b, c
	return nil
}

// verify 在既有 Prepare、Attach、实例及实际首个 Run 绑定锁内检查原范围、领取、决定和验收证据。
// 不增加跨模型持锁，也不宣称能防同一账户在任意指令之间恶意重命名路径。
func (g *goalContinuationGuardV1) verify(ctx context.Context, service Service, scope TaskScope) error {
	if g == nil {
		return nil
	}
	if err := rejectResidentMiniMaxControlV1(scope.StateDir); err != nil {
		return err
	}
	if ctx.Err() != nil || !freshGoalContinuationV1(g.decision) || scope.Workspace != g.control.Workspace || scope.StateDir != g.control.StateDir ||
		!g.control.ResidentHostOriginalDirectories(g.workspace, g.state) || g.baseInfo == nil || g.claimInfo == nil {
		return errors.Join(ErrTaskConflict, ctx.Err())
	}
	base, err := g.control.OpenRuntimeHostControlBase(false)
	if err != nil {
		return err
	}
	defer base.Close()
	bi, err := base.Stat(".")
	if err != nil || !os.SameFile(g.baseInfo, bi) {
		return errors.Join(ErrTaskConflict, err)
	}
	name := goalContinuationClaimNameV1(g.review)
	ci, err := base.Lstat(name)
	if err != nil || !os.SameFile(g.claimInfo, ci) {
		return errors.Join(ErrTaskConflict, err)
	}
	got, err := hostctrl.ReadReceipt(base, name, goalContinuationReceiptLimit)
	if err != nil || !bytes.Equal(got, g.body) {
		return errors.Join(ErrTaskConflict, err)
	}
	if err := service.checkGoalContinuationPriorV1(ctx, scope, g.review); err != nil {
		return err
	}
	currentBase, err := g.control.OpenRuntimeHostControlBase(false)
	if err != nil {
		return err
	}
	defer currentBase.Close()
	bi, err = currentBase.Stat(".")
	if err != nil || !os.SameFile(g.baseInfo, bi) {
		return errors.Join(ErrTaskConflict, err)
	}
	ci, err = currentBase.Lstat(name)
	if err != nil || !os.SameFile(g.claimInfo, ci) || !g.control.ResidentHostOriginalDirectories(g.workspace, g.state) || !freshGoalContinuationV1(g.decision) {
		return errors.Join(ErrTaskConflict, err)
	}
	return nil
}

// verifySelection 将各内部入口参数限定为原领取的同一候选与交接，不允许借用 guard 执行另外计划。
func (g *goalContinuationGuardV1) verifySelection(id TaskID, handoff []byte, digest string) error {
	if g == nil {
		return nil
	}
	p := g.review.Next.Checkpoint
	want, err := canonicaljson.Marshal(g.review.Next)
	if err != nil || id != p.TaskID || digest != p.SequenceDigest || !bytes.Equal(want, handoff) {
		return errors.Join(ErrTaskConflict, err)
	}
	return nil
}

// verifyAttached 在实例锁及实际 Run 绑定锁内限制原 B 的确切挂接修订、计划和未首派发链头。
func (g *goalContinuationGuardV1) verifyAttached(ctx context.Context, service Service, scope TaskScope, id workflow.ID) error {
	if g == nil {
		return nil
	}
	if err := g.verify(ctx, service, scope); err != nil {
		return err
	}
	p := g.review.Next.Checkpoint
	anchor := g.review.Admission.Anchor
	current, err := service.GetTask(ctx, scope, p.TaskID)
	if err != nil {
		return err
	}
	b, w := current.WorkflowBinding, current.Workflow
	if current.State != task.Active || current.Revision != anchor.TaskRevision+2 || len(current.Assignments) != 0 || b == nil || w == nil ||
		!b.Attached || b.WorkflowID != string(id) || w.WorkflowID != string(id) || b.GoalSequenceDigest != p.SequenceDigest ||
		b.PlanMode != "" || b.RecurringSeriesID != "" || b.AuthorizedRevision != anchor.TaskRevision || b.DefinitionRevision != anchor.DefinitionRevision ||
		b.ReviewedPlanDigest != anchor.Digest || b.ConfigFingerprint != g.review.Admission.ConfigFingerprint ||
		w.Sequence != firstDispatchSequence || w.Finished || w.Paused || w.ResumeIndex != 0 || w.Phase != "ready" {
		return ErrTaskConflict
	}
	return g.verify(ctx, service, scope)
}

// StartReviewedGoalContinuationV1 在首次领取前核对原审阅，之后仅逐次调用既有普通目标准备及首启；任一步不确定都不补跑。
func (service Service) StartReviewedGoalContinuationV1(ctx context.Context, input TaskScope, review GoalContinuationReviewV1, choice GoalContinuationDecisionV1, onEvent EventSink) (TaskView, error) {
	scope, control, scopeDigest, err := goalContinuationScopeV1(input)
	if err != nil || scopeDigest != review.ScopeDigest {
		return TaskView{}, errors.Join(ErrTaskConflict, err)
	}
	if err := rejectResidentMiniMaxControlV1(scope.StateDir); err != nil {
		return TaskView{}, err
	}
	body, err := goalContinuationDecisionBytesV1(review, choice)
	if err != nil {
		return TaskView{}, err
	}
	if !freshGoalContinuationV1(choice) || review.Next.Checkpoint.TaskID == "" {
		return TaskView{}, ErrTaskConflict
	}
	guard, err := pinGoalContinuationGuardV1(control, review, choice, body)
	if err != nil {
		return TaskView{}, err
	}
	defer guard.close()
	oldRaw, err := canonicaljson.Marshal(review.Accepted)
	if err != nil {
		return TaskView{}, err
	}
	nextRaw, err := canonicaljson.Marshal(review.Next)
	if err != nil {
		return TaskView{}, err
	}
	p := review.Next.Checkpoint
	anchor := review.Admission.Anchor
	// 在领取前持普通工作区锁重算完整只读审阅，不允许把旧候选改成另一项。
	_, hash, err := scope.resolve()
	if err != nil {
		return TaskView{}, err
	}
	lease, err := acquireWorkspaceLock(scope.StateDir, hash)
	if err != nil {
		return TaskView{}, err
	}
	claimErr := func() error {
		defer lease.Release()
		if err := rejectResidentMiniMaxControlV1(scope.StateDir); err != nil {
			return err
		}
		current, err := service.ReviewGoalContinuationV1(ctx, scope, oldRaw, GoalSequenceItem{TaskID: p.TaskID, TaskRevision: anchor.TaskRevision, DefinitionRevision: anchor.DefinitionRevision}, review.Admission.MaxModelRequests)
		if err != nil || current.Digest != review.Digest || !freshGoalContinuationV1(choice) || ctx.Err() != nil {
			return errors.Join(ErrTaskConflict, err, ctx.Err())
		}
		if err := service.checkGoalContinuationPriorV1(ctx, scope, review); err != nil {
			return err
		}
		base, err := control.OpenRuntimeHostControlBase(true)
		if err != nil {
			return err
		}
		defer base.Close()
		state, err := os.Open(scope.StateDir)
		if err != nil {
			return err
		}
		info, statErr := state.Stat()
		if statErr != nil || !os.SameFile(hostctrl.StateIdentity(control), info) {
			_ = state.Close()
			return errors.Join(ErrTaskConflict, statErr)
		}
		if err = errors.Join(state.Sync(), state.Close()); err != nil {
			return err
		}
		name := goalContinuationClaimNameV1(review)
		if err := writeResidentReceipt(base, name, body); err != nil {
			return err
		}
		got, err := hostctrl.ReadReceipt(base, name, goalContinuationReceiptLimit)
		if err != nil || !bytes.Equal(got, body) {
			return errors.Join(ErrTaskConflict, err)
		}
		return guard.pinClaim(base)
	}()
	if claimErr != nil {
		return TaskView{}, claimErr
	}
	// 从这里开始，领取不可逆。包括超时、中断及准备/首启返回错误，均只能另走冷读。
	_, _, currentScope, scopeErr := goalContinuationScopeV1(scope)
	if scopeErr != nil || currentScope != scopeDigest || !freshGoalContinuationV1(choice) || ctx.Err() != nil {
		return TaskView{}, errors.Join(ErrTaskConflict, scopeErr, ctx.Err())
	}
	prepared, err := service.prepareGoalNextTask(ctx, scope, nextRaw, GoalNextPreparation{TaskID: p.TaskID, SequenceDigest: p.SequenceDigest, PlanDigest: anchor.Digest, ConfigFingerprint: review.Admission.ConfigFingerprint}, guard)
	if err != nil {
		return prepared, err
	}
	loc, err := service.LocatePreparedGoalNext(ctx, scope, nextRaw)
	if err != nil {
		return prepared, err
	}
	if loc.AttachedBeforeDispatch || loc.TaskID != p.TaskID || loc.TaskRevision != prepared.Revision || loc.SequenceDigest != p.SequenceDigest || loc.Plan != anchor || loc.ConfigFingerprint != review.Admission.ConfigFingerprint {
		return prepared, ErrTaskConflict
	}
	if err := service.checkGoalContinuationPriorV1(ctx, scope, review); err != nil {
		return prepared, err
	}
	_, _, nowDigest, err := goalContinuationScopeV1(scope)
	if err != nil || nowDigest != scopeDigest || !freshGoalContinuationV1(choice) || ctx.Err() != nil {
		return prepared, errors.Join(ErrTaskConflict, err, ctx.Err())
	}
	return service.StartGoalNextTaskWorkflow(ctx, scope, p.TaskID, PreparedTaskFirstStartOptions{Revision: loc.TaskRevision, WorkflowID: workflow.ID(loc.WorkflowID), DefinitionRevision: loc.Plan.DefinitionRevision, OnEvent: onEvent, continuationGuard: guard}, nextRaw, p.SequenceDigest)
}

// ReadGoalContinuationV1 仅核对原不可变领取和当前原任务，不把缺失、损坏或者其它审阅的回执当作可重新执行。
func (service Service) ReadGoalContinuationV1(ctx context.Context, input TaskScope, review GoalContinuationReviewV1) (GoalContinuationObservationV1, error) {
	scope, control, digest, err := goalContinuationScopeV1(input)
	if err != nil || digest != review.ScopeDigest {
		return GoalContinuationObservationV1{}, errors.Join(ErrTaskConflict, err)
	}
	if err := service.checkGoalContinuationPriorV1(ctx, scope, review); err != nil {
		return GoalContinuationObservationV1{}, err
	}
	base, err := control.OpenRuntimeHostControlBase(false)
	if err != nil {
		return GoalContinuationObservationV1{}, err
	}
	defer base.Close()
	bi, err := base.Stat(".")
	if err != nil {
		return GoalContinuationObservationV1{}, err
	}
	name := goalContinuationClaimNameV1(review)
	ci, err := base.Lstat(name)
	if err != nil {
		return GoalContinuationObservationV1{}, err
	}
	body, err := hostctrl.ReadReceipt(base, name, goalContinuationReceiptLimit)
	if err != nil || len(body) == 0 {
		return GoalContinuationObservationV1{}, errors.Join(ErrTaskConflict, err)
	}
	var receipt goalContinuationReceiptV1
	if err := json.Unmarshal(body, &receipt); err != nil || receipt.Version != goalContinuationVersion {
		return GoalContinuationObservationV1{}, errors.Join(ErrTaskConflict, err)
	}
	want, err := goalContinuationDecisionBytesV1(review, receipt.Decision)
	if err != nil || !bytes.Equal(want, body) {
		return GoalContinuationObservationV1{}, errors.Join(ErrTaskConflict, err)
	}
	p := review.Next.Checkpoint
	current, err := service.GetTask(ctx, scope, p.TaskID)
	result := GoalContinuationObservationV1{AttemptRecorded: true, ReviewDigest: review.Digest, Current: current}
	if err != nil {
		return result, err
	}
	if b := current.WorkflowBinding; b == nil {
		if current.Revision != review.Admission.Anchor.TaskRevision || current.State != task.Active || len(current.Assignments) != 0 || current.Workflow != nil {
			return result, ErrTaskConflict
		}
	} else if b.AuthorizedRevision != review.Admission.Anchor.TaskRevision || b.DefinitionRevision != review.Admission.Anchor.DefinitionRevision || b.ReviewedPlanDigest != review.Admission.Anchor.Digest || b.ConfigFingerprint != review.Admission.ConfigFingerprint || (b.Attached && b.GoalSequenceDigest != p.SequenceDigest) {
		return result, ErrTaskConflict
	}
	currentBase, err := control.OpenRuntimeHostControlBase(false)
	if err != nil {
		return result, err
	}
	defer currentBase.Close()
	afterBase, err := currentBase.Stat(".")
	if err != nil || !os.SameFile(bi, afterBase) {
		return result, errors.Join(ErrTaskConflict, err)
	}
	afterClaim, err := currentBase.Lstat(name)
	if err != nil || !os.SameFile(ci, afterClaim) {
		return result, errors.Join(ErrTaskConflict, err)
	}
	afterBody, err := hostctrl.ReadReceipt(currentBase, name, goalContinuationReceiptLimit)
	_, _, actualScope, scopeErr := goalContinuationScopeV1(scope)
	if err != nil || !bytes.Equal(body, afterBody) || scopeErr != nil || actualScope != digest {
		return result, errors.Join(ErrTaskConflict, err, scopeErr)
	}
	return result, nil
}
