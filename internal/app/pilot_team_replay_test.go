//go:build darwin || linux

// [INPUT]: 明确合成夹具、独立目录、私有 SSE 响应端和明确审阅函数。
// [OUTPUT]: 合成团队离线驱动与原十五槽回执冷读。
// [POS]: 仅测试构建的离线合同验证；不连接 Provider、不读取凭据、不授予真实模型或任务权限。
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
	"path/filepath"
	"sync"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/runtime/tools"
)

// runDynamicTeamTransportOfflineV1 是私有合成验收入口；源只能是固定公开夹具，全部调用经 SSE 内存响应。
func runDynamicTeamTransportOfflineV1(ctx context.Context, req SyntheticAgentTeamRequestV1, reply teamTransportReplyV1, confirm teamTransportReviewV1) (_ teamTransportResultV1, err error) {
	var result teamTransportResultV1
	if reply == nil || confirm == nil || req.Intent != teamTransportIntentV1 {
		return result, workflow.ErrConflict
	}
	cfg, err := teamTransportConfigV1()
	if err != nil {
		return result, err
	}
	pins, err := syntheticTeamPinsV1(req)
	if err != nil {
		return result, err
	}
	ws, hash, err := workspaceFor(req.Workspace, cfg)
	if err != nil {
		return result, err
	}
	lock, err := acquireWorkspaceLock(req.StateDir, hash)
	if err != nil {
		return result, err
	}
	defer func() { err = errors.Join(err, lock.Release()) }()
	baseline, err := ws.ObservationView(nil).CheckProjectedGitBaseline(ctx, req.Base)
	if err != nil || baseline.Files != 1 || baseline.Omitted != 0 || baseline.Bytes != int64(len(teamTransportFixtureV1)) {
		return result, workflow.ErrConflict
	}
	src, err := os.ReadFile(filepath.Join(req.Workspace, "facts.txt"))
	if err != nil || string(src) != teamTransportFixtureV1 {
		return result, workflow.ErrConflict
	}
	state, err := os.OpenRoot(req.StateDir)
	if err != nil {
		return result, err
	}
	defer state.Close()
	opened, err := state.Stat(".")
	if err != nil {
		return result, err
	}
	currentInfo, err := os.Lstat(req.StateDir)
	if err != nil || !os.SameFile(opened, currentInfo) {
		return result, workflow.ErrConflict
	}
	current, err := syntheticTeamPinsV1(req)
	if err != nil || current != pins {
		return result, workflow.ErrConflict
	}
	name := "dynamic-team-offline-v1-" + req.LaunchID
	if err = syntheticTeamWriteOnceV1(state, name+".claim.json", teamTransportLaunchClaimV1{Request: req, Pins: pins, Baseline: baseline}); err != nil {
		return result, err
	}
	if err = state.Mkdir(name, 0700); err != nil {
		return result, err
	}
	root, err := state.OpenRoot(name)
	if err != nil {
		return result, err
	}
	defer root.Close()
	attemptPath := filepath.Join(req.StateDir, name)
	attemptPin, err := teamTransportOpenedRootPinV1(root, attemptPath)
	if err != nil {
		return result, err
	}
	if err = syntheticTeamWriteOnceV1(root, "attempt.pin.json", attemptPin); err != nil {
		return result, err
	}
	result.Request, result.Baseline = req, baseline
	var views [3]*tools.ProjectedRunView
	defer func() {
		for _, v := range views {
			if v != nil {
				err = errors.Join(err, v.Close())
			}
		}
	}()
	coordinator, err := os.MkdirTemp(req.ViewParent, "coordinator-")
	if err != nil {
		return result, err
	}
	coordinatorPin, err := teamTransportDirectoryPinV1(coordinator)
	if err != nil {
		return result, err
	}
	// 仅清理原始空目录，若路径换成另一实体则保留、失败关闭。
	cleanupCoordinator := func() error {
		current, err := teamTransportDirectoryPinV1(coordinator)
		if err != nil || current != coordinatorPin {
			return workflow.ErrConflict
		}
		return os.Remove(coordinator)
	}
	defer func() {
		if coordinator != "" {
			err = errors.Join(err, cleanupCoordinator())
		}
	}()
	for i := range views {
		views[i], err = ws.MaterializeProjectedRunView(ctx, req.ViewParent, baseline)
		if err != nil {
			return result, err
		}
	}
	paths := [4]string{coordinator, views[0].Path(), views[1].Path(), views[2].Path()}
	_, profile, err := admissionProfile(cfg)
	if err != nil {
		return result, err
	}
	var portsByRole [4]*teamTransportPortV1
	var infos [4]os.FileInfo
	for i, path := range paths {
		infos[i], err = os.Lstat(path)
		if err != nil {
			return result, err
		}
		for _, prev := range infos[:i] {
			if os.SameFile(prev, infos[i]) {
				return result, workflow.ErrConflict
			}
		}
		stateName := fmt.Sprintf("scope-%d", i)
		if err = root.Mkdir(stateName, 0700); err != nil {
			return result, err
		}
		_, h, e := workspaceFor(path, cfg)
		if e != nil {
			return result, e
		}
		result.Scopes[i] = teamTransportScopeV1{Role: i, Workspace: path, StateDir: filepath.Join(req.StateDir, name, stateName), WorkspaceHash: h, ConfigFingerprint: cfg.Fingerprint(), ProfileFingerprint: profile}
		result.Scopes[i].Baseline = baseline
		result.Scopes[i].WorkspacePin, err = teamTransportDirectoryPinV1(path)
		if err != nil {
			return result, err
		}
		result.Scopes[i].StatePin, err = teamTransportDirectoryPinV1(result.Scopes[i].StateDir)
		if err != nil {
			return result, err
		}
		if err = syntheticTeamWriteOnceV1(root, fmt.Sprintf("scope-%d.plan.json", i), result.Scopes[i]); err != nil {
			return result, err
		}
		portsByRole[i] = &teamTransportPortV1{root: root, role: i, reply: reply, scope: &result.Scopes[i], cfg: cfg, attemptPath: attemptPath, attemptPin: attemptPin}
	}
	for i := range paths {
		if err = teamTransportAdmissionV1(ctx, cfg, &result.Scopes[i], portsByRole[i], confirm); err != nil {
			return result, err
		}
	}
	if err = syntheticTeamWriteOnceV1(root, "scopes.json", result.Scopes); err != nil {
		return result, err
	}
	draft := providerBuilderDrafter{provider: portsByRole[0], model: teamTransportModelV1, instructions: builderAgentDraftInstructions + "\n恰好两个不同 analyse 根、summarize 汇合两根、human 仅依赖 summarize，不排期。"}
	raw, err := draft.DraftWorkflow(ctx, req.Intent)
	if err != nil {
		return result, err
	}
	result.Review, err = syntheticTeamReviewV1(ctx, req, raw)
	if err != nil || result.Review.Baseline != baseline || result.Review.DirectoryPins != pins || !confirm(ctx, "draft", result.Review.Digest) {
		return result, workflow.ErrConflict
	}
	if err = syntheticTeamWriteOnceV1(root, "draft.json", result.Review); err != nil {
		return result, err
	}
	fresh, err := ws.ObservationView(nil).CheckProjectedGitBaseline(ctx, req.Base)
	if err != nil || fresh != baseline {
		return result, workflow.ErrConflict
	}
	for i, p := range portsByRole {
		if _, err = p.checkScope(); err != nil {
			return result, err
		}
		if err = teamTransportCheckAdmissionV1(cfg, result.Scopes[i]); err != nil {
			return result, err
		}
	}
	var wg sync.WaitGroup
	var faults [2]error
	var responses [3]string
	nodes := result.Review.Draft.Draft.Nodes
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			n := nodes[i]
			result.Runs[i], responses[i], faults[i] = teamTransportRunV1(ctx, cfg, result.Scopes[i+1], n.ID, syntheticTeamRootPromptV1(n.Goal), syntheticTeamSessionV1(result.Review.Digest, n.ID), portsByRole[i+1], baseline)
		}(i)
	}
	wg.Wait()
	if err = errors.Join(faults[:]...); err != nil {
		return result, err
	}
	n := nodes[2]
	prompt, err := syntheticTeamReviewerPromptV1(n.Goal, result.Runs, responses)
	if err != nil {
		return result, err
	}
	result.Runs[2], _, err = teamTransportRunV1(ctx, cfg, result.Scopes[3], n.ID, prompt, syntheticTeamSessionV1(result.Review.Digest, n.ID), portsByRole[3], baseline)
	if err != nil {
		return result, err
	}
	currentBase, err := ws.ObservationView(nil).CheckProjectedGitBaseline(ctx, req.Base)
	if err != nil || currentBase != baseline {
		return result, workflow.ErrConflict
	}
	for i, v := range views {
		if err = v.Close(); err != nil {
			return result, err
		}
		views[i] = nil
	}
	if err = cleanupCoordinator(); err != nil {
		return result, err
	}
	coordinator = ""
	result.Slots, err = teamTransportReadSlotsV1(root)
	if err != nil {
		return result, err
	}
	result.State = "waiting_human"
	if err = syntheticTeamWriteOnceV1(root, "result.json", result); err != nil {
		return result, err
	}
	return readDynamicTeamTransportOfflineV1(ctx, req)
}

// teamTransportReadSlotsV1 必须存在十五个完全结算槽，失败或未知不补发；预算按最坏保留额计算。
func teamTransportReadSlotsV1(root *os.Root) (out [15]teamTransportReceiptV1, err error) {
	idx, total := 0, 0
	for r := 0; r < 4; r++ {
		max := 4
		if r == 0 {
			max = 3
		}
		for o := 1; o <= max; o++ {
			var claim, done teamTransportReceiptV1
			name := teamTransportSlotNameV1(r, o)
			if syntheticTeamReadOnceV1(root, name+".claim.json", &claim) != nil || syntheticTeamReadOnceV1(root, name+".settled.json", &done) != nil {
				return out, workflow.ErrConflict
			}
			if claim.Role != r || claim.Ordinal != o || claim.Limit != teamTransportOutputV1 || claim.Started.IsZero() || !claim.Closed.IsZero() || claim.ResponseSHA256 != "" || claim.Usage != 0 || !validIssueDigest(claim.BodySHA256) || !validIssueDigest(claim.ScopeDigest) {
				return out, workflow.ErrConflict
			}
			if done.Role != r || done.Ordinal != o || done.Limit != claim.Limit || done.BodySHA256 != claim.BodySHA256 || done.ScopeDigest != claim.ScopeDigest || done.AdmissionDecision != claim.AdmissionDecision || !done.Started.Equal(claim.Started) || !done.Started.Before(done.Closed) || done.Usage <= 0 || done.Usage > done.Limit || !validIssueDigest(done.ResponseSHA256) {
				return out, workflow.ErrConflict
			}
			out[idx] = done
			idx++
			total += done.Limit
		}
	}
	if idx != teamTransportRequestCapV1 || total > 32768 {
		return out, workflow.ErrConflict
	}
	return out, nil
}

// readDynamicTeamTransportOfflineV1 只重读同一合成领取、证据及实际终态；无重新装配、网络或派发。
func readDynamicTeamTransportOfflineV1(ctx context.Context, req SyntheticAgentTeamRequestV1) (teamTransportResultV1, error) {
	var result teamTransportResultV1
	if syntheticTeamDirectoriesV1(req) != nil {
		return result, workflow.ErrConflict
	}
	state, err := os.OpenRoot(req.StateDir)
	if err != nil {
		return result, err
	}
	defer state.Close()
	name := "dynamic-team-offline-v1-" + req.LaunchID
	var claim teamTransportLaunchClaimV1
	pins, err := syntheticTeamPinsV1(req)
	if err != nil {
		return result, err
	}
	actualStatePin, err := teamTransportOpenedRootPinV1(state, req.StateDir)
	if err != nil || actualStatePin != pins[1] {
		return result, workflow.ErrConflict
	}
	if syntheticTeamReadOnceV1(state, name+".claim.json", &claim) != nil || claim.Request != req || claim.Pins != pins {
		return result, workflow.ErrConflict
	}
	root, err := state.OpenRoot(name)
	if err != nil {
		return result, err
	}
	defer root.Close()
	attemptPath := filepath.Join(req.StateDir, name)
	attemptPin, err := teamTransportOpenedRootPinV1(root, attemptPath)
	if err != nil {
		return result, err
	}
	var frozenAttempt syntheticTeamDirectoryPinV1
	if syntheticTeamReadOnceV1(root, "attempt.pin.json", &frozenAttempt) != nil || frozenAttempt != attemptPin {
		return result, workflow.ErrConflict
	}
	if syntheticTeamReadOnceV1(root, "result.json", &result) != nil || result.Request != req || result.Baseline != claim.Baseline || result.State != "waiting_human" {
		return result, workflow.ErrConflict
	}
	slots, err := teamTransportReadSlotsV1(root)
	if err != nil || slots != result.Slots {
		return result, workflow.ErrConflict
	}
	var scopes [4]teamTransportScopeV1
	if syntheticTeamReadOnceV1(root, "scopes.json", &scopes) != nil || scopes != result.Scopes {
		return result, workflow.ErrConflict
	}
	var stored SyntheticAgentTeamReviewV1
	if syntheticTeamReadOnceV1(root, "draft.json", &stored) != nil || stored.Digest != result.Review.Digest {
		return result, workflow.ErrConflict
	}
	raw, err := json.Marshal(stored.Draft.Draft)
	if err != nil {
		return result, err
	}
	review, err := syntheticTeamReviewV1(ctx, req, raw)
	if err != nil || review.Digest != stored.Digest || review.DirectoryPins != claim.Pins || review.Baseline != result.Baseline {
		return result, workflow.ErrConflict
	}
	// 完整审阅对象必须与重算一致；仅保留旧 Digest 不足以证明其它字段。
	canonical, err := json.Marshal(review)
	if err != nil {
		return result, err
	}
	storedBytes, err := json.Marshal(stored)
	if err != nil || !bytes.Equal(canonical, storedBytes) {
		return result, workflow.ErrConflict
	}
	returnedBytes, err := json.Marshal(result.Review)
	if err != nil || !bytes.Equal(canonical, returnedBytes) {
		return result, workflow.ErrConflict
	}
	cfg, err := teamTransportConfigV1()
	if err != nil {
		return result, err
	}
	_, profile, err := admissionProfile(cfg)
	if err != nil {
		return result, err
	}
	for i, s := range scopes {
		if s.Role != i || s.StateDir != filepath.Join(req.StateDir, name, fmt.Sprintf("scope-%d", i)) || s.ConfigFingerprint != cfg.Fingerprint() || s.ProfileFingerprint != profile || teamTransportCheckAdmissionV1(cfg, s) != nil {
			return result, workflow.ErrConflict
		}
		var frozen teamTransportScopeV1
		if syntheticTeamReadOnceV1(root, fmt.Sprintf("scope-%d.plan.json", i), &frozen) != nil || frozen.Evidence != "" || frozen.Decision != "" || s.Baseline != result.Baseline {
			return result, workflow.ErrConflict
		}
		a, err := teamTransportScopeDigestV1(frozen)
		b, e := teamTransportScopeDigestV1(s)
		if err != nil || e != nil || a != b {
			return result, workflow.ErrConflict
		}
		statePin, err := teamTransportDirectoryPinV1(s.StateDir)
		if err != nil || statePin != s.StatePin {
			return result, workflow.ErrConflict
		}
		if _, err = os.Lstat(s.Workspace); !os.IsNotExist(err) {
			return result, workflow.ErrConflict
		}
		for _, slot := range slots {
			if slot.Role == i {
				if slot.ScopeDigest != a || slot.Ordinal <= 2 && slot.AdmissionDecision != "" || slot.Ordinal > 2 && slot.AdmissionDecision != s.Decision {
					return result, workflow.ErrConflict
				}
			}
		}
		for _, previous := range scopes[:i] {
			if s.WorkspaceHash == previous.WorkspaceHash || s.StateDir == previous.StateDir {
				return result, workflow.ErrConflict
			}
		}
	}
	var responses [3]string
	for i, r := range result.Runs {
		n := review.Draft.Draft.Nodes[i]
		if r.WorkspaceHash != scopes[i+1].WorkspaceHash || r.NodeID != n.ID || r.SessionID != syntheticTeamSessionV1(review.Digest, n.ID) {
			return result, workflow.ErrConflict
		}
		cold, response, e := syntheticTeamColdRunV1(ctx, Service{}, scopes[i+1].StateDir, r.WorkspaceHash, r.NodeID, r.RunID, r.SessionID, cfg.Fingerprint())
		if e != nil || cold != r {
			return result, workflow.ErrConflict
		}
		responses[i] = response
		prompt := syntheticTeamRootPromptV1(n.Goal)
		if i == 2 {
			prompt, e = syntheticTeamReviewerPromptV1(n.Goal, result.Runs, responses)
			if e != nil {
				return result, e
			}
		}
		if r.TaskSHA256 != syntheticTeamHashV1(prompt) {
			return result, workflow.ErrConflict
		}
	}
	currentAttempt, err := teamTransportOpenedRootPinV1(root, attemptPath)
	if err != nil || currentAttempt != attemptPin {
		return result, workflow.ErrConflict
	}
	currentState, err := teamTransportOpenedRootPinV1(state, req.StateDir)
	if err != nil || currentState != actualStatePin {
		return result, workflow.ErrConflict
	}
	return result, nil
}
