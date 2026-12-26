//go:build darwin

// [INPUT]: 同进程可信原生认证、实际新准备、原专属 Host gate 和精确待批操作。
// [OUTPUT]: 原生同意一次签发及强绑定消费/撤销，实际 Core 提交仅同步回调内完成。
// [POS]: 无旧 schema6 回退、外部同意信封注入、网络、工具执行或恢复。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package app

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"time"

	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/capabilities/task"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/cairn/internal/capabilities/workflow/storage/sqlite"
)

func boundedNativeRandomV2(n int) (string, string, error) {
	b := make([]byte, n)
	if _, e := rand.Read(b); e != nil {
		return "", "", e
	}
	return hex.EncodeToString(b), taskParallelEvidenceDigestV2(b), nil
}

// NewNativeBoundedConsentControllerV2 只供可信原生 shell 装配；回调不得由前端、CLI 或序列化输入提供。
func NewNativeBoundedConsentControllerV2(auth NativeBoundedConsentAuthenticateV2) (*NativeBoundedConsentControllerV2, error) {
	if auth == nil {
		return nil, ErrTaskConflict
	}
	_, epoch, e := boundedNativeRandomV2(32)
	if e != nil {
		return nil, e
	}
	return &NativeBoundedConsentControllerV2{auth: auth, epochDigest: epoch}, nil
}

// PrepareNativeBoundedHostV2 明确创建本进程唯一新 Host 控制目录，不创建工作流、Run 或同意。
func (c *NativeBoundedConsentControllerV2) PrepareNativeBoundedHostV2(ctx context.Context, scope TaskScope, handoff []byte, launch WorkerDecisionThroughReviewBoundedLaunchReviewV3) (string, error) {
	if c == nil {
		return "", ErrTaskConflict
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.auth == nil || c.hostAttempted || !validIssueDigest(c.epochDigest) {
		return "", ErrTaskConflict
	}
	a, e := readWorkerDecisionDeliveryBoundedTaskV3(ctx, scope, TaskID(launch.Prepared.Identity.TaskID), handoff, launch.Provider, false, false)
	if e != nil {
		return "", e
	}
	instance, e := lockWorkflowInstance(a.Scope.StateDir, a.WorkspaceHash, a.Review.WorkflowID)
	if e != nil {
		return "", e
	}
	defer instance.Release()
	lease, e := acquireWorkspaceLock(a.Scope.StateDir, a.WorkspaceHash)
	if e != nil {
		return "", e
	}
	defer lease.Release()
	a, e = readWorkerDecisionDeliveryBoundedTaskV3(ctx, scope, a.Task.ID, handoff, launch.Provider, false, false)
	if e != nil {
		return "", e
	}
	locked, e := (Service{}).ReviewWorkerDecisionThroughReviewBoundedLaunchV3(ctx, a.Scope, a.Task.ID, handoff, launch.Provider)
	if e != nil || locked != launch {
		return "", errors.Join(ErrTaskConflict, e)
	}
	ctl, e := ResolveRuntimeHostControlScope(a.Scope.Workspace, a.Scope.StateDir)
	if e != nil {
		return "", e
	}
	// 一旦可能创建控制目录，失败即不再建立另一同意/Host。
	c.hostAttempted = true
	base, e := ctl.OpenRuntimeHostControlBase(true)
	if e != nil {
		return "", e
	}
	defer base.Close()
	id, _, e := boundedNativeRandomV2(RuntimeHostControlIDBytes)
	if e != nil {
		return "", e
	}
	if e = base.Mkdir(id, 0700); e != nil {
		return "", e
	}
	host, _, e := OpenRuntimeHostPrivateDirectory(base, id)
	if e != nil {
		return "", e
	}
	ok := false
	defer func() {
		if !ok {
			_ = host.Close()
		}
	}()
	selection := RuntimeHostSelectedTask{Task: a.Task.ID, Revision: 2, Workflow: string(a.Review.WorkflowID), DefinitionRevision: a.Review.Identity.Definition.Revision}
	if e = WriteRuntimeHostSelection(host, id, selection); e != nil {
		return "", e
	}
	if e = WriteRuntimeHostMarker(host, HostControlDispatchLock); e != nil {
		return "", e
	}
	gate, e := OpenRuntimeHostParallelDecisionDeliveryThroughReviewBoundedClaimGateV3(ctx, a.Scope.Workspace, a.Scope.StateDir, id, selection, host)
	if e != nil {
		return "", e
	}
	if e = gate.check(ctx); e != nil {
		return "", e
	}
	c.host = &nativeBoundedConsentHostV2{id: id, root: host, gate: gate, scope: a.Scope, handoff: bytes.Clone(handoff), launch: launch}
	ok = true
	return id, nil
}

func (h *nativeBoundedConsentHostV2) currentPreparedV2(ctx context.Context) (workerDecisionDeliveryBoundedTaskArtifactsV3, error) {
	var z workerDecisionDeliveryBoundedTaskArtifactsV3
	if h == nil || h.gate == nil || h.root == nil {
		return z, ErrTaskConflict
	}
	if e := h.gate.check(ctx); e != nil {
		return z, e
	}
	a, e := readWorkerDecisionDeliveryBoundedTaskV3(ctx, h.scope, TaskID(h.launch.Prepared.Identity.TaskID), h.handoff, h.launch.Provider, false, false)
	if e != nil || a.Review != h.launch.Prepared {
		return z, errors.Join(ErrTaskConflict, e)
	}
	r, e := (Service{}).ReviewWorkerDecisionThroughReviewBoundedLaunchV3(ctx, a.Scope, a.Task.ID, h.handoff, h.launch.Provider)
	if e != nil || r != h.launch {
		return z, errors.Join(ErrTaskConflict, e)
	}
	return a, nil
}
func (h *nativeBoundedConsentHostV2) reviewScopeV2(ctx context.Context, epoch, challenge string, issued, expires time.Time) (workflow.BoundedWorkflowOperationGrantScopeV2, error) {
	var z workflow.BoundedWorkflowOperationGrantScopeV2
	a, e := h.currentPreparedV2(ctx)
	if e != nil {
		return z, e
	}
	td, e := task.WorkerDecisionDeliveryTaskDigestV3(a.Task)
	if e != nil {
		return z, e
	}
	gd, e := task.WorkerDecisionDeliveryTaskDigestV3(a.Goal)
	if e != nil || gd != a.Review.GoalDigest {
		return z, errors.Join(ErrTaskConflict, e)
	}
	_, cfg, e := taskParallelConfigsV2(a.Scope.Config, a.Definition)
	if e != nil {
		return z, e
	}
	slots, e := workflow.BoundedWorkflowOperationGrantSlotsV1()
	if e != nil {
		return z, e
	}
	s := workflow.BoundedWorkflowOperationGrantScopeV2{WorkspaceHash: a.WorkspaceHash, WorkflowID: a.Review.WorkflowID, Identity: a.Review.Identity, HostLaunch: h.gate.LaunchRecord(), LaunchReviewDigest: h.launch.Digest, PreparedTaskDigest: td, GoalDigest: gd,
		AdmissionDecisionFingerprint: h.launch.AdmissionDecision, AdmissionEvidenceFingerprint: h.launch.AdmissionEvidence, ChallengeSHA256: challenge, ProcessEpochDigest: epoch, EffectiveConfigs: cfg, IssuedAt: issued, ExpiresAt: expires, Slots: slots}
	if e = s.Validate(); e != nil {
		return z, e
	}
	return s, nil
}

// Review 从本进程刚创建的原 Host 生成唯一已核挑战，不写 grant 或调用系统认证。
func (c *NativeBoundedConsentControllerV2) Review(ctx context.Context, scope TaskScope, handoff []byte, launch WorkerDecisionThroughReviewBoundedLaunchReviewV3, hostID string) (NativeBoundedConsentReviewV2, error) {
	var z NativeBoundedConsentReviewV2
	if c == nil {
		return z, ErrTaskConflict
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	h := c.host
	if c.auth == nil || c.session != nil || h == nil || hostID != h.id || scope.Workspace != h.scope.Workspace || scope.StateDir != h.scope.StateDir || scope.Config.Fingerprint() != h.scope.Config.Fingerprint() ||
		!bytes.Equal(handoff, h.handoff) || launch != h.launch {
		return z, ErrTaskConflict
	}
	id, challenge, e := boundedNativeRandomV2(32)
	if e != nil {
		return z, e
	}
	now := time.Now()
	deadline := now.Add(workflow.BoundedWorkflowOperationGrantMaxLifetimeV1)
	s, e := h.reviewScopeV2(ctx, c.epochDigest, challenge, now.UTC(), deadline.UTC())
	if e != nil {
		return z, e
	}
	d, e := s.ReviewDigest()
	if e != nil {
		return z, e
	}
	r := NativeBoundedConsentReviewV2{Scope: s, ReviewDigest: d, ChallengeID: id, HostID: h.id, Workspace: h.scope.Workspace, Intent: "grant"}
	c.session = &nativeBoundedConsentSessionV2{review: r, state: "pending", deadline: deadline}
	return r, nil
}

func (c *NativeBoundedConsentControllerV2) sessionV2(id, digest string) (*nativeBoundedConsentSessionV2, error) {
	s := c.session
	if s == nil || s.review.ChallengeID != id || s.review.ReviewDigest != digest {
		return nil, ErrTaskConflict
	}
	return s, nil
}

// 同时核对原持久 UTC 范围和活进程 monotonic deadline；墙钟回拨不能延长许可。
func nativeBoundedTimeCurrentV2(issued, expires, deadline time.Time) bool {
	now := time.Now()
	wall := now.UTC()
	return !deadline.IsZero() && deadline != deadline.Round(0) && deadline.UTC().Equal(expires) && now.Before(deadline) && !wall.Before(issued) && wall.Before(expires)
}
func nativeBoundedStatusV2(s *nativeBoundedConsentSessionV2) NativeBoundedConsentStatusV2 {
	if (s.state == "pending" || s.state == "authenticating") && !nativeBoundedTimeCurrentV2(s.review.Scope.IssuedAt, s.review.Scope.ExpiresAt, s.deadline) {
		s.state = "burned"
		if s.cancel != nil {
			s.cancel()
		}
	}
	r := s.review
	out := NativeBoundedConsentStatusV2{ChallengeID: r.ChallengeID, ReviewDigest: r.ReviewDigest, HostID: r.HostID, State: s.state, ExpiresAt: r.Scope.ExpiresAt}
	if s.authorization != nil {
		a := s.authorization
		a.mu.Lock()
		defer a.mu.Unlock()
		out.GrantDigest = a.pin.GrantDigest
		switch {
		case a.revoked:
			out.State = "revoked"
		case a.burned || !nativeBoundedTimeCurrentV2(a.pin.IssuedAt, a.pin.ExpiresAt, a.deadline):
			out.State = "burned"
		case a.revoking:
			out.State = "authenticating"
		}
	}
	return out
}

// ReadNativeConsentStatus 只观察本进程事实，丢失进程/挑战绝不从 SQLite 重建许可证。
func (c *NativeBoundedConsentControllerV2) ReadNativeConsentStatus(id, digest string) (NativeBoundedConsentStatusV2, error) {
	if c == nil {
		return NativeBoundedConsentStatusV2{}, ErrTaskConflict
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	s, e := c.sessionV2(id, digest)
	if e != nil {
		return NativeBoundedConsentStatusV2{}, e
	}
	return nativeBoundedStatusV2(s), nil
}

// CancelNativeConsent 只取消未完成的原挑战，不能变相撤销或重开已签发同意。
func (c *NativeBoundedConsentControllerV2) CancelNativeConsent(id, digest string) (NativeBoundedConsentStatusV2, error) {
	if c == nil {
		return NativeBoundedConsentStatusV2{}, ErrTaskConflict
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	s, e := c.sessionV2(id, digest)
	if e != nil {
		return NativeBoundedConsentStatusV2{}, e
	}
	if s.state != "pending" && s.state != "authenticating" {
		return nativeBoundedStatusV2(s), ErrTaskConflict
	}
	s.state = "cancelled"
	if s.cancel != nil {
		s.cancel()
	}
	return nativeBoundedStatusV2(s), nil
}

func nativeBoundedDecisionProofV2(r NativeBoundedConsentReviewV2, decisionID, intent string) (string, error) {
	return canonicaljson.Fingerprint("cairn-native-bounded-authenticated-process-receipt-v2", struct {
		DecisionID, Intent, ChallengeID, ReviewDigest, ProcessEpochDigest string
		ObservedAt                                                        time.Time
	}{decisionID, intent, r.ChallengeID, r.ReviewDigest, r.Scope.ProcessEpochDigest, time.Now().UTC()})
}

func boundedWorkflowGrantPathV2(state, hash string, wid workflow.ID) (string, error) {
	base, e := workflowsqlite.BoundedWorkflowOperationGrantFilenameV2(wid)
	if e != nil {
		return "", e
	}
	return filepath.Join(filepath.Dir(workflowDBPath(state, hash)), base), nil
}

// readBoundedWorkflowGrantEvidenceV2 冷读原物理库及不可变消费事实，不重建活进程权力、不过期重试。
func readBoundedWorkflowGrantEvidenceV2(ctx context.Context, state, hash string, wid workflow.ID, pin workflow.BoundedWorkflowOperationGrantPinV2) (workflow.BoundedWorkflowOperationGrantV2, []workflow.BoundedWorkflowOperationGrantEventV2, error) {
	var z workflow.BoundedWorkflowOperationGrantV2
	path, e := boundedWorkflowGrantPathV2(state, hash, wid)
	if e != nil {
		return z, nil, e
	}
	db, e := workflowsqlite.OpenBoundedWorkflowOperationGrantStoreV2(ctx, path, true)
	if e != nil {
		return z, nil, e
	}
	r, e := db.ReadBoundedWorkflowOperationGrantPinnedV2(ctx, pin)
	if x := db.Close(); e != nil || x != nil {
		return z, nil, errors.Join(e, x)
	}
	return r.Grant, r.Events, nil
}

// RequestNativeConsent 只由原挑战进入一次可信原生显示+系统认证；原进程取消、过期或未知不再签发。
func (c *NativeBoundedConsentControllerV2) RequestNativeConsent(ctx context.Context, id, digest string) (NativeBoundedConsentStatusV2, error) {
	var z NativeBoundedConsentStatusV2
	if c == nil {
		return z, ErrTaskConflict
	}
	c.mu.Lock()
	s, e := c.sessionV2(id, digest)
	if e != nil {
		c.mu.Unlock()
		return z, e
	}
	if s.state != "pending" || c.auth == nil || !nativeBoundedTimeCurrentV2(s.review.Scope.IssuedAt, s.review.Scope.ExpiresAt, s.deadline) {
		out := nativeBoundedStatusV2(s)
		c.mu.Unlock()
		return out, ErrTaskConflict
	}
	if ctx.Err() != nil {
		c.mu.Unlock()
		return z, ctx.Err()
	}
	r := s.review
	h := c.host
	authCtx, cancel := context.WithDeadline(ctx, s.deadline)
	s.cancel = cancel
	s.state = "authenticating"
	authenticate := c.auth
	c.mu.Unlock()
	e = authenticate(authCtx, r)
	c.mu.Lock()
	defer c.mu.Unlock()
	defer cancel()
	if e != nil || authCtx.Err() != nil || s.state != "authenticating" || c.session != s || c.host != h || !nativeBoundedTimeCurrentV2(r.Scope.IssuedAt, r.Scope.ExpiresAt, s.deadline) {
		if s.state != "cancelled" {
			s.state = "burned"
		}
		return nativeBoundedStatusV2(s), errors.Join(ErrTaskConflict, e, authCtx.Err())
	}
	// 原生认证后再取得原逻辑实例、工作区与短 Host gate，不把旧审阅当作当前事实。
	s.state = "burned" // 任何未知创建或迟到结果都烧掉该挑战
	instance, e := lockWorkflowInstance(h.scope.StateDir, r.Scope.WorkspaceHash, r.Scope.WorkflowID)
	if e != nil {
		return nativeBoundedStatusV2(s), e
	}
	defer instance.Release()
	lease, e := acquireWorkspaceLock(h.scope.StateDir, r.Scope.WorkspaceHash)
	if e != nil {
		return nativeBoundedStatusV2(s), e
	}
	defer lease.Release()
	e = h.gate.WithHostClaimGate(authCtx, func() error {
		current, x := h.reviewScopeV2(authCtx, c.epochDigest, r.Scope.ChallengeSHA256, r.Scope.IssuedAt, r.Scope.ExpiresAt)
		if x != nil || current != r.Scope || !nativeBoundedTimeCurrentV2(r.Scope.IssuedAt, r.Scope.ExpiresAt, s.deadline) {
			return errors.Join(ErrTaskConflict, x)
		}
		random, _, x := boundedNativeRandomV2(16)
		if x != nil {
			return x
		}
		decisionID := "consent_" + random
		proof, x := nativeBoundedDecisionProofV2(r, decisionID, "grant")
		if x != nil {
			return x
		}
		g := workflow.BoundedWorkflowOperationGrantV2{Version: workflow.BoundedWorkflowOperationGrantVersionV2, AuthorizationSource: workflow.BoundedWorkflowOperationGrantSourceV1, UserDecisionOrigin: workflow.BoundedWorkflowOperationUserOriginV1,
			UserDecisionID: decisionID, UserDecisionProofSHA256: proof, ConsentReviewDigest: r.ReviewDigest, Scope: r.Scope}
		path, x := boundedWorkflowGrantPathV2(h.scope.StateDir, r.Scope.WorkspaceHash, r.Scope.WorkflowID)
		if x != nil {
			return x
		}
		db, x := workflowsqlite.CreateBoundedWorkflowOperationGrantStoreV2(authCtx, path, g)
		if x != nil {
			return x
		}
		identity, x := db.IdentityV2()
		if closeErr := db.Close(); x != nil || closeErr != nil {
			return errors.Join(workflowsqlite.ErrBoundedWorkflowOperationGrantCommitUnconfirmedV2, x, closeErr)
		}
		pin, x := g.Pin(identity.Device, identity.Inode)
		if x != nil {
			return x
		}
		cold, events, x := readBoundedWorkflowGrantEvidenceV2(authCtx, h.scope.StateDir, r.Scope.WorkspaceHash, r.Scope.WorkflowID, pin)
		if x != nil || !reflect.DeepEqual(g, cold) || len(events) != 0 || !nativeBoundedTimeCurrentV2(pin.IssuedAt, pin.ExpiresAt, s.deadline) || authCtx.Err() != nil {
			return errors.Join(workflowsqlite.ErrBoundedWorkflowOperationGrantCommitUnconfirmedV2, x)
		}
		s.authorization = &BoundedWorkflowGrantAuthorizationV2{host: h, grant: g, pin: pin, epochDigest: c.epochDigest, head: workflow.WorkerDecisionHandoffHeadV1{Hash: workflow.GenesisHash}, path: path, deadline: s.deadline}
		return nil
	})
	if e != nil || s.authorization == nil || authCtx.Err() != nil || !nativeBoundedTimeCurrentV2(r.Scope.IssuedAt, r.Scope.ExpiresAt, s.deadline) {
		if s.authorization != nil {
			s.authorization.burned = true
		}
		return nativeBoundedStatusV2(s), errors.Join(ErrTaskConflict, e, authCtx.Err())
	}
	s.state = "issued"
	return nativeBoundedStatusV2(s), nil
}

// AuthorizationForStart 返回唯一进程私有句柄给可信本机调度器；不是 Wails/JSON 接口，不能通过原库恢复。
func (c *NativeBoundedConsentControllerV2) AuthorizationForStart(ctx context.Context, id, digest string) (*BoundedWorkflowGrantAuthorizationV2, error) {
	if c == nil {
		return nil, ErrTaskConflict
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	s, e := c.sessionV2(id, digest)
	if e != nil || s.state != "issued" || s.authorization == nil || ctx.Err() != nil {
		return nil, ErrTaskConflict
	}
	a := s.authorization
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.handedOut || a.started || a.burned || a.revoking || a.revoked || a.epochDigest != c.epochDigest || !nativeBoundedTimeCurrentV2(a.pin.IssuedAt, a.pin.ExpiresAt, a.deadline) {
		return nil, ErrTaskConflict
	}
	a.handedOut = true
	return a, nil
}

// NativeHostForStart 只给同一可信进程内部返回创建时保留的真实 Host，不接受外部 ID、root 或替代句柄。
func (a *BoundedWorkflowGrantAuthorizationV2) NativeHostForStart() (string, *os.Root, error) {
	if a == nil {
		return "", nil, ErrTaskConflict
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.handedOut || a.hostReturned || a.started || a.burned || a.revoking || a.revoked || a.host == nil || !nativeBoundedTimeCurrentV2(a.pin.IssuedAt, a.pin.ExpiresAt, a.deadline) {
		return "", nil, ErrTaskConflict
	}
	a.hostReturned = true
	return a.host.id, a.host.root, nil
}

func (a *BoundedWorkflowGrantAuthorizationV2) exactGateV2(ctx context.Context, gate *RuntimeHostParallelV2ClaimGate) error {
	if a.host == nil || gate == nil || gate.root != a.host.root || gate.hostID != a.host.id || gate.LaunchRecord() != a.grant.Scope.HostLaunch || gate.selection != a.host.gate.selection ||
		a.epochDigest != a.pin.ProcessEpochDigest || a.epochDigest != a.grant.Scope.ProcessEpochDigest {
		return ErrTaskConflict
	}
	if e := a.host.gate.check(ctx); e != nil {
		return e
	}
	return gate.check(ctx)
}

func (a *BoundedWorkflowGrantAuthorizationV2) readExactGrantV2(ctx context.Context) (workflowsqlite.BoundedWorkflowOperationGrantReadV2, error) {
	var z workflowsqlite.BoundedWorkflowOperationGrantReadV2
	db, e := workflowsqlite.OpenBoundedWorkflowOperationGrantStoreV2(ctx, a.path, true)
	if e != nil {
		return z, e
	}
	r, e := db.ReadBoundedWorkflowOperationGrantPinnedV2(ctx, a.pin)
	if x := db.Close(); e != nil || x != nil {
		return z, errors.Join(e, x)
	}
	if !reflect.DeepEqual(r.Grant, a.grant) || r.Snapshot.Head != a.head {
		return z, ErrTaskConflict
	}
	return r, nil
}

func (a *BoundedWorkflowGrantAuthorizationV2) beginBoundedWorkflowGrantV2(ctx context.Context, actual workerDecisionDeliveryBoundedTaskArtifactsV3, choice WorkerDecisionThroughReviewBoundedLaunchReviewV3, gate *RuntimeHostParallelV2ClaimGate) (workflow.BoundedWorkflowOperationGrantV2, workflow.BoundedWorkflowOperationGrantPinV2, error) {
	var zg workflow.BoundedWorkflowOperationGrantV2
	var zp workflow.BoundedWorkflowOperationGrantPinV2
	if a == nil {
		return zg, zp, ErrTaskConflict
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.handedOut || !a.hostReturned || a.started || a.burned || a.revoking || a.revoked || !nativeBoundedTimeCurrentV2(a.pin.IssuedAt, a.pin.ExpiresAt, a.deadline) {
		return zg, zp, ErrTaskConflict
	}
	a.started = true
	a.burned = true // any failed start is not re-issuable
	if e := a.exactGateV2(ctx, gate); e != nil {
		return zg, zp, e
	}
	s, e := a.host.reviewScopeV2(ctx, a.epochDigest, a.grant.Scope.ChallengeSHA256, a.pin.IssuedAt, a.pin.ExpiresAt)
	td, e2 := task.WorkerDecisionDeliveryTaskDigestV3(actual.Task)
	gd, e3 := task.WorkerDecisionDeliveryTaskDigestV3(actual.Goal)
	if e != nil || e2 != nil || e3 != nil || s != a.grant.Scope || actual.Review != choice.Prepared || choice != a.host.launch || td != a.pin.PreparedTaskDigest || gd != a.pin.GoalDigest {
		return zg, zp, errors.Join(ErrTaskConflict, e, e2, e3)
	}
	r, e := a.readExactGrantV2(ctx)
	if e != nil || r.Snapshot.Revoked != nil || len(r.Events) != 0 || !nativeBoundedTimeCurrentV2(a.pin.IssuedAt, a.pin.ExpiresAt, a.deadline) {
		return zg, zp, errors.Join(ErrTaskConflict, e)
	}
	a.burned = false
	return a.grant, a.pin, nil
}

func (a *BoundedWorkflowGrantAuthorizationV2) liveLockedV2(ctx context.Context, gate *RuntimeHostParallelV2ClaimGate) error {
	if !a.started || a.burned || a.revoking || a.revoked || !nativeBoundedTimeCurrentV2(a.pin.IssuedAt, a.pin.ExpiresAt, a.deadline) {
		return ErrTaskConflict
	}
	if e := a.exactGateV2(ctx, gate); e != nil {
		return e
	}
	// 在 Writer 的两个真实请求之间 marker 可能由实际唯一批准写入；专属 scope 只接受空或确切单一 marker。
	_, e := os.Lstat(filepath.Join(a.host.scope.Workspace, "answer.txt"))
	afterWrite := e == nil
	if e != nil && !os.IsNotExist(e) {
		return e
	}
	t, e := readWorkerDecisionDeliveryBoundedTaskV3(ctx, a.host.scope, TaskID(a.host.launch.Prepared.Identity.TaskID), a.host.handoff, a.host.launch.Provider, true, afterWrite)
	if e != nil || t.Review != a.host.launch.Prepared || !decisionThroughReviewBoundedTaskPinMatchesV3(t.Task, a.pin) {
		return errors.Join(ErrTaskConflict, e)
	}
	r, e := decisionThroughReviewBoundedLaunchFromPreparedV3(t, a.host.launch.Provider)
	gd, e2 := task.WorkerDecisionDeliveryTaskDigestV3(t.Goal)
	if e != nil || e2 != nil || r != a.host.launch || gd != a.pin.GoalDigest {
		return errors.Join(ErrTaskConflict, e, e2)
	}
	g, e := a.readExactGrantV2(ctx)
	if e != nil || g.Snapshot.Revoked != nil {
		return errors.Join(ErrTaskConflict, e)
	}
	if !nativeBoundedTimeCurrentV2(a.pin.IssuedAt, a.pin.ExpiresAt, a.deadline) {
		return ErrTaskConflict
	}
	return gate.check(ctx)
}

func (a *BoundedWorkflowGrantAuthorizationV2) checkBoundedWorkflowGrantLiveV2(ctx context.Context, gate *RuntimeHostParallelV2ClaimGate) error {
	if a == nil {
		return ErrTaskConflict
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	e := a.liveLockedV2(ctx, gate)
	if e != nil {
		a.burned = true
	}
	return e
}

// consumeBoundedWorkflowGrantV2 在线性化短 Host gate 中只消耗一次，再同步提交确切 workflow/Core 授权事实。
// 原 Run/Policy/marker 的独立 derive 必须来自专属实际 App 协调器，回调禁止等待 UI、执行工具或网络。
func (a *BoundedWorkflowGrantAuthorizationV2) consumeBoundedWorkflowGrantV2(ctx context.Context, gate *RuntimeHostParallelV2ClaimGate,
	derive func(context.Context) (workflow.TaskParallelDecisionDeliveryApprovalRequestV3, []workflow.Event, []byte, error),
	commit func(context.Context, time.Time, workflow.BoundedWorkflowOperationGrantEventV2) error) (ret error) {
	if a == nil || derive == nil || commit == nil {
		return ErrTaskConflict
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	defer func() {
		if ret != nil {
			a.burned = true
		}
	}()
	if e := a.liveLockedV2(ctx, gate); e != nil {
		return e
	}
	ctx, cancel := context.WithDeadline(ctx, a.deadline)
	defer cancel()
	first, firstLedger, firstDef, e := derive(ctx)
	if e != nil {
		return e
	}
	return gate.WithHostClaimGate(ctx, func() error {
		if e := a.liveLockedV2(ctx, gate); e != nil {
			return e
		}
		req, ledger, def, e := derive(ctx)
		if e != nil || !reflect.DeepEqual(req, first) || !reflect.DeepEqual(ledger, firstLedger) || !bytes.Equal(def, firstDef) {
			return errors.Join(ErrTaskConflict, e)
		}
		db, e := workflowsqlite.OpenBoundedWorkflowOperationGrantStoreV2(ctx, a.path, false)
		if e != nil {
			return e
		}
		row, e := db.ReadBoundedWorkflowOperationGrantPinnedV2(ctx, a.pin)
		if e != nil || row.Snapshot.Head != a.head || row.Snapshot.Revoked != nil {
			_ = db.Close()
			return errors.Join(ErrTaskConflict, e)
		}
		out, e := db.ConsumeBoundedWorkflowOperationGrantV2(ctx, a.head, a.grant, req, ledger, def)
		closeErr := db.Close()
		if e != nil || closeErr != nil || !out.Confirmed {
			return errors.Join(workflowsqlite.ErrBoundedWorkflowOperationGrantCommitUnconfirmedV2, e, closeErr)
		}
		a.head = out.ReadbackHead
		if e = a.liveLockedV2(ctx, gate); e != nil {
			return e
		}
		post, postLedger, postDef, e := derive(ctx)
		if e != nil || !reflect.DeepEqual(post, req) || !reflect.DeepEqual(postLedger, ledger) || !bytes.Equal(postDef, def) || !nativeBoundedTimeCurrentV2(a.pin.IssuedAt, a.pin.ExpiresAt, a.deadline) {
			return errors.Join(workflowsqlite.ErrBoundedWorkflowOperationGrantCommitUnconfirmedV2, e)
		}
		// 已消耗事实永不重试；同一短 ctx 内追加原 pin。原进程 monotonic deadline 还须传至 Core 实际工具入场。
		if e = commit(ctx, a.deadline, out.Attempted); e != nil {
			return errors.Join(workflowsqlite.ErrBoundedWorkflowOperationGrantCommitUnconfirmedV2, e)
		}
		if !nativeBoundedTimeCurrentV2(a.pin.IssuedAt, a.pin.ExpiresAt, a.deadline) || gate.check(ctx) != nil {
			return workflowsqlite.ErrBoundedWorkflowOperationGrantCommitUnconfirmedV2
		}
		return nil
	})
}

// checkBoundedWorkflowGrantBeforeCoreV2 仅供上面已持同一锁及 gate 的同步提交回调；绝不重入锁。
func (a *BoundedWorkflowGrantAuthorizationV2) checkBoundedWorkflowGrantBeforeCoreV2(ctx context.Context, gate *RuntimeHostParallelV2ClaimGate, payload workflow.TaskParallelDecisionDeliveryApprovalPayloadV3, consumed workflow.BoundedWorkflowOperationGrantEventV2) error {
	if e := a.liveLockedV2(ctx, gate); e != nil {
		return e
	}
	if consumed.Consumption == nil || consumed.GrantDigest != a.pin.GrantDigest || a.head != (workflow.WorkerDecisionHandoffHeadV1{Sequence: consumed.Sequence, Hash: consumed.EventHash}) ||
		payload.GrantDigest != a.pin.GrantDigest || payload.SlotIndex != consumed.Consumption.SlotIndex || payload.GrantEventSequence != consumed.Sequence || payload.GrantEventHash != consumed.EventHash || !reflect.DeepEqual(payload.Request, consumed.Consumption.Request) {
		return ErrTaskConflict
	}
	d, e := consumed.Consumption.Digest()
	if e != nil || d != payload.ConsumptionDigest {
		return errors.Join(ErrTaskConflict, e)
	}
	t, _, e := a.activeTaskV2(ctx)
	if e != nil {
		return e
	}
	store, e := openWorkflowStoreReadOnly(t.Scope.StateDir, t.WorkspaceHash)
	if e != nil {
		return e
	}
	read, e := store.ReadTaskParallelDecisionDeliveryV3(ctx, t.Review.WorkflowID, t.DefinitionJSON)
	if x := store.Close(); e != nil || x != nil {
		return errors.Join(e, x)
	}
	s := read.Snapshot
	if s == nil || s.Created.GrantPin != a.pin {
		return ErrTaskConflict
	}
	if payload.SlotIndex == 1 {
		if s.HeadSeq != 16 || s.WriterApproval == nil || !reflect.DeepEqual(*s.WriterApproval, payload) {
			return ErrTaskConflict
		}
	} else if payload.SlotIndex == 2 {
		if s.HeadSeq != 22 || s.ProgramApproval == nil || !reflect.DeepEqual(*s.ProgramApproval, payload) {
			return ErrTaskConflict
		}
	} else {
		return ErrTaskConflict
	}
	if !nativeBoundedTimeCurrentV2(a.pin.IssuedAt, a.pin.ExpiresAt, a.deadline) {
		return ErrTaskConflict
	}
	return gate.check(ctx)
}

func (a *BoundedWorkflowGrantAuthorizationV2) activeTaskV2(ctx context.Context) (workerDecisionDeliveryBoundedTaskArtifactsV3, bool, error) {
	_, e := os.Lstat(filepath.Join(a.host.scope.Workspace, "answer.txt"))
	after := e == nil
	if e != nil && !os.IsNotExist(e) {
		return workerDecisionDeliveryBoundedTaskArtifactsV3{}, false, e
	}
	t, e := readWorkerDecisionDeliveryBoundedTaskV3(ctx, a.host.scope, TaskID(a.host.launch.Prepared.Identity.TaskID), a.host.handoff, a.host.launch.Provider, true, after)
	return t, after, e
}

// RevokeNativeConsent 新的明确原生认证只减少许可。等待认证就停止后续消费，失败也不恢复进程权。
func (c *NativeBoundedConsentControllerV2) RevokeNativeConsent(ctx context.Context, id, digest string) (NativeBoundedConsentStatusV2, error) {
	var z NativeBoundedConsentStatusV2
	if c == nil {
		return z, ErrTaskConflict
	}
	c.mu.Lock()
	s, e := c.sessionV2(id, digest)
	if e != nil || s.state != "issued" || s.authorization == nil {
		c.mu.Unlock()
		return z, ErrTaskConflict
	}
	a := s.authorization
	a.mu.Lock()
	if a.revoked || a.revoking || a.burned {
		a.mu.Unlock()
		c.mu.Unlock()
		return z, ErrTaskConflict
	}
	a.revoking = true
	a.mu.Unlock()
	r := s.review
	r.Intent = "revoke"
	auth := c.auth
	c.mu.Unlock()
	e = auth(ctx, r)
	c.mu.Lock()
	defer c.mu.Unlock()
	a.mu.Lock()
	if e != nil || ctx.Err() != nil || c.session != s {
		a.burned = true
		a.revoking = false
		a.mu.Unlock()
		return nativeBoundedStatusV2(s), errors.Join(ErrTaskConflict, e, ctx.Err())
	}
	random, _, e := boundedNativeRandomV2(16)
	if e == nil {
		decisionID := "consent_" + random
		var proof string
		proof, e = nativeBoundedDecisionProofV2(r, decisionID, "revoke")
		if e == nil {
			rev := workflow.BoundedWorkflowOperationRevocationV2{UserDecisionOrigin: workflow.BoundedWorkflowOperationUserOriginV1, UserDecisionID: decisionID, UserDecisionProofSHA256: proof, Reason: "Explicit authenticated local user revoked remaining bounded slots"}
			e = a.host.gate.WithHostClaimGate(ctx, func() error {
				if e := a.exactGateV2(ctx, a.host.gate); e != nil {
					return e
				}
				db, e := workflowsqlite.OpenBoundedWorkflowOperationGrantStoreV2(ctx, a.path, false)
				if e != nil {
					return e
				}
				row, e := db.ReadBoundedWorkflowOperationGrantPinnedV2(ctx, a.pin)
				if e != nil || row.Snapshot.Head != a.head || row.Snapshot.Revoked != nil {
					_ = db.Close()
					return errors.Join(ErrTaskConflict, e)
				}
				out, e := db.RevokeBoundedWorkflowOperationGrantV2(ctx, a.head, a.grant, rev)
				closeErr := db.Close()
				if e != nil || closeErr != nil || !out.Confirmed {
					return errors.Join(workflowsqlite.ErrBoundedWorkflowOperationGrantCommitUnconfirmedV2, e, closeErr)
				}
				a.head = out.ReadbackHead
				a.revoked = true
				return nil
			})
		}
	}
	a.revoking = false
	if e != nil {
		a.burned = true
	} else {
		s.state = "revoked"
	}
	a.mu.Unlock()
	return nativeBoundedStatusV2(s), e
}
