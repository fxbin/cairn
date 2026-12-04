// [INPUT]: 操作者提供的有限 JSON 清单和审阅摘要。
// [OUTPUT]: 只读批次范围，或一次显式前台执行的实际进度。
// [POS]: 不安装服务；只引用每条登记已存在的双确认。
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
	"time"

	"github.com/fxbin/cairn/internal/app"
)

// scheduleHostManifestLimit 限制读入的清单字节；条目进一步由 App 按数量约束。
const scheduleHostManifestLimit = 16 * 1024

// scheduleHostManifest 只描述固定的一批已授权登记。
type scheduleHostManifest struct {
	Entries []app.ScheduleForegroundHostEntry `json:"entries"`
}

// workflowScheduleForegroundHost 用相同清单预览和显式运行，不自动发起下一批。
func (command Command) workflowScheduleForegroundHost(ctx context.Context, action string, arguments []string) int {
	label := "workflow " + action
	signature := "<manifest.json>"
	run := action == "schedule-host-run"
	if run {
		signature += " --plan-digest <sha256:...>"
	}
	flags := command.appFlags(label, signature)
	var digest string
	if run {
		flags.StringVar(&digest, "plan-digest", "", "exact digest of the reviewed finite schedule host plan")
	}
	if !flags.parse(arguments, 1) {
		return ExitUsage
	}
	if run && digest == "" {
		flags.Usage()
		return ExitUsage
	}
	manifest, err := readScheduleHostManifest(flags.Arg(0))
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return ExitUsage
	}
	load := func() (app.TaskScope, error) { return command.taskScope(flags) }
	if !run {
		scope, err := load()
		if err != nil {
			fmt.Fprintln(command.Stderr, "configuration error:", err)
			return ExitUsage
		}
		plan, err := command.Service.PreviewScheduleForegroundHost(ctx, scope, manifest.Entries)
		if err != nil {
			fmt.Fprintln(command.Stderr, label+" failed:", err)
			return exitFor(err)
		}
		if flags.jsonOutput {
			return command.writeJSONOutput(label, plan)
		}
		fmt.Fprintln(command.Stdout, "Read-only foreground plan; no schedules were started")
		for _, slot := range plan.Slots {
			fmt.Fprintf(command.Stdout, "%s: task %s rev %d, slot %s, tail expires before %s\n", slot.ScheduleID, slot.TaskID, slot.TaskRevision, slot.Slot.Format(time.RFC3339Nano), slot.ExpiresAt.Format(time.RFC3339Nano))
		}
		fmt.Fprintf(command.Stdout, "Plan digest: %s\n", plan.PlanDigest)
		return ExitOK
	}
	result, err := command.Service.RunScheduleForegroundHost(ctx, load, manifest.Entries, digest, nil)
	if flags.jsonOutput && (err == nil || len(result.Items) != 0 || result.StoppedAt != "") {
		if code := command.writeJSONOutput(label, result); code != ExitOK {
			return code
		}
	} else if !flags.jsonOutput {
		for _, item := range result.Items {
			fmt.Fprintf(command.Stdout, "%s: %s (%s)\n", item.ScheduleID, item.Outcome.View.WorkflowID, item.Outcome.View.Phase)
		}
		if result.StoppedAt != "" {
			fmt.Fprintf(command.Stdout, "Stopped at %s: %s\n", result.StoppedAt, result.Reason)
		}
	}
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	return ExitOK
}

// readScheduleHostManifest 读取已选的普通文件，拒绝未知字段、额外 JSON 或过大内容。
func readScheduleHostManifest(path string) (scheduleHostManifest, error) {
	info, err := os.Stat(path)
	if err != nil {
		return scheduleHostManifest{}, err
	}
	if !info.Mode().IsRegular() || info.Size() > scheduleHostManifestLimit {
		return scheduleHostManifest{}, errors.New("schedule manifest must be a bounded regular JSON file")
	}
	f, err := os.Open(path)
	if err != nil {
		return scheduleHostManifest{}, err
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil {
		return scheduleHostManifest{}, err
	}
	if !actual.Mode().IsRegular() || !os.SameFile(info, actual) {
		return scheduleHostManifest{}, errors.New("schedule manifest changed")
	}
	data, err := io.ReadAll(io.LimitReader(f, scheduleHostManifestLimit+1))
	if err != nil {
		return scheduleHostManifest{}, err
	}
	if len(data) > scheduleHostManifestLimit {
		return scheduleHostManifest{}, errors.New("schedule manifest exceeds limit")
	}
	var manifest scheduleHostManifest
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&manifest); err != nil {
		return scheduleHostManifest{}, err
	}
	var extra json.RawMessage
	if err := decoder.Decode(&extra); err != io.EOF {
		return scheduleHostManifest{}, errors.New("schedule manifest must contain exactly one JSON object")
	}
	return manifest, nil
}
