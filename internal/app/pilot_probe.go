// [INPUT]: 冻结试点审阅、单次请求预算与探测状态目录。
// [OUTPUT]: 先核配置再独占领取的显式探测和历史回执核验。
// [POS]: 只返回专属试点证据，不改变普通 Provider 的准入。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"os"

	"github.com/fxbin/cairn/internal/app/internal/pilot"
	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/ports"
)

const modelPilotProbeClaimFileV1 = pilot.ClaimFile

// 以下仅属于专用空白合成 state 根。先以 O_EXCL 持久取得唯一探测保留；任何部分/未知回执永不删除、修复或补领。
type taskParallelPilotProbeClaimV1 struct {
	Version                   int    `json:"version"`
	ReviewDigest              string `json:"review_digest"`
	WorkspaceHash             string `json:"workspace_hash"`
	StateScopeSHA256          string `json:"state_scope_sha256"`
	ConfigFingerprint         string `json:"config_fingerprint"`
	RequestProfileFingerprint string `json:"request_profile_fingerprint"`
	PhysicalCap               uint64 `json:"physical_cap"`
}

// taskParallelPilotProbeClaimBytesV1 核对审阅摘要和双请求上限后生成原领取字节。
func taskParallelPilotProbeClaimBytesV1(r TaskParallelModelPilotProviderReviewV1) ([]byte, error) {
	digest, err := taskParallelModelPilotProviderDigestV1(r)
	if err != nil || digest != r.Digest || r.ProbeRequestCap != 2 {
		return nil, ErrTaskConflict
	}
	return canonicaljson.Marshal(taskParallelPilotProbeClaimV1{1, r.Digest, r.WorkspaceHash, r.StateScopeSHA256, r.ConfigFingerprint, r.RequestProfileFingerprint, 2})
}

// reserveTaskParallelPilotProbeV1 使用普通试点路由领取唯一探测槽。
func reserveTaskParallelPilotProbeV1(scope TaskScope, r TaskParallelModelPilotProviderReviewV1) (*os.Root, []byte, error) {
	return reserveTaskParallelPilotProbeSelectedV1(scope, r, false)
}

// 两种显式审阅模式共享原唯一 O_EXCL 探测槽，不能跨路由重复领取。
func reserveTaskParallelPilotProbeSelectedV1(scope TaskScope, r TaskParallelModelPilotProviderReviewV1, high bool) (*os.Root, []byte, error) {
	actual, err := selectedTaskParallelPilotProviderReviewV1(scope, r.Route, high)
	if err != nil || actual != r {
		return nil, nil, ErrTaskConflict
	}
	raw, err := taskParallelPilotProbeClaimBytesV1(r)
	if err != nil {
		return nil, nil, err
	}
	return pilot.Reserve(scope.StateDir, raw)
}

// taskParallelPilotProbeRootCurrentV1 保持驻留探测与普通试点的目录核验一致。
func taskParallelPilotProbeRootCurrentV1(root *os.Root, scope TaskScope) bool {
	return pilot.RootCurrent(root, scope.StateDir)
}

// taskParallelPilotReadReceiptV1 在驻留探测中复核同一原始领取。
func taskParallelPilotReadReceiptV1(root *os.Root, name string) ([]byte, error) {
	return pilot.ReadReceipt(root, name)
}

// readTaskParallelPilotProbeEvidenceV1 拒绝缺失、未知、陈旧、随意替换或没有完成的探测；不能借其他常规 admission 证据。
func readTaskParallelPilotProbeEvidenceV1(scope TaskScope, r TaskParallelModelPilotProviderReviewV1) (string, error) {
	expected, err := taskParallelPilotProbeClaimBytesV1(r)
	if err != nil {
		return "", err
	}
	return pilot.ReadEvidence(scope.StateDir, expected)
}

// TaskParallelModelPilotProbeV1 单独报告实际准入探测；不替代用户 ConfirmProviderAdmission。
type TaskParallelModelPilotProbeV1 struct {
	Result           ProviderProbeResult                       `json:"result"`
	PhysicalRequests []TaskParallelModelPilotPhysicalRequestV1 `json:"physical_requests"`
}

// CheckTaskParallelModelPilotProviderV1 仅对已确认的普通试点范围运行受限探测。
func (service Service) CheckTaskParallelModelPilotProviderV1(ctx context.Context, scope TaskScope, review TaskParallelModelPilotProviderReviewV1, expectedDigest string) (TaskParallelModelPilotProbeV1, error) {
	return service.checkTaskParallelModelPilotProviderSelectedV1(ctx, scope, review, expectedDigest, false, nil)
}

// CheckTaskParallelDecisionThroughReviewProviderV2 仅新显式高输出路由执行一次原双程准入探测。
// 完成后仍需独立 ConfirmProviderAdmission，探测不授权工作流或工具。
func (service Service) CheckTaskParallelDecisionThroughReviewProviderV2(ctx context.Context, scope TaskScope, review TaskParallelModelPilotProviderReviewV1, expectedDigest string) (TaskParallelModelPilotProbeV1, error) {
	return service.checkTaskParallelModelPilotProviderSelectedV1(ctx, scope, review, expectedDigest, true, nil)
}

// selectedTaskParallelPilotProviderReviewV1 按明确模式选择准入复核，拒绝错误路由。
func selectedTaskParallelPilotProviderReviewV1(scope TaskScope, route string, high bool) (TaskParallelModelPilotProviderReviewV1, error) {
	if high {
		if route != TaskParallelDecisionThroughReviewDirectV2 {
			return TaskParallelModelPilotProviderReviewV1{}, ErrTaskConflict
		}
		return ReviewTaskParallelDecisionThroughReviewProviderV2(scope)
	}
	return ReviewTaskParallelModelPilotProviderV1(scope, route)
}

// checkTaskParallelModelPilotProviderSelectedV1 仅在独占领取后装配探测器，完成后持久化已核对的两次传输。
func (service Service) checkTaskParallelModelPilotProviderSelectedV1(ctx context.Context, scope TaskScope, review TaskParallelModelPilotProviderReviewV1, expectedDigest string, high bool, wrap func(ports.Provider, *os.Root, *taskParallelPilotAuditV1) ports.Provider) (TaskParallelModelPilotProbeV1, error) {
	// 专属保留状态不能借普通 probe 生成同一入场回执。
	if residentMiniMaxScopeRequiredV1(scope.StateDir) && wrap == nil {
		return TaskParallelModelPilotProbeV1{}, ErrTaskConflict
	}
	actual, err := selectedTaskParallelPilotProviderReviewV1(scope, review.Route, high)
	if err != nil || actual != review || expectedDigest != review.Digest || !validIssueDigest(expectedDigest) || service.NewProvider != nil || ctx.Err() != nil {
		return TaskParallelModelPilotProbeV1{}, ErrTaskConflict
	}
	credentialFor, providerFor := taskParallelPilotCredentialV1, taskParallelPilotProviderForV1
	if high {
		credentialFor, providerFor = taskParallelDecisionThroughReviewCredentialV2, taskParallelDecisionThroughReviewProbeProviderV2
	}
	secret, err := credentialFor(scope.Config, review)
	if err != nil {
		return TaskParallelModelPilotProbeV1{}, err
	}
	reserved, claim, err := reserveTaskParallelPilotProbeSelectedV1(scope, review, high)
	if err != nil {
		return TaskParallelModelPilotProbeV1{}, err
	}
	defer reserved.Close()
	audit := &taskParallelPilotAuditV1{probeState: scope.StateDir, probeProtocol: scope.Config.Provider.Protocol}
	result, err := service.checkProviderWithFactory(ctx, CheckProviderOptions{Config: scope.Config, Workspace: scope.Workspace, StateDir: scope.StateDir, ProbeTools: true}, func(cfg config.Config, _ string) (ports.Provider, error) {
		client, err := providerFor(cfg, review, "probe", taskParallelModelPilotProbeCapV1, audit, secret)
		if err != nil || wrap == nil {
			return client, err
		}
		return wrap(client, reserved, audit), nil
	})
	if result.Error != "" {
		result.Error = "reviewed model pilot probe failed"
	}
	out := TaskParallelModelPilotProbeV1{Result: result, PhysicalRequests: audit.snapshot()}
	if err != nil || result.Result != ProviderProbePass || result.ToolRoundtrip != ToolRoundtripOK || !result.UsageStreamed || result.EvidenceFingerprint == "" || len(out.PhysicalRequests) != 2 {
		return out, ErrTaskConflict
	}
	for i, row := range out.PhysicalRequests {
		if row.Role != "probe" || row.Ordinal != uint64(i+1) || !taskParallelPilotPhysicalSuccessV1(row) {
			return out, ErrTaskConflict
		}
	}
	if out.PhysicalRequests[0].BodySHA256 == out.PhysicalRequests[1].BodySHA256 || pilot.Finish(reserved, scope.StateDir, claim, result.EvidenceFingerprint) != nil {
		return out, ErrTaskConflict
	}
	return out, nil
}
