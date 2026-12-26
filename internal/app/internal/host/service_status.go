// [INPUT]: 精确选择的本机控制身份、工作区和状态目录。
// [OUTPUT]: 已记录的原单任务选择、停止、关闭和范围内监督槽回执；未绑定回执拒绝观察。
// [POS]: 仅只读核对私有文件，不检查存活、不授予执行权限。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package host

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"strconv"

	"github.com/fxbin/cairn/internal/capabilities/task"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

const (
	// runtimeHostControlScopeMax 限定四个监督锚点的本地控制文件大小。
	runtimeHostControlScopeMax = 8192
	// RuntimeHostSupervisedSlotMax 统一监督写入与只读回执的最多槽数。
	RuntimeHostSupervisedSlotMax = 4
	// RuntimeHostSupervisorScopeFile 与 RuntimeHostSupervisorOutcomeFile 固定单次监督控制文件名。
	RuntimeHostSupervisorScopeFile   = "scope.json"
	RuntimeHostSupervisorOutcomeFile = "outcome"
	// runtimeHostOutcomeMax 仅接简短固定词元或进程退出码。
	runtimeHostOutcomeMax = 64
)

// RuntimeHostServiceStatus 是瞬时本地回执观察；无标记不证明进程仍在运行。
// SupervisorExitCode 沿用既有 JSON 字段，记录监督循环返回值，不是关闭回执或外层进程退出码。
type RuntimeHostServiceStatus struct {
	HostID              string                     `json:"host_id"`
	StopRequestRecorded bool                       `json:"stop_request_recorded"`
	CloseRecorded       bool                       `json:"close_recorded"`
	SelectedTask        *RuntimeHostSelectedTask   `json:"selected_task,omitempty"`
	ScopeRecorded       bool                       `json:"scope_recorded"`
	SlotStopSupported   bool                       `json:"slot_stop_supported"`
	SupervisorExitCode  *int                       `json:"supervisor_exit_code,omitempty"`
	Slots               []RuntimeHostServiceSlot   `json:"slots,omitempty"`
	ConditionalStop     RuntimeHostStopObservation `json:"conditional_stop"`
}

// RuntimeHostStopObservation 是现时回执给出的条件停止提示；不签发停止权或证明进程活性。
type RuntimeHostStopObservation struct {
	State        string `json:"state"`
	Slot         int    `json:"slot,omitempty"`
	ExpectedSlot int    `json:"expected_slot,omitempty"`
	Comparison   string `json:"comparison,omitempty"`
}

// RuntimeHostSupervisedAnchor 只保存操作者列出的任务坐标，不代替原 Task/Workflow。
type RuntimeHostSupervisedAnchor struct {
	Task               task.ID `json:"task_id"`
	Revision           uint64  `json:"prepared_revision"`
	Workflow           string  `json:"workflow_id"`
	DefinitionRevision uint64  `json:"definition_revision"`
}

// RuntimeHostServiceSlot 表示监督器是否留下调用意图和窄结果，未记录不作运行推断。
type RuntimeHostServiceSlot struct {
	Index int `json:"index"`
	RuntimeHostSupervisedAnchor
	AttemptRecorded bool   `json:"attempt_recorded"`
	Outcome         string `json:"outcome,omitempty"`
}

// InspectRuntimeHostService 只核对一个既有控制身份的两次有界读取，不打开任务库或加载 Provider。
func InspectRuntimeHostService(ctx context.Context, workspace, state, id string, expectedSlot int) (RuntimeHostServiceStatus, error) {
	if err := ctx.Err(); err != nil {
		return RuntimeHostServiceStatus{}, err
	}
	if !ValidRuntimeHostControlID(id) {
		return RuntimeHostServiceStatus{}, errors.New("invalid host control identifier")
	}
	if expectedSlot < 0 || expectedSlot > RuntimeHostSupervisedSlotMax {
		return RuntimeHostServiceStatus{}, errors.New("invalid expected supervisor slot")
	}
	scope, err := ResolveRuntimeHostControlScope(workspace, state)
	if err != nil {
		return RuntimeHostServiceStatus{}, err
	}
	base, err := scope.OpenRuntimeHostControlBase(false)
	if err != nil {
		return RuntimeHostServiceStatus{}, err
	}
	defer base.Close()
	root, info, err := OpenRuntimeHostPrivateDirectory(base, id)
	if err != nil {
		return RuntimeHostServiceStatus{}, err
	}
	defer root.Close()
	first, err := ReadObservation(root, id)
	if err != nil {
		return RuntimeHostServiceStatus{}, err
	}
	gate := false
	if first.SlotStopSupported {
		gate, err = ReadRuntimeHostMarker(root, HostControlDispatchLock)
		if err != nil {
			return RuntimeHostServiceStatus{}, err
		}
	}
	if err := ctx.Err(); err != nil {
		return RuntimeHostServiceStatus{}, err
	}
	second, err := ReadObservation(root, id)
	if err != nil {
		return RuntimeHostServiceStatus{}, err
	}
	if gate {
		gate, err = ReadRuntimeHostMarker(root, HostControlDispatchLock)
		if err != nil {
			return RuntimeHostServiceStatus{}, err
		}
	}
	reopened, err := scope.OpenRuntimeHostControlBase(false)
	if err != nil {
		return RuntimeHostServiceStatus{}, err
	}
	defer reopened.Close()
	current, err := reopened.Lstat(id)
	if err != nil || !current.IsDir() || current.Mode().Perm() != 0700 || !os.SameFile(info, current) ||
		!scope.RuntimeHostWorkspaceUnchanged() || !reflect.DeepEqual(first, second) {
		return RuntimeHostServiceStatus{}, errors.New("host control changed during read; inspect again")
	}
	second.ConditionalStop = observeRuntimeHostStop(second, gate, expectedSlot)
	return second, ctx.Err()
}

// observeRuntimeHostStop 从已核回执区分旧槽、当前记录和没有可比较槽；本结果不是停止承诺。
func observeRuntimeHostStop(view RuntimeHostServiceStatus, gate bool, expected int) RuntimeHostStopObservation {
	observed := RuntimeHostStopObservation{ExpectedSlot: expected}
	switch {
	case view.CloseRecorded || view.SupervisorExitCode != nil:
		observed.State = "closure_or_exit_recorded"
	case view.StopRequestRecorded:
		observed.State = "stop_request_recorded"
	case !view.SlotStopSupported:
		observed.State = "unsupported"
	case !gate:
		observed.State = "dispatch_gate_not_observed"
	default:
		observed.State = "no_slot_awaiting_outcome_observed"
		for _, slot := range view.Slots {
			if hostServiceSlotAwaitingOutcome(view, slot.Index) {
				observed.State, observed.Slot = "slot_awaiting_outcome", slot.Index
				break
			}
			if slot.Outcome == "requires_readback" {
				observed.State = "requires_readback"
				break
			}
		}
	}
	if expected > 0 {
		switch observed.Slot {
		case 0:
			observed.Comparison = "not_comparable"
		case expected:
			observed.Comparison = "matches_observed_slot"
		default:
			observed.Comparison = "different_observed_slot"
		}
	}
	return observed
}

// ReadObservation 仅在状态查询合入单任务选择，不改变停止请求使用的原控制回执。
func ReadObservation(root *os.Root, id string) (RuntimeHostServiceStatus, error) {
	view, err := readHostServiceStatus(root, id)
	if err != nil {
		return RuntimeHostServiceStatus{}, err
	}
	view.SelectedTask, err = ReadSelection(root, id)
	if err != nil {
		return RuntimeHostServiceStatus{}, err
	}
	if view.SelectedTask != nil && view.ScopeRecorded {
		return RuntimeHostServiceStatus{}, errors.New("mixed single-task and supervisor host receipts")
	}
	// 监督回执只能属于本次观察的冻结槽范围，不读取范围外对象的内容。
	outside := make([]string, 0, 2+2*RuntimeHostSupervisedSlotMax)
	if !view.ScopeRecorded {
		outside = append(outside, RuntimeHostSlotStopMarker, RuntimeHostSupervisorOutcomeFile)
	}
	for i := len(view.Slots) + 1; i <= RuntimeHostSupervisedSlotMax; i++ {
		name := fmt.Sprintf("slot-%02d", i)
		outside = append(outside, name+".attempting", name+".outcome")
	}
	for _, name := range outside {
		if _, err := root.Lstat(name); err == nil {
			if !view.ScopeRecorded {
				// 初始化可能刚刚记录清单；本次观察不可用，不推断持久损坏。
				if _, scopeErr := root.Lstat(RuntimeHostSupervisorScopeFile); scopeErr == nil {
					return RuntimeHostServiceStatus{}, errors.New("host control changed during read; inspect again")
				} else if !errors.Is(scopeErr, os.ErrNotExist) {
					return RuntimeHostServiceStatus{}, scopeErr
				}
			}
			return RuntimeHostServiceStatus{}, errors.New("supervisor receipt not bound to observed scope; inspect again")
		} else if !errors.Is(err, os.ErrNotExist) {
			return RuntimeHostServiceStatus{}, err
		}
	}
	return view, nil
}

// readHostServiceStatus 核对回执的固定形状与前缀，不推断正在运行或已验收。
func readHostServiceStatus(root *os.Root, id string) (RuntimeHostServiceStatus, error) {
	view := RuntimeHostServiceStatus{HostID: id}
	var err error
	if view.StopRequestRecorded, err = ReadRuntimeHostMarker(root, RuntimeHostCancelMarker); err != nil {
		return RuntimeHostServiceStatus{}, err
	}
	if view.CloseRecorded, err = ReadRuntimeHostMarker(root, RuntimeHostClosedMarker); err != nil {
		return RuntimeHostServiceStatus{}, err
	}
	body, err := ReadReceipt(root, RuntimeHostSupervisorScopeFile, runtimeHostControlScopeMax)
	if err != nil {
		return RuntimeHostServiceStatus{}, err
	}
	// 旧单任务宿主没有监督清单；不把缺失解释为运行进度。
	if body == nil {
		return view, nil
	}
	var anchors []RuntimeHostSupervisedAnchor
	if json.Unmarshal(body, &anchors) != nil || len(anchors) == 0 || len(anchors) > RuntimeHostSupervisedSlotMax {
		return RuntimeHostServiceStatus{}, errors.New("invalid supervisor scope receipt")
	}
	canonical, err := json.Marshal(anchors)
	if err != nil || !bytes.Equal(canonical, body) {
		return RuntimeHostServiceStatus{}, errors.New("invalid supervisor scope shape")
	}
	view.ScopeRecorded = true
	view.SlotStopSupported, err = ReadRuntimeHostMarker(root, RuntimeHostSlotStopMarker)
	if err != nil {
		return RuntimeHostServiceStatus{}, err
	}
	afterStop := false
	successful := 0
	seenTask := make(map[task.ID]bool, len(anchors))
	seenWorkflow := make(map[string]bool, len(anchors))
	for i, anchor := range anchors {
		if !workflow.DefinitionID(anchor.Task).Valid() || !workflow.DefinitionID(anchor.Workflow).Valid() ||
			anchor.Revision == 0 || anchor.DefinitionRevision == 0 || seenTask[anchor.Task] || seenWorkflow[anchor.Workflow] {
			return RuntimeHostServiceStatus{}, errors.New("invalid or repeated supervisor slot identity")
		}
		seenTask[anchor.Task], seenWorkflow[anchor.Workflow] = true, true
		name := fmt.Sprintf("slot-%02d", i+1)
		attempt, err := ReadRuntimeHostMarker(root, name+".attempting")
		if err != nil {
			return RuntimeHostServiceStatus{}, err
		}
		result, err := ReadReceipt(root, name+".outcome", runtimeHostOutcomeMax)
		if err != nil {
			return RuntimeHostServiceStatus{}, err
		}
		slot := RuntimeHostServiceSlot{Index: i + 1, RuntimeHostSupervisedAnchor: anchor, AttemptRecorded: attempt}
		if (result != nil && !attempt) || (attempt && afterStop) {
			return RuntimeHostServiceStatus{}, errors.New("supervisor receipts do not form an observed prefix")
		}
		switch string(result) {
		case "waiting_human\n", "completed\n":
			successful++
			slot.Outcome = string(result[:len(result)-1])
		case "requires_readback\n":
			slot.Outcome = "requires_readback"
			afterStop = true
		case "":
			if result != nil {
				return RuntimeHostServiceStatus{}, errors.New("supervisor slot result incomplete; inspect again")
			}
			afterStop = true
		default:
			return RuntimeHostServiceStatus{}, errors.New("invalid supervisor slot result")
		}
		view.Slots = append(view.Slots, slot)
	}
	result, err := ReadReceipt(root, RuntimeHostSupervisorOutcomeFile, runtimeHostOutcomeMax)
	if err != nil {
		return RuntimeHostServiceStatus{}, err
	}
	if result != nil {
		code, err := strconv.Atoi(string(bytes.TrimSuffix(result, []byte{'\n'})))
		if err != nil || code < 0 || code == 1 || code > 8 || string(result) != strconv.Itoa(code)+"\n" ||
			code == 0 && successful != len(anchors) {
			return RuntimeHostServiceStatus{}, errors.New("invalid supervisor exit receipt")
		}
		view.SupervisorExitCode = &code
	}
	return view, nil
}

// ReadReceipt 有界读取已在位的私有普通文件；缺失只返回 nil，不创建文件或锁。
func ReadReceipt(root *os.Root, name string, limit int64) ([]byte, error) {
	info, err := root.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Size() < 0 || info.Size() > limit {
		return nil, errors.New("private bounded host control receipt required")
	}
	file, err := OpenReceipt(root, name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return nil, errors.New("host control receipt changed")
	}
	body, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, err
	}
	after, err := root.Lstat(name)
	if err != nil || !os.SameFile(info, after) || after.Mode() != info.Mode() ||
		int64(len(body)) != info.Size() || after.Size() != info.Size() || !after.ModTime().Equal(info.ModTime()) {
		return nil, errors.New("host control receipt changed")
	}
	return body, nil
}
