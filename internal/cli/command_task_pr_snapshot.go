// [INPUT]: 本地候选与离线 PR 快照，或单次指定的 PR、运行编号及源提交。
// [OUTPUT]: 离线一致性复核提示或只读 CI 观测结果。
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

	"github.com/fxbin/cairn/internal/app"
)

type pullSnapshotInput struct {
	Anchor app.PRAuditAnchor
	Pull   app.PRAuditPullSnapshot
	Run    app.PRAuditRunSnapshot
}

// taskPRSnapshotCheck 只从 Cairn 现查严格交付证据，外部输入不能提供任务回执。
func (command Command) taskPRSnapshotCheck(ctx context.Context, args []string) int {
	const label = "task pr-snapshot-check"
	flags := command.appFlags(label, "<task-id> --head <full-sha1> --expect-seq <n>")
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
	data, err := io.ReadAll(io.LimitReader(os.Stdin, 64<<10+1))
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
	scope, err := command.taskScope(flags)
	if err != nil {
		fmt.Fprintln(command.Stderr, "configuration error:", err)
		return ExitUsage
	}
	local, err := command.Service.CheckTaskDelivery(ctx, scope, app.TaskID(flags.Arg(0)), head, seq)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	// CheckTaskDelivery 已前后采样比较。离线输入在取证开始前已完整冻结于内存。
	report, err := app.ReviewPullEvidence(input.Anchor, local, local, input.Pull, input.Run)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return ExitFailed
	}
	if flags.jsonOutput {
		return command.writeJSONOutput(label, report)
	}
	fmt.Fprintln(command.Stdout, report.Status, "(offline inputs, no GitHub authority)")
	return ExitOK
}

// taskPRCIObserve 只在显式指定 PR、运行及源提交时发出只读请求。
func (command Command) taskPRCIObserve(ctx context.Context, args []string) int {
	const label = "task pr-ci-observe"
	flags := command.appFlags(label, "--pr <n> --run <n> --expect-head <full-sha1>")
	var pull, run uint64
	var head string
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
	obs, err := app.ObserveCairnPRCI(ctx, pull, run, head)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return ExitFailed
	}
	if flags.jsonOutput {
		return command.writeJSONOutput(label, obs)
	}
	fmt.Fprintf(command.Stdout, "PR #%d run=%d attempt=%d: %s/%s; PR association verified=%t; tested checkout unverified; no merge authorization\n", obs.Pull, obs.Run, obs.Attempt, obs.Status, obs.Conclusion, obs.RunAssociationVerified)
	return ExitOK
}
