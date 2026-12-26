// [INPUT]: 通过 App 审阅用例核对。本地候选、可选的独立交付摘要与离线 PR 快照，或单次指定的 PR、运行编号及源提交。
// [OUTPUT]: 离线快照标识、可选的只读复查命令或显式 CI 观测结果。
// [POS]: 仅显式 CI 观测访问 GitHub，不提交或签发授权。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/fxbin/cairn/internal/app"
	"github.com/fxbin/cairn/internal/app/review"
	"github.com/fxbin/cairn/internal/canonicaljson"
)

type pullSnapshotInput struct {
	Anchor review.PRAuditAnchor
	Pull   review.PRAuditPullSnapshot
	Run    review.PRAuditRunSnapshot
}

// taskPRSnapshotCheck 只从 Cairn 现查严格交付证据，外部输入不能提供任务回执。
func (command Command) taskPRSnapshotCheck(ctx context.Context, args []string) int {
	return command.taskPRSnapshotCheckWithEvidence(ctx, args, os.Stdin, command.Service.GetTask, command.Service.CheckTaskDelivery)
}

// taskPRSnapshotCheckWithEvidence 在严格模式下可将快照与本地交付同时绑定到先前留存的任务摘要。
func (command Command) taskPRSnapshotCheckWithEvidence(ctx context.Context, args []string, stdin io.Reader,
	getTask func(context.Context, app.TaskScope, app.TaskID) (app.TaskView, error),
	checkDelivery func(context.Context, app.TaskScope, app.TaskID, string, uint64) (app.TaskDeliveryCheck, error),
) int {
	const label = "task pr-snapshot-check"
	flags := command.appFlags(label, "<task-id> --head <full-sha1> --expect-seq <n> [independent frozen-Issue/PR/CI anchor flags]")
	var sourceFlags taskCreateSourceFlags
	sourceFlags.register(flags)
	var expected review.PRAuditAnchor
	var taskDigests stringListFlag
	flags.Var(&taskDigests, "expect-task-digest", "strict mode only: independently retained task_digest from Issue-bound delivery-check")
	positive := func(name string, dst *uint64) {
		flags.Func(name, "independently verified positive decimal identifier", func(value string) error {
			n, err := strconv.ParseUint(value, 10, 64)
			if err != nil || n == 0 || *dst != 0 || strconv.FormatUint(n, 10) != value {
				return errors.New("one positive decimal identifier is required")
			}
			*dst = n
			return nil
		})
	}
	positive("expect-pull", &expected.Pull)
	positive("expect-workflow", &expected.WorkflowID)
	positive("expect-run", &expected.Run)
	positive("expect-attempt", &expected.Attempt)
	flags.Func("expect-integration", "independently verified integration SHA-1", func(value string) error {
		if expected.ExpectedIntegration != "" || !validDeliveryOID(value) {
			return errors.New("one exact lowercase integration SHA-1 is required")
		}
		expected.ExpectedIntegration = value
		return nil
	})
	var head string
	var seq uint64
	flags.Func("head", "exact local commit", func(value string) error {
		if head != "" || !validDeliveryOID(value) {
			return errors.New("one exact lowercase Git SHA-1 commit is required")
		}
		head = value
		return nil
	})
	flags.Func("expect-seq", "reviewed workflow sequence", func(value string) error {
		n, err := strconv.ParseUint(value, 10, 64)
		if err != nil || n == 0 || seq != 0 || strconv.FormatUint(n, 10) != value {
			return errors.New("one positive decimal sequence is required")
		}
		seq = n
		return nil
	})
	if !flags.parse(args, 1) {
		return ExitUsage
	}
	if head == "" || seq == 0 {
		fmt.Fprintln(command.Stderr, label+" requires --head and --expect-seq")
		return ExitUsage
	}
	observed, err := sourceFlags.source()
	if len(taskDigests) != 0 {
		if len(taskDigests) != 1 || !validCheckoutWorkflowDigest(taskDigests[0]) {
			fmt.Fprintln(command.Stderr, label+" requires one nonzero lowercase sha256 task digest")
			return ExitUsage
		}
		expected.TaskDigest = taskDigests[0]
	}
	explicitAnchor := expected.TaskDigest != "" || expected.Pull != 0 || expected.WorkflowID != 0 || expected.Run != 0 || expected.Attempt != 0 || expected.ExpectedIntegration != ""
	if err != nil || (observed != nil || explicitAnchor) && (observed == nil || expected.Pull == 0 ||
		expected.WorkflowID == 0 || expected.Run == 0 || expected.Attempt == 0 || expected.ExpectedIntegration == "") {
		fmt.Fprintln(command.Stderr, label+" strict mode requires all five Issue source flags and --expect-pull, --expect-workflow, --expect-run, --expect-attempt, --expect-integration")
		return ExitUsage
	}
	if observed != nil && !uniqueSnapshotFlags(args, flags) {
		fmt.Fprintln(command.Stderr, label+" strict mode forbids repeated flags")
		return ExitUsage
	}
	data, err := io.ReadAll(io.LimitReader(stdin, 64<<10+1))
	if err != nil || len(data) > 64<<10 {
		fmt.Fprintln(command.Stderr, "invalid or oversized PR snapshot")
		return ExitUsage
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var input pullSnapshotInput
	if decoder.Decode(&input) != nil || decoder.Decode(new(struct{})) != io.EOF || input.Anchor.Head != head {
		fmt.Fprintln(command.Stderr, "invalid or mismatched PR snapshot")
		return ExitUsage
	}
	if observed != nil {
		// Require exact field names without rejecting whitespace or object-key order.
		wire, wireErr := canonicaljson.Marshal(json.RawMessage(data))
		typed, typedErr := canonicaljson.Marshal(input)
		if wireErr != nil || typedErr != nil || !bytes.Equal(wire, typed) {
			fmt.Fprintln(command.Stderr, "noncanonical or ambiguous PR snapshot fields")
			return ExitUsage
		}
		// 先与独立留存的摘要比对，随后仍由应用层复算本地交付摘要并核对冻结来源。
		if expected.TaskDigest != "" && input.Anchor.TaskDigest != expected.TaskDigest {
			fmt.Fprintln(command.Stderr, "PR snapshot differs from retained task digest")
			return ExitUsage
		}
		if input.Anchor.Pull != expected.Pull || input.Anchor.WorkflowID != expected.WorkflowID ||
			input.Anchor.Run != expected.Run || input.Anchor.Attempt != expected.Attempt ||
			input.Anchor.ExpectedIntegration != expected.ExpectedIntegration {
			fmt.Fprintln(command.Stderr, "PR snapshot differs from independent operator anchors")
			return ExitUsage
		}
	}
	scope, err := command.taskScope(flags)
	if err != nil {
		fmt.Fprintln(command.Stderr, "configuration error:", err)
		return ExitUsage
	}
	id := app.TaskID(flags.Arg(0))
	local, err := checkDelivery(ctx, scope, id, head, seq)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	// CheckTaskDelivery 已前后采样比较。离线输入在取证开始前已完整冻结于内存。
	var report review.PRAuditReport
	if observed == nil {
		report, err = review.ReviewPullEvidence(input.Anchor, local, local, input.Pull, input.Run)
	} else {
		view, readErr := getTask(ctx, scope, id)
		if readErr != nil {
			fmt.Fprintln(command.Stderr, label+" failed:", readErr)
			return exitFor(readErr)
		}
		frozen := view.Definition.IssueSource
		if frozen == nil || !sameSnapshotHumanGate(view, local) {
			fmt.Fprintln(command.Stderr, label+" failed: frozen Issue source or current human gate does not match delivery evidence")
			return ExitFailed
		}
		report, err = review.ReviewFrozenIssuePullEvidence(*frozen, *observed, input.Anchor, local, local, input.Pull, input.Run)
	}
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return ExitFailed
	}
	if flags.jsonOutput {
		return command.writeJSONOutput(label, report)
	}
	fmt.Fprintln(command.Stdout, report.Status, "(offline inputs, no GitHub authority)")
	fmt.Fprintf(command.Stdout, "Snapshot: issue #%d, PR #%d, run %d, attempt %d; task digest %s\n",
		report.Issue, report.Pull, report.Run, report.Attempt, report.TaskDigest)
	fmt.Fprintf(command.Stdout, "Optional read-only GitHub check (not run):\n  cairn task pr-ci-observe --pr %d --run %d --expect-head %s --check-runs --expect-base %s --expect-attempt %d --premerge\n",
		report.Pull, report.Run, local.Head, local.Parent, report.Attempt)
	return ExitOK
}

// sameSnapshotHumanGate checks the later read: a workflow can append without
// changing the Task revision observed by the delivery check.
func sameSnapshotHumanGate(view app.TaskView, local app.TaskDeliveryCheck) bool {
	binding, workflow := view.WorkflowBinding, view.Workflow
	if view.ID != local.TaskID || view.Revision != local.TaskRevision || view.WorkspaceHash != local.WorkspaceHash ||
		view.State != "active" || view.Completion != nil || len(view.Assignments) != 0 ||
		binding == nil || !binding.Attached || binding.WorkflowID != local.WorkflowID || binding.ReviewedPlanDigest != local.ReviewedPlanDigest ||
		binding.ReworkAttempts != 0 || workflow == nil || workflow.WorkflowID != local.WorkflowID ||
		workflow.TaskID != string(local.TaskID) || workflow.WorkspaceHash != local.WorkspaceHash ||
		workflow.Sequence != local.Sequence || local.Phase != "waiting_human" || workflow.Phase != local.Phase ||
		workflow.Finished || workflow.Paused || workflow.PendingApproval != nil || workflow.PendingReconcile != nil ||
		len(workflow.RequiresReconcile) != 0 || workflow.ResumeIndex != 3 || len(workflow.Steps) != 4 {
		return false
	}
	gate := workflow.Steps[3]
	return gate.ID == "accept" && gate.State == "pending" && len(gate.Attempts) == 0
}

// uniqueSnapshotFlags is only used after normal argument parsing succeeds.
func uniqueSnapshotFlags(args []string, flags *appCommandFlags) bool {
	seen := make(map[string]bool)
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			break
		}
		if arg == "-" || !strings.HasPrefix(arg, "-") {
			continue
		}
		name, _, inline := strings.Cut(strings.TrimPrefix(strings.TrimPrefix(arg, "-"), "-"), "=")
		option := flags.Lookup(name)
		if option == nil || seen[name] {
			return false
		}
		seen[name] = true
		boolean, ok := option.Value.(interface{ IsBoolFlag() bool })
		if !inline && (!ok || !boolean.IsBoolFlag()) {
			i++
		}
	}
	return true
}

// taskPRCIObserve 只在显式指定 PR、运行及源提交时发出只读请求。
func (command Command) taskPRCIObserve(ctx context.Context, args []string) int {
	const label = "task pr-ci-observe"
	flags := command.appFlags(label, "--pr <n> --run <n> --expect-head <full-sha1> [--check-runs --expect-base <full-sha1> --expect-attempt <n> [--premerge] [--checkout-catalog [--checkout-evidence --json]]]")
	var checkRuns, seenCheckRuns bool
	flags.BoolFunc("check-runs", "match only public Actions job and check-run metadata; no checkout or approval proof", func(value string) error {
		enabled, err := strconv.ParseBool(value)
		if seenCheckRuns || err != nil {
			return errors.New("specify --check-runs at most once with a valid boolean value")
		}
		checkRuns, seenCheckRuns = enabled, true
		return nil
	})
	var premerge, seenPremerge bool
	flags.BoolFunc("premerge", "require an open, non-draft PR targeting main and explicit run/suite association", func(value string) error {
		enabled, err := strconv.ParseBool(value)
		if seenPremerge || err != nil {
			return errors.New("specify --premerge at most once with a valid boolean value")
		}
		premerge, seenPremerge = enabled, true
		return nil
	})
	var checkoutCatalog, seenCheckoutCatalog bool
	flags.BoolFunc("checkout-catalog", "match all four artifact catalog entries for attempt 1 without downloading", func(value string) error {
		enabled, err := strconv.ParseBool(value)
		if seenCheckoutCatalog || err != nil {
			return errors.New("specify --checkout-catalog at most once with a valid boolean value")
		}
		checkoutCatalog, seenCheckoutCatalog = enabled, true
		return nil
	})
	var checkoutEvidence, seenCheckoutEvidence bool
	flags.BoolFunc("checkout-evidence", "include only the five v2 evidence steps per job in the catalog JSON", func(value string) error {
		enabled, err := strconv.ParseBool(value)
		if seenCheckoutEvidence || err != nil {
			return errors.New("specify --checkout-evidence at most once with a valid boolean value")
		}
		checkoutEvidence, seenCheckoutEvidence = enabled, true
		return nil
	})
	var pull, run, attempt uint64
	var head, base string
	number := func(dst *uint64) func(string) error {
		return func(value string) error {
			n, err := strconv.ParseUint(value, 10, 64)
			if err != nil || n == 0 || *dst != 0 || strconv.FormatUint(n, 10) != value {
				return errors.New("one positive decimal number is required")
			}
			*dst = n
			return nil
		}
	}
	flags.Func("pr", "exact Cairn PR number", number(&pull))
	flags.Func("run", "exact Actions run ID", number(&run))
	flags.Func("expect-attempt", "exact Actions run attempt for --check-runs", number(&attempt))
	flags.Func("expect-base", "expected base SHA-1 for --check-runs", func(value string) error {
		if base != "" || !validDeliveryOID(value) {
			return errors.New("one exact lowercase Git SHA-1 commit is required")
		}
		base = value
		return nil
	})
	flags.Func("expect-head", "expected source SHA-1", func(value string) error {
		if head != "" || !validDeliveryOID(value) {
			return errors.New("one exact lowercase Git SHA-1 commit is required")
		}
		head = value
		return nil
	})
	if !flags.parse(args, 0) {
		return ExitUsage
	}
	if pull == 0 || run == 0 || head == "" {
		fmt.Fprintln(command.Stderr, label+" requires all three exact anchors")
		return ExitUsage
	}
	if seenPremerge && !checkRuns {
		fmt.Fprintln(command.Stderr, label+" --premerge requires --check-runs")
		return ExitUsage
	}
	if seenCheckoutCatalog && !checkRuns {
		fmt.Fprintln(command.Stderr, label+" --checkout-catalog requires --check-runs")
		return ExitUsage
	}
	if seenCheckoutEvidence && (!checkoutCatalog || !checkRuns || !flags.jsonOutput) {
		fmt.Fprintln(command.Stderr, label+" --checkout-evidence requires --checkout-catalog, --check-runs and --json")
		return ExitUsage
	}
	if checkRuns {
		if base == "" || base == head || attempt == 0 {
			fmt.Fprintln(command.Stderr, label+" --check-runs requires a distinct --expect-base and --expect-attempt")
			return ExitUsage
		}
		if checkoutCatalog {
			if attempt != 1 {
				fmt.Fprintln(command.Stderr, label+" --checkout-catalog requires --expect-attempt 1")
				return ExitUsage
			}
			return command.taskPRCheckoutCatalogObserve(ctx, label, pull, run, attempt, head, base, premerge, checkoutEvidence, flags.jsonOutput)
		}
		observe := review.ObserveCairnPRCheckRuns
		if premerge {
			observe = review.ObserveCairnPRPremerge
		}
		obs, err := observe(ctx, pull, run, attempt, head, base)
		if err != nil {
			fmt.Fprintln(command.Stderr, label+" check-runs failed:", err)
			return ExitFailed
		}
		if flags.jsonOutput {
			return command.writeJSONOutput(label, obs)
		}
		fmt.Fprintf(command.Stdout, "PR #%d run=%d attempt=%d: %d public job/check-run links matched; PR association verified=%t; tested checkout unverified; no approval or merge authorization\n",
			obs.Pull, obs.Run, obs.Attempt, len(obs.Checks), obs.RunAssociationVerified)
		return ExitOK
	}
	if base != "" || attempt != 0 {
		fmt.Fprintln(command.Stderr, label+" --expect-base and --expect-attempt are only valid with --check-runs")
		return ExitUsage
	}
	obs, err := review.ObserveCairnPRCI(ctx, pull, run, head)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return ExitFailed
	}
	if flags.jsonOutput {
		return command.writeJSONOutput(label, obs)
	}
	writeCairnPRCIObservation(command.Stdout, obs)
	return ExitOK
}

// taskPRCheckoutCatalogObserve 只显示同次比对过的目录信息，不推断归档内容或授予权限。
func (command Command) taskPRCheckoutCatalogObserve(ctx context.Context, label string, pull, run, attempt uint64, head, base string, premerge, checkoutEvidence, jsonOutput bool) int {
	observe := review.ObserveCairnPRCheckoutCatalog
	if checkoutEvidence {
		observe = review.ObserveCairnPRCheckoutEvidence
	}
	obs, err := observe(ctx, pull, run, attempt, head, base, premerge)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" checkout-catalog failed:", err)
		return ExitFailed
	}
	if jsonOutput {
		return command.writeJSONOutput(label, obs)
	}
	fmt.Fprintf(command.Stdout, "PR #%d run=%d attempt=%d: %d public checkout catalog entries matched; PR association verified=%t; no archive downloaded; tested checkout unverified; no approval or merge authorization\n",
		obs.CheckRuns.Pull, obs.CheckRuns.Run, obs.CheckRuns.Attempt, len(obs.Artifacts), obs.CheckRuns.RunAssociationVerified)
	for _, entry := range obs.Artifacts {
		fmt.Fprintf(command.Stdout, "  artifact %s: %d %s (%d bytes)\n", entry.Name, entry.ID, entry.Digest, entry.SizeInBytes)
	}
	return ExitOK
}

// writeCairnPRCIObservation 在只读摘要后定位已结束的非成功作业，不改变证据或授权判定。
func writeCairnPRCIObservation(out io.Writer, obs review.PRCIObservation) {
	fmt.Fprintf(out, "PR #%d run=%d attempt=%d: %s/%s; PR association verified=%t; tested checkout unverified; no merge authorization\n",
		obs.Pull, obs.Run, obs.Attempt, obs.Status, obs.Conclusion, obs.RunAssociationVerified)
	if obs.Status != "completed" || obs.Conclusion == "success" {
		return
	}
	for _, job := range obs.Jobs {
		if job.Status != "completed" {
			continue
		}
		switch job.Conclusion {
		case "failure", "timed_out", "startup_failure", "cancelled", "action_required":
			fmt.Fprintf(out, "  job %s: %s https://github.com/fxbin/cairn/actions/runs/%d/job/%d\n",
				job.Name, job.Conclusion, obs.Run, job.ID)
		}
	}
}
