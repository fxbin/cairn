// [INPUT]: 精确宿主标识、显式工作区、状态目录及可选的预期监督槽。
// [OUTPUT]: 单行 JSON、原单任务选择、本地控制回执或历史槽复查参数，不替代进程与 Journal 的状态。
// [POS]: CLI 只解析参数和展示，不读配置、模型或任务。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package cli

import (
	"context"
	"fmt"
	"os"
	"strconv"

	"github.com/fxbin/cairn/internal/app"
)

// runtimeHostServiceStatus 读一个私有控制身份，不把空标记当成存活证据。
func (command Command) runtimeHostServiceStatus(ctx context.Context, args []string) int {
	const label = "runtime-host service status"
	flags := command.appFlags(label, "<host-id> --workspace <path> --state-dir <path> [--expect-slot <n> | --readback-slot <n> [--config <original-path>]] [--json]")
	var expected, readback int
	registerSlot := func(name, usage string, dest *int) {
		flags.Func(name, usage, func(raw string) error {
			value, err := strconv.Atoi(raw)
			if err != nil || value < 1 || value > app.RuntimeHostSupervisedSlotMax || strconv.Itoa(value) != raw || *dest != 0 {
				return fmt.Errorf("expected one slot index in 1..%d", app.RuntimeHostSupervisedSlotMax)
			}
			*dest = value
			return nil
		})
	}
	registerSlot("expect-slot", "compare with the current observed conditional stop slot without requesting cancellation", &expected)
	registerSlot("readback-slot", "emit JSON lookup arguments for one originally attempted slot; no command is executed", &readback)
	if !flags.parse(args, 1) {
		return ExitUsage
	}
	if flags.workspace == "" || flags.stateDir == "" || (flags.configPath != "" && readback == 0) || (expected != 0 && readback != 0) {
		flags.Usage()
		return ExitUsage
	}
	view, err := command.Service.InspectRuntimeHostService(ctx, flags.workspace, flags.stateDir, flags.Arg(0), expected)
	if err != nil {
		fmt.Fprintf(command.Stderr, "%s: %q\n", label, err)
		return exitFor(err)
	}
	if readback != 0 {
		if readback > len(view.Slots) || !view.Slots[readback-1].AttemptRecorded {
			fmt.Fprintln(command.Stderr, label+": no attempt receipt at the selected slot")
			return ExitDenied
		}
		return command.printHostSlotReadback(label, flags, view.HostID, view.Slots[readback-1])
	}
	if flags.jsonOutput {
		return command.writeJSONOutput(label, view)
	}
	fmt.Fprintf(command.Stdout, "host: %s\nstop requested: %t; close recorded: %t\n", view.HostID, view.StopRequestRecorded, view.CloseRecorded)
	if selected := view.SelectedTask; selected != nil {
		fmt.Fprintf(command.Stdout, "selected task: %s (prepared revision %d); workflow: %s (definition revision %d); selection only, does not confirm start\n",
			selected.Task, selected.Revision, selected.Workflow, selected.DefinitionRevision)
	}
	if view.ScopeRecorded {
		fmt.Fprintf(command.Stdout, "conditional slot stop supported: %t\n", view.SlotStopSupported)
	}
	stop := view.ConditionalStop
	fmt.Fprintf(command.Stdout, "conditional stop observation: %s\n", stop.State)
	if stop.Slot != 0 {
		fmt.Fprintf(command.Stdout, "observed conditional stop slot: %d; rechecked on stop\n", stop.Slot)
	}
	if stop.ExpectedSlot != 0 {
		fmt.Fprintf(command.Stdout, "expected slot %d: %s\n", stop.ExpectedSlot, stop.Comparison)
	}
	for _, slot := range view.Slots {
		outcome := slot.Outcome
		if outcome == "" {
			outcome = "not recorded"
		}
		fmt.Fprintf(command.Stdout, "slot %d: task %s workflow %s; attempt recorded: %t; outcome: %s\n",
			slot.Index, slot.Task, slot.Workflow, slot.AttemptRecorded, outcome)
	}
	if view.SupervisorExitCode != nil {
		fmt.Fprintf(command.Stdout, "supervisor loop return recorded: %d (not the process exit code)\n", *view.SupervisorExitCode)
	}
	fmt.Fprintln(command.Stdout, "Local receipts only; process liveness and workflow state are not inferred.")
	return ExitOK
}

// printHostSlotReadback 只导出原任务和原工作流的查询参数；保留相对路径基准，不查询业务状态或启动任何操作。
func (command Command) printHostSlotReadback(label string, flags *appCommandFlags, hostID string, slot app.RuntimeHostServiceSlot) int {
	cwd, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(command.Stderr, label+": working directory unavailable")
		return ExitFailed
	}
	lookup := func(group, action, id string) []string {
		args := []string{"cairn", group, action, "--workspace", flags.workspace, "--state-dir", flags.stateDir}
		if flags.configPath != "" {
			args = append(args, "--config", flags.configPath)
		}
		return append(args, "--json", "--", id)
	}
	return command.writeJSONOutput(label, struct {
		HostID           string                     `json:"host_id"`
		Receipt          app.RuntimeHostServiceSlot `json:"slot_receipt"`
		WorkingDirectory string                     `json:"working_directory"`
		Task             []string                   `json:"task_lookup_argv"`
		Workflow         []string                   `json:"workflow_lookup_argv"`
	}{hostID, slot, cwd, lookup("task", "get", string(slot.Task)), lookup("workflow", "status", slot.Workflow)})
}
