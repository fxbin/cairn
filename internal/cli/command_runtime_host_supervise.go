// [INPUT]: 操作者通过参数明确列出的有限个原任务、准备修订、精确工作流和定义修订。
// [OUTPUT]: 整批只读预检的逐项请求上限或全部受阻槽位，亦可输出同进程顺序首启的有界回执。
// [POS]: 不读取任务文件夹，不长期排队、补跑、接管、安装或自动启动。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/fxbin/cairn/internal/app"
)

const (
	// hostSuperviseLimit 仅接有限个一次性原任务，不作为长期队列。
	hostSuperviseLimit = app.RuntimeHostSupervisedSlotMax
	// hostSuperviseDefault 与上限约束这个进程，不改变单任务配额。
	hostSuperviseDefault = 30 * time.Minute
	hostSuperviseMax     = 2 * time.Hour
	// hostDispatchLock 是监督器下一项入场与停止请求共同使用的私有锁。
	hostDispatchLock = app.HostControlDispatchLock
)

// hostSuperviseEntry 仅有原任务身份，不保存任务正文、模型输出或执行授权。
type hostSuperviseEntry app.RuntimeHostSupervisedAnchor

// runtimeHostSupervise 仅从显式参数加载一次固定清单；先整体复核再逐项首启。
func (command Command) runtimeHostSupervise(ctx context.Context, args []string) int {
	const label = "runtime-host service supervise"
	flags := command.appFlags(label, "--workspace <path> --state-dir <path> --task <id:rev:workflow:def-rev> ... [--timeout <duration>] [--check-only]")
	checkOnly := flags.Bool("check-only", false, "inspect all bindings and admission offline; do not start a host or task")
	timeout := flags.Duration("timeout", hostSuperviseDefault, "wall-clock limit for this one supervisor pass")
	var entries []hostSuperviseEntry
	flags.Func("task", "exact existing prepared binding, repeated in intended order (1–4)", func(raw string) error {
		entry, err := parseHostSuperviseEntry(raw)
		if err != nil {
			return err
		}
		if len(entries) == hostSuperviseLimit {
			return errors.New("at most four prepared tasks are accepted")
		}
		for _, prior := range entries {
			if entry.Task == prior.Task || entry.Workflow == prior.Workflow {
				return errors.New("duplicate prepared task or workflow")
			}
		}
		entries = append(entries, entry)
		return nil
	})
	if !flags.parse(args, 0) {
		return ExitUsage
	}
	if flags.workspace == "" || flags.stateDir == "" || flags.jsonOutput || len(entries) == 0 ||
		*timeout <= 0 || *timeout > hostSuperviseMax {
		flags.Usage()
		return ExitUsage
	}
	loadScope, err := pinRuntimeHostAttendScope(flags)
	if err != nil {
		fmt.Fprintf(command.Stderr, "%s: %q\n", label, err)
		return ExitUsage
	}
	initial, err := loadScope()
	if err != nil {
		fmt.Fprintln(command.Stderr, label+": scope unavailable")
		return ExitUsage
	}
	passCtx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()
	if *checkOnly {
		return command.reportHostSupervisorPreflight(passCtx, label, initial, entries)
	}
	for _, entry := range entries {
		view, err := command.Service.GetTask(passCtx, initial, entry.Task)
		if err != nil || !entry.matches(view, initial) {
			fmt.Fprintf(command.Stderr, "%s: task %s has no exact unused limited prepared binding\n", label, entry.Task)
			return ExitDenied
		}
	}
	return command.withRuntimeHostControl(passCtx, label, initial, func(root *os.Root) error {
		if err := app.WriteRuntimeHostMarker(root, hostDispatchLock); err != nil {
			return err
		}
		body, err := json.Marshal(entries)
		if err != nil {
			return err
		}
		if err := writeHostSupervisorReceipt(root, app.RuntimeHostSupervisorScopeFile, body); err != nil {
			return err
		}
		return app.WriteRuntimeHostMarker(root, app.RuntimeHostSlotStopMarker)
	}, func(runCtx context.Context, _ app.TaskScope, root *os.Root) int {
		code := command.driveHostSupervisor(runCtx, label, root, loadScope, entries)
		outcome := []byte(strconv.Itoa(code) + "\n")
		if err := writeHostSupervisorReceipt(root, app.RuntimeHostSupervisorOutcomeFile, outcome); err != nil && code == ExitOK {
			return ExitFailed
		}
		return code
	})
}

// parseHostSuperviseEntry 接受一个完整锚点，不接受正文、路径或省略版本的缩写。
func parseHostSuperviseEntry(raw string) (hostSuperviseEntry, error) {
	parts := strings.Split(raw, ":")
	if len(parts) == 4 && app.WorkflowDefinitionID(parts[0]).Valid() && app.WorkflowDefinitionID(parts[2]).Valid() {
		revision, err := strconv.ParseUint(parts[1], 10, 64)
		definition, defErr := strconv.ParseUint(parts[3], 10, 64)
		if err == nil && defErr == nil && revision > 0 && definition > 0 &&
			strconv.FormatUint(revision, 10) == parts[1] && strconv.FormatUint(definition, 10) == parts[3] {
			return hostSuperviseEntry{Task: app.TaskID(parts[0]), Revision: revision, Workflow: parts[2], DefinitionRevision: definition}, nil
		}
	}
	return hostSuperviseEntry{}, errors.New("expected task-id:prepared-revision:workflow-id:definition-revision")
}

// matches 只做整批预查；真正首启仍由 App 在原锁内复查，不用这份视图授权。
func (entry hostSuperviseEntry) matches(view app.TaskView, scope app.TaskScope) bool {
	b := view.WorkflowBinding
	return view.ID == entry.Task && view.Revision == entry.Revision && string(view.State) == "active" &&
		len(view.Assignments) == 0 && b != nil && !b.Attached && b.ReviewedPlanDigest != "" &&
		b.MaxModelRequests > 0 && b.RecurringSeriesID == "" && b.WorkflowID == entry.Workflow &&
		b.DefinitionRevision == entry.DefinitionRevision && b.ConfigFingerprint == scope.Config.Fingerprint()
}

// reportHostSupervisorPreflight 只读核对固定清单，集中指出受阻项；整批通过才报告上限。
func (command Command) reportHostSupervisorPreflight(ctx context.Context, label string, scope app.TaskScope, entries []hostSuperviseEntry) int {
	budgets := make([]uint64, len(entries))
	blocked := 0
	for i, entry := range entries {
		budget, err := command.Service.PreviewManualHostPreparedTask(ctx, scope, app.RuntimeHostSupervisedAnchor(entry))
		if ctx.Err() != nil {
			return ExitCancelled
		}
		if err != nil {
			blocked++
			hint := "check the prepared binding, unused workflow and local provider admission"
			if errors.Is(err, app.ErrTaskConflict) {
				hint = "compare the task revision and workflow binding with the original records"
			} else if errors.Is(err, app.ErrConfigDrift) {
				hint = "compare the current configuration with the frozen binding"
			}
			if _, writeErr := fmt.Fprintf(command.Stderr, "%s: slot %d task %s failed preflight: %s; inspect with cairn task get %s using the same --workspace, --state-dir and config\n", label, i+1, entry.Task, hint, entry.Task); writeErr != nil {
				return ExitFailed
			}
			continue
		}
		budgets[i] = budget
	}
	if blocked > 0 {
		if _, err := fmt.Fprintf(command.Stderr, "Preflight blocked: %d of %d slots; no host or task started.\n", blocked, len(entries)); err != nil {
			return ExitFailed
		}
		return ExitDenied
	}
	for i, entry := range entries {
		if _, err := fmt.Fprintf(command.Stdout, "slot %d: task %s workflow %s request limit %d\n", i+1, entry.Task, entry.Workflow, budgets[i]); err != nil {
			return ExitFailed
		}
	}
	if _, err := fmt.Fprintln(command.Stdout, "Preflight passed at time of check; no host or task started."); err != nil {
		return ExitFailed
	}
	return ExitOK
}

// driveHostSupervisor 仅沿固定清单走一遍；取不到明确安全停点时不再领取下一项。
func (command Command) driveHostSupervisor(ctx context.Context, label string, root *os.Root,
	loadScope func() (app.TaskScope, error), entries []hostSuperviseEntry) int {
	for index, entry := range entries {
		if ctx.Err() != nil {
			return ExitCancelled
		}
		scope, err := loadScope()
		if err != nil {
			fmt.Fprintln(command.Stderr, label+": frozen scope changed; no further task started")
			return ExitDenied
		}
		slot := fmt.Sprintf("slot-%02d", index+1)
		if err := admitHostSupervisorSlot(ctx, root, slot); err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return ExitCancelled
			}
			fmt.Fprintln(command.Stderr, label+": cannot record next slot; stopped")
			return ExitFailed
		}
		options := app.PreparedTaskFirstStartOptions{
			Revision: entry.Revision, WorkflowID: app.WorkflowID(entry.Workflow), DefinitionRevision: entry.DefinitionRevision,
		}
		view, runErr := command.Service.StartManualHostPreparedTask(ctx, scope, entry.Task, options)
		result := "requires_readback"
		safePoint := runErr == nil && hostAttendMayPrompt(view) &&
			(!view.Workflow.Finished || view.Workflow.FinishState == "completed")
		if safePoint {
			result = view.Workflow.Phase
		}
		if writeErr := recordHostSupervisorOutcome(ctx, root, slot, result); writeErr != nil {
			return ExitFailed
		}
		if _, err := fmt.Fprintf(command.Stdout, "slot %d: task %s workflow %s %s\n", index+1, entry.Task, entry.Workflow, result); err != nil {
			return ExitFailed
		}
		if !safePoint {
			if runErr != nil {
				fmt.Fprintf(command.Stderr, "%s: inspect the original task before taking action: %q\n", label, runErr)
			}
			if ctx.Err() != nil {
				return ExitCancelled
			}
			return ExitFailed
		}
	}
	return ExitOK
}

// admitHostSupervisorSlot 串行化取消与下一槽开始；先到的停止请求使本轮没有新的入场记录。
func admitHostSupervisorSlot(ctx context.Context, root *os.Root, slot string) error {
	if present, err := app.ReadRuntimeHostMarker(root, hostDispatchLock); err != nil || !present {
		return errors.New("supervisor dispatch lock missing or invalid")
	}
	release, err := app.AcquireHostControlDispatchGate(ctx, root, true)
	if err != nil {
		return err
	}
	defer release()
	stop, err := app.ReadRuntimeHostMarker(root, app.RuntimeHostCancelMarker)
	if err != nil {
		return err
	}
	if stop {
		return context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return writeHostSupervisorReceipt(root, slot+".attempting", nil)
}

// recordHostSupervisorOutcome 在同一个门内提交槽结果，避免旧的条件停止从已结算槽跳到下一项。
func recordHostSupervisorOutcome(ctx context.Context, root *os.Root, slot, result string) error {
	// 即使原任务已取消也只允许走这个有内建等待上限的收尾。
	release, err := app.AcquireHostControlDispatchGate(context.WithoutCancel(ctx), root, true)
	if err != nil {
		return err
	}
	defer release()
	return writeHostSupervisorReceipt(root, slot+".outcome", []byte(result+"\n"))
}

// writeHostSupervisorReceipt 持久化窄进程记录；没有任何入口把它读回执行或恢复。
func writeHostSupervisorReceipt(root *os.Root, name string, body []byte) error {
	file, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, writeErr := file.Write(body)
	return errors.Join(writeErr, file.Sync(), file.Close())
}
