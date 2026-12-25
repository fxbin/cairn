//go:build darwin || linux

// [INPUT]: 已持原工作区租约的双验证专属历史库及独立选择的新启动身份。
// [OUTPUT]: 全部旧领取与精确两份真实终态都已冷核，或拒绝新的领取。
// [POS]: 否定式准入；未知、未决、撤销或超限均阻断，不推断活性、恢复或授权。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/cairn/internal/capabilities/workflow/storage/sqlite"
)

// projectVerificationPairReservationsAvailable 在原工作区租约内核对专属库全部历史。
// 同一个 launch 永不再领；不同 launch 也必须确认所有旧领取均有独立真实终态及原制品。
// 这既不批准新命令，也不认领或回收旧容器。调用方仍须执行原审批、锁和唯一领取。
func projectVerificationPairReservationsAvailable(ctx context.Context, store *workflowsqlite.ScheduleContinuationStore, scope TaskScope, hash, stateHash, launchID string) error {
	if scope.StateDir == "" || !projectVerificationPairReviewDigestPin(hash) ||
		!projectVerificationPairReviewDigestPin(stateHash) || !workflow.DefinitionID(launchID).Valid() {
		return ErrTaskConflict
	}
	records, err := store.ReadProjectVerificationPairReservationSnapshotV1(ctx)
	if err != nil {
		return err
	}
	if err := projectVerificationPairEmptyHistoryArtifactAbsentV1(scope, hash, records); err != nil {
		return err
	}
	reader := projectVerificationPairReviewPrivateReader{scope: scope, hash: hash}
	if err := validateProjectVerificationPairReservationSnapshotV1(ctx, reader, hash, stateHash, launchID, records); err != nil {
		return err
	}
	// 租约内复读同一完整索引；旧制品核验期间若观察到记录变化，也不放行。
	confirmed, err := store.ReadProjectVerificationPairReservationSnapshotV1(ctx)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(records, confirmed) {
		return ErrTaskConflict
	}
	if err := projectVerificationPairEmptyHistoryArtifactAbsentV1(scope, hash, confirmed); err != nil {
		return err
	}
	return ctx.Err()
}

// projectVerificationPairEmptyHistoryArtifactAbsentV1 禁止空索引与残存制品混合被当作新状态。
// 仅明确不存在的制品根可接受；已有空目录、链接、权限错误或其它未知都拒绝，不回收。
func projectVerificationPairEmptyHistoryArtifactAbsentV1(scope TaskScope, hash string, records map[string]workflowsqlite.ScheduleContinuationRecord) error {
	if len(records) == 0 {
		if _, err := os.Lstat(projectVerificationPairArtifactRoot(scope, hash)); !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("%w: empty project verification pair history has unconfirmed artifact root", ErrStateCorrupt)
		}
	}
	return nil
}

// validateProjectVerificationPairReservationSnapshotV1 不接受孤立终态、未知键或不完整历史。
// 使用原冷审阅唯一完整验证器核对历史制品，不要求旧 Task 仍处于同一修订。
func validateProjectVerificationPairReservationSnapshotV1(ctx context.Context, reader projectVerificationPairReviewReader, hash, stateHash, launchID string, records map[string]workflowsqlite.ScheduleContinuationRecord) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if reader == nil || !projectVerificationPairReviewDigestPin(hash) || !projectVerificationPairReviewDigestPin(stateHash) ||
		!workflow.DefinitionID(launchID).Valid() {
		return ErrTaskConflict
	}
	// 一次新领取必须同时预留 start/result 两个原记录槽；容量不足也不丢弃旧证据。
	if len(records) > workflowsqlite.ProjectVerificationPairReservationRecordLimit-2 {
		return fmt.Errorf("%w: project verification pair reservation history lacks two free record slots", ErrTaskConflict)
	}
	launches := make(map[string]bool)
	for key := range records {
		prefix, id, ok := strings.Cut(key, ":")
		if !ok || (prefix != "start" && prefix != "result") || !workflow.DefinitionID(id).Valid() {
			return ErrStateCorrupt
		}
		if id == launchID {
			return fmt.Errorf("%w: project verification pair launch already recorded; never retry", ErrTaskConflict)
		}
		launches[id] = true
	}
	ids := make([]string, 0, len(launches))
	for id := range launches {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	containers := make(map[string]bool, len(records))
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return err
		}
		start, startFound := records["start:"+id]
		_, terminalFound := records["result:"+id]
		if !startFound {
			return ErrStateCorrupt
		}
		if !terminalFound {
			return fmt.Errorf("%w: prior project verification pair unresolved; never retry under a new launch identifier", ErrTaskUnverified)
		}
		claim, err := decodeProjectVerificationPairReviewRecord[ProjectVerificationPairClaim](start, projectVerificationPairReviewClaimDomain)
		if err != nil || claim.Version != workflow.ProjectVerificationPairVersionV1 || claim.LaunchID != id ||
			claim.WorkspaceHash != hash || claim.StateScopeHash != stateHash || claim.Definition.Validate() != nil {
			return ErrStateCorrupt
		}
		// 只从原规范计划制品取 criterion，而不是接受新启动请求或孤立终态的选择。
		raw, err := projectVerificationPairReviewRef(reader, claim.PlanRef, "application/json", workflow.ProjectVerificationPairMaxPlanBytesV1, false)
		if err != nil {
			return err
		}
		plan, err := workflow.DecodeProjectVerificationPairPlanV1(raw)
		if err != nil || plan.LaunchID != id {
			return ErrStateCorrupt
		}
		request := ProjectVerificationPairReviewRequest{LaunchID: id, ExpectedPlanDigest: claim.PlanDigest, CriterionID: plan.CriterionID}
		evidence, err := readProjectVerificationPairReviewEvidence(reader, request, hash, stateHash, records)
		if err != nil {
			return err
		}
		// 原输出内容可以相同；同一实际容器身份不能结算不同历史领取。
		for _, cmd := range evidence.results {
			if containers[cmd.Receipt.ContainerID] {
				return ErrStateCorrupt
			}
			containers[cmd.Receipt.ContainerID] = true
		}
	}
	return ctx.Err()
}
