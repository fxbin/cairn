//go:build !darwin

// [INPUT]: 非原生 Darwin 的显式有界同意请求。
// [OUTPUT]: 稳定不可用错误；不读状态、不创建控制、不恢复许可。
// [POS]: 没有 Windows/Linux/server 退回普通审批或执行。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package app

import (
	"context"
	"os"
	"time"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

func NewNativeBoundedConsentControllerV2(NativeBoundedConsentAuthenticateV2) (*NativeBoundedConsentControllerV2, error) {
	return nil, ErrDecisionDeliveryThroughReviewPlatformUnavailableV2
}
func (*NativeBoundedConsentControllerV2) PrepareNativeBoundedHostV2(context.Context, TaskScope, []byte, WorkerDecisionThroughReviewBoundedLaunchReviewV3) (string, error) {
	return "", ErrDecisionDeliveryThroughReviewPlatformUnavailableV2
}
func (*NativeBoundedConsentControllerV2) Review(context.Context, TaskScope, []byte, WorkerDecisionThroughReviewBoundedLaunchReviewV3, string) (NativeBoundedConsentReviewV2, error) {
	return NativeBoundedConsentReviewV2{}, ErrDecisionDeliveryThroughReviewPlatformUnavailableV2
}
func (*NativeBoundedConsentControllerV2) RequestNativeConsent(context.Context, string, string) (NativeBoundedConsentStatusV2, error) {
	return NativeBoundedConsentStatusV2{}, ErrDecisionDeliveryThroughReviewPlatformUnavailableV2
}
func (*NativeBoundedConsentControllerV2) ReadNativeConsentStatus(string, string) (NativeBoundedConsentStatusV2, error) {
	return NativeBoundedConsentStatusV2{}, ErrDecisionDeliveryThroughReviewPlatformUnavailableV2
}
func (*NativeBoundedConsentControllerV2) CancelNativeConsent(string, string) (NativeBoundedConsentStatusV2, error) {
	return NativeBoundedConsentStatusV2{}, ErrDecisionDeliveryThroughReviewPlatformUnavailableV2
}
func (*NativeBoundedConsentControllerV2) RevokeNativeConsent(context.Context, string, string) (NativeBoundedConsentStatusV2, error) {
	return NativeBoundedConsentStatusV2{}, ErrDecisionDeliveryThroughReviewPlatformUnavailableV2
}
func (*NativeBoundedConsentControllerV2) AuthorizationForStart(context.Context, string, string) (*BoundedWorkflowGrantAuthorizationV2, error) {
	return nil, ErrDecisionDeliveryThroughReviewPlatformUnavailableV2
}
func (*BoundedWorkflowGrantAuthorizationV2) NativeHostForStart() (string, *os.Root, error) {
	return "", nil, ErrDecisionDeliveryThroughReviewPlatformUnavailableV2
}
func (*BoundedWorkflowGrantAuthorizationV2) beginBoundedWorkflowGrantV2(context.Context, workerDecisionDeliveryBoundedTaskArtifactsV3, WorkerDecisionThroughReviewBoundedLaunchReviewV3, *RuntimeHostParallelV2ClaimGate) (workflow.BoundedWorkflowOperationGrantV2, workflow.BoundedWorkflowOperationGrantPinV2, error) {
	return workflow.BoundedWorkflowOperationGrantV2{}, workflow.BoundedWorkflowOperationGrantPinV2{}, ErrDecisionDeliveryThroughReviewPlatformUnavailableV2
}
func (*BoundedWorkflowGrantAuthorizationV2) checkBoundedWorkflowGrantLiveV2(context.Context, *RuntimeHostParallelV2ClaimGate) error {
	return ErrDecisionDeliveryThroughReviewPlatformUnavailableV2
}
func (*BoundedWorkflowGrantAuthorizationV2) consumeBoundedWorkflowGrantV2(context.Context, *RuntimeHostParallelV2ClaimGate, func(context.Context) (workflow.TaskParallelDecisionDeliveryApprovalRequestV3, []workflow.Event, []byte, error), func(context.Context, time.Time, workflow.BoundedWorkflowOperationGrantEventV2) error) error {
	return ErrDecisionDeliveryThroughReviewPlatformUnavailableV2
}
func (*BoundedWorkflowGrantAuthorizationV2) checkBoundedWorkflowGrantBeforeCoreV2(context.Context, *RuntimeHostParallelV2ClaimGate, workflow.TaskParallelDecisionDeliveryApprovalPayloadV3, workflow.BoundedWorkflowOperationGrantEventV2) error {
	return ErrDecisionDeliveryThroughReviewPlatformUnavailableV2
}
func readBoundedWorkflowGrantEvidenceV2(context.Context, string, string, workflow.ID, workflow.BoundedWorkflowOperationGrantPinV2) (workflow.BoundedWorkflowOperationGrantV2, []workflow.BoundedWorkflowOperationGrantEventV2, error) {
	return workflow.BoundedWorkflowOperationGrantV2{}, nil, ErrDecisionDeliveryThroughReviewPlatformUnavailableV2
}
