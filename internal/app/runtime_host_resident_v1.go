// [INPUT]: 原手动首启的精确任务、配置、工作区和状态范围；已建立的私有宿主控制根。
// [OUTPUT]: 有界启动意图、唯一派发尝试与关闭结果回执，不授予或接管任务。
// [POS]: 居留宿主单次启动的持久事实；原 App 与 Journal 仍负责真正首启及所有副作用。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
)

const (
	residentLaunchReceipt   = "resident-launch-v1.json"
	residentDispatchReceipt = "resident-dispatch-v1.json"
	residentResultReceipt   = "resident-result-v1.json"
	residentReceiptMax      = 1024
)

// ResidentHostLaunchAttempt 仅附着原准备坐标、配置指纹和私有范围摘要；没有批准或执行令牌。
type ResidentHostLaunchAttempt struct {
	Version           int                     `json:"version"`
	HostID            string                  `json:"host_id"`
	Selection         RuntimeHostSelectedTask `json:"selection"`
	ScopeDigest       string                  `json:"scope_digest"`
	ConfigFingerprint string                  `json:"config_fingerprint"`
	MaxModelRequests  uint64                  `json:"max_model_requests"`
	PilotDigest       string                  `json:"pilot_digest,omitempty"`
}

// residentDigest 返回对原规范回执的定长摘要。
func residentDigest(encoded []byte) string {
	return fmt.Sprintf("sha256:%x", sha256.Sum256(encoded))
}

// validResidentDigest 仅接受规范的定长十六进制摘要。
func validResidentDigest(value string) bool {
	if len(value) != 71 || value[:7] != "sha256:" {
		return false
	}
	decoded, err := hex.DecodeString(value[7:])
	return err == nil && len(decoded) == 32 && hex.EncodeToString(decoded) == value[7:]
}

// ResidentHostOriginalDirectories 复核父进程打开的两个目录确为当前审阅捕获的实体。
func (scope RuntimeHostControlScope) ResidentHostOriginalDirectories(workspace, state *os.File) bool {
	if workspace == nil || state == nil || scope.workspaceInfo == nil || scope.stateInfo == nil {
		return false
	}
	w, we := workspace.Stat()
	s, se := state.Stat()
	actual, current, err := resolveRuntimeHostControlDirectory(scope.StateDir)
	return we == nil && se == nil && w.IsDir() && s.IsDir() && os.SameFile(scope.workspaceInfo, w) && os.SameFile(scope.stateInfo, s) &&
		err == nil && actual == scope.StateDir && os.SameFile(scope.stateInfo, current) && scope.RuntimeHostWorkspaceUnchanged()
}

// PreviewResidentHostLaunch 在父子两端重新复核原手动首启，返回不可变的窄启动意图。
func (service Service) PreviewResidentHostLaunch(ctx context.Context, scope TaskScope, control RuntimeHostControlScope, hostID string, selection RuntimeHostSelectedTask) (ResidentHostLaunchAttempt, error) {
	if err := rejectResidentMiniMaxControlV1(scope.StateDir); err != nil {
		return ResidentHostLaunchAttempt{}, err
	}
	return service.previewResidentHostLaunch(ctx, scope, control, hostID, selection)
}
func (service Service) previewResidentHostLaunch(ctx context.Context, scope TaskScope, control RuntimeHostControlScope, hostID string, selection RuntimeHostSelectedTask) (ResidentHostLaunchAttempt, error) {
	if scope.Workspace != control.Workspace || scope.StateDir != control.StateDir || !control.RuntimeHostWorkspaceUnchanged() || !ValidRuntimeHostControlID(hostID) || !validRuntimeHostSelection(selection) {
		return ResidentHostLaunchAttempt{}, ErrTaskConflict
	}
	limit, err := service.PreviewManualHostPreparedTask(ctx, scope, RuntimeHostSupervisedAnchor(selection))
	if err != nil {
		return ResidentHostLaunchAttempt{}, err
	}
	if limit == 0 {
		return ResidentHostLaunchAttempt{}, ErrTaskTransition
	}
	return ResidentHostLaunchAttempt{
		Version: 1, HostID: hostID, Selection: selection,
		ScopeDigest:       residentDigest([]byte("cairn-resident-scope-v1\x00" + control.Workspace + "\x00" + control.StateDir)),
		ConfigFingerprint: scope.Config.Fingerprint(), MaxModelRequests: limit,
	}, nil
}

// residentAttemptBytes 验证原坐标和所有冻结摘要，仅返回规范、有界回执。
func residentAttemptBytes(attempt ResidentHostLaunchAttempt) ([]byte, error) {
	if attempt.Version != 1 || !ValidRuntimeHostControlID(attempt.HostID) || !validRuntimeHostSelection(attempt.Selection) ||
		!validResidentDigest(attempt.ScopeDigest) || !validResidentDigest(attempt.ConfigFingerprint) || attempt.MaxModelRequests == 0 || (attempt.PilotDigest != "" && (!validResidentDigest(attempt.PilotDigest) || attempt.MaxModelRequests != residentMiniMaxRequestCapV1)) {
		return nil, errors.New("invalid resident launch attempt")
	}
	body, err := json.Marshal(attempt)
	if err != nil || len(body) > residentReceiptMax {
		return nil, errors.New("resident launch attempt exceeds boundary")
	}
	return body, nil
}

// ResidentHostLaunchDigest 为握手和冷读生成相同的启动回执摘要。
func ResidentHostLaunchDigest(attempt ResidentHostLaunchAttempt) (string, error) {
	body, err := residentAttemptBytes(attempt)
	if err != nil {
		return "", err
	}
	return residentDigest(body), nil
}

// writeResidentReceipt 独占写入并同步文件和目录；不覆盖未知或历史结果。
func writeResidentReceipt(root *os.Root, name string, body []byte) error {
	file, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	n, err := file.Write(body)
	if err == nil && n != len(body) {
		err = errors.New("incomplete resident receipt")
	}
	if err = errors.Join(err, file.Sync(), file.Close()); err != nil {
		return err
	}
	dir, err := root.Open(".")
	if err != nil {
		return err
	}
	return errors.Join(dir.Sync(), dir.Close())
}

// WriteResidentHostLaunchAttempt 保存从未使用过的宿主意图，必须核对原宿主选择。
func WriteResidentHostLaunchAttempt(root *os.Root, attempt ResidentHostLaunchAttempt) (string, error) {
	body, err := residentAttemptBytes(attempt)
	if err != nil {
		return "", err
	}
	selection, err := readRuntimeHostSelection(root, attempt.HostID)
	if err != nil || selection == nil || *selection != attempt.Selection {
		return "", errors.New("resident launch selection changed")
	}
	if err := writeResidentReceipt(root, residentLaunchReceipt, body); err != nil {
		return "", err
	}
	return residentDigest(body), nil
}

// ReadResidentHostLaunchAttempt 再核对规范原始意图和原选择；缺失或损坏不补造。
func ReadResidentHostLaunchAttempt(root *os.Root, expected ResidentHostLaunchAttempt) (string, error) {
	want, err := residentAttemptBytes(expected)
	if err != nil {
		return "", err
	}
	body, err := readHostReceipt(root, residentLaunchReceipt, residentReceiptMax)
	if err != nil || !bytes.Equal(body, want) {
		return "", errors.New("resident launch receipt changed")
	}
	selection, err := readRuntimeHostSelection(root, expected.HostID)
	if err != nil || selection == nil || *selection != expected.Selection {
		return "", errors.New("resident launch selection changed")
	}
	return residentDigest(body), nil
}

// residentSelectionClaimName 由原任务坐标派生稳定的同范围派发槽；新宿主或配置不重置它。
func residentSelectionClaimName(selection RuntimeHostSelectedTask) string {
	body, _ := json.Marshal(selection)
	return fmt.Sprintf("resident-selection-%x.v1", sha256.Sum256(body))
}

// RequireResidentHostUnclaimed 在物理 lease 内预检原任务坐标仍可首次登记。
// 存在、损坏或无法观察的槽均不产生新宿主记录；该只读检查不替代后续独占写入。
func RequireResidentHostUnclaimed(base *os.Root, selection RuntimeHostSelectedTask) error {
	if base == nil || !validRuntimeHostSelection(selection) {
		return errors.New("resident selection unavailable")
	}
	if _, err := base.Lstat(residentSelectionClaimName(selection)); !errors.Is(err, os.ErrNotExist) {
		return errors.New("resident selection already claimed or unknown")
	}
	return nil
}

// RecordResidentHostDispatch 在确切 GO 后先独占烧录范围内的原任务坐标，再登记本宿主尝试。
// 即使后续文件写入或 ACK 失败也不删除槽，不以新宿主绕过未知结果。
func RecordResidentHostDispatch(base, root *os.Root, attempt ResidentHostLaunchAttempt, digest string) error {
	read, err := ReadResidentHostLaunchAttempt(root, attempt)
	if err != nil || read != digest {
		return errors.New("resident launch receipt mismatch")
	}
	if err := writeResidentReceipt(base, residentSelectionClaimName(attempt.Selection), []byte(digest)); err != nil {
		return err
	}
	return writeResidentReceipt(root, residentDispatchReceipt, []byte(digest))
}

// VerifyResidentHostDispatch 重读范围内的唯一槽与原宿主尝试，任何读回差异均拒绝继续。
func VerifyResidentHostDispatch(base, root *os.Root, attempt ResidentHostLaunchAttempt, digest string) error {
	read, err := ReadResidentHostLaunchAttempt(root, attempt)
	global, globalErr := readHostReceipt(base, residentSelectionClaimName(attempt.Selection), residentReceiptMax)
	local, localErr := readHostReceipt(root, residentDispatchReceipt, residentReceiptMax)
	if err != nil || globalErr != nil || localErr != nil || read != digest || string(global) != digest || string(local) != digest {
		return errors.New("resident dispatch receipt mismatch")
	}
	return nil
}

// residentHostResult 表示启动执行器已经返回，不等同于 Task 或 Goal 已验收。
type residentHostResult struct {
	AttemptDigest string `json:"attempt_digest"`
	ExitCode      int    `json:"exit_code"`
}

// WriteResidentHostResult 仅在同一派发意图仍存在时记录执行器返回；不回填未知结果。
func WriteResidentHostResult(base, root *os.Root, attempt ResidentHostLaunchAttempt, digest string, code int) error {
	if err := VerifyResidentHostDispatch(base, root, attempt, digest); err != nil || code < 0 || code > 8 {
		return errors.New("resident result source mismatch")
	}
	body, err := json.Marshal(residentHostResult{AttemptDigest: digest, ExitCode: code})
	if err != nil {
		return err
	}
	return writeResidentReceipt(root, residentResultReceipt, body)
}
