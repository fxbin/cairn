// [INPUT]: 一次由操作者显式选择的单任务宿主控制身份及原任务、工作流修订。
// [OUTPUT]: 与本次宿主绑定的私有选择记录；不证明任务已准备、启动或完成。
// [POS]: 只供前台单任务入口登记及状态冷查，不进入停止、准入或执行路径。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package host

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"

	"github.com/fxbin/cairn/internal/capabilities/task"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

const (
	// SelectionFile 是已有的私有控制目录内的单任务选择记录名。
	SelectionFile = "selected-task.json"
	// runtimeHostSelectionMax 限制两个任务锚点标识、修订与控制标识的记录体。
	runtimeHostSelectionMax = 512
)

// RuntimeHostSelectedTask 是原命令选择的两个坐标，不是存活、尝试或验收依据。
type RuntimeHostSelectedTask struct {
	Task               task.ID `json:"task_id"`
	Revision           uint64  `json:"prepared_revision"`
	Workflow           string  `json:"workflow_id"`
	DefinitionRevision uint64  `json:"definition_revision"`
}

// runtimeHostSelectionReceipt 将选择附在原宿主身份上，不复制任务或配置内容。
type runtimeHostSelectionReceipt struct {
	HostID string `json:"host_id"`
	RuntimeHostSelectedTask
}

// ValidSelection 复用原首启标识约束，不检查或改变任务准入。
func ValidSelection(selection RuntimeHostSelectedTask) bool {
	return workflow.DefinitionID(selection.Task).Valid() && workflow.DefinitionID(selection.Workflow).Valid() &&
		selection.Revision != 0 && selection.DefinitionRevision != 0
}

// WriteRuntimeHostSelection 在原私有目录内独占登记已选择坐标；写入完成后调用方才能公布控制标识。
func WriteRuntimeHostSelection(root *os.Root, hostID string, selection RuntimeHostSelectedTask) error {
	if !ValidRuntimeHostControlID(hostID) || !ValidSelection(selection) {
		return errors.New("invalid single-task host selection")
	}
	body, err := json.Marshal(runtimeHostSelectionReceipt{HostID: hostID, RuntimeHostSelectedTask: selection})
	if err != nil {
		return err
	}
	file, err := root.OpenFile(SelectionFile, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, writeErr := file.Write(body)
	return errors.Join(writeErr, file.Sync(), file.Close())
}

// ReadSelection 冷读原选择；旧记录没有选择，畸形或身份不符时不投影。
func ReadSelection(root *os.Root, hostID string) (*RuntimeHostSelectedTask, error) {
	body, err := ReadReceipt(root, SelectionFile, runtimeHostSelectionMax)
	if err != nil || body == nil {
		return nil, err
	}
	var receipt runtimeHostSelectionReceipt
	if json.Unmarshal(body, &receipt) != nil || receipt.HostID != hostID ||
		!ValidSelection(receipt.RuntimeHostSelectedTask) {
		return nil, errors.New("invalid single-task host selection receipt")
	}
	canonical, err := json.Marshal(receipt)
	if err != nil || !bytes.Equal(canonical, body) {
		return nil, errors.New("invalid single-task host selection receipt shape")
	}
	return &receipt.RuntimeHostSelectedTask, nil
}
