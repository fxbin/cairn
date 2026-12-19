// [INPUT]: 明确列出的本地工作区、状态目录、配置和已经准备的目标交接。
// [OUTPUT]: 逐路读取绑定、准入和已冻结预算，输出仅供审阅的指纹。
// [POS]: CLI 只读桥；没有运行、调度、批准或写入入口。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/fxbin/cairn/internal/app"
	"github.com/fxbin/cairn/internal/canonicaljson"
)

const (
	// goalFanoutManifestVersion 固定首版只读清单的路径语义。
	goalFanoutManifestVersion = 1
	// goalFanoutManifestMaxBytes 只承载有限路径；交接各自按 App 原上限读取。
	goalFanoutManifestMaxBytes = 32 << 10
)

// goalFanoutManifest 明确用户要核对的顺序，不允许从当前目录或本机历史推断其它任务。
type goalFanoutManifest struct {
	Version int                      `json:"version"`
	Lanes   []goalFanoutManifestLane `json:"lanes"`
}

// goalFanoutManifestLane 仅列本地输入路径，不包含配置正文或可执行指令。
type goalFanoutManifestLane struct {
	Workspace string `json:"workspace"`
	StateDir  string `json:"state_dir"`
	Config    string `json:"config"`
	Handoff   string `json:"handoff"`
}

// taskGoalFanoutPreview 展示现有 App 对全部候选的审阅结果，不增加任何并发执行入口。
func (command Command) taskGoalFanoutPreview(ctx context.Context, args []string) int {
	const label = "task goal-fanout-preview"
	flags := flag.NewFlagSet(label, flag.ContinueOnError)
	flags.SetOutput(command.Stderr)
	jsonOutput := flags.Bool("json", false, "write one NDJSON review record")
	flags.Usage = func() {
		fmt.Fprintf(command.Stderr, "Usage: cairn %s <manifest.json> [--json]\n", label)
		fmt.Fprintf(command.Stderr, "Manifest: version 1; 2–%d lanes; each has absolute workspace, state_dir, config and handoff paths.\n", app.GoalFanoutMaxLanes)
		fmt.Fprintln(command.Stderr, "Preview only. Each lane needs a prepared next task, non-overlapping directories, and an admitted no-key loopback Worker.")
		flags.PrintDefaults()
	}
	if err := flags.Parse(scopedArguments(args, nil)); err != nil {
		return ExitUsage
	}
	if flags.NArg() != 1 || flags.Arg(0) == "" {
		flags.Usage()
		return ExitUsage
	}
	manifest, err := readGoalFanoutManifest(flags.Arg(0))
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return ExitUsage
	}
	items := make([]app.GoalFanoutItem, 0, len(manifest.Lanes))
	for index, lane := range manifest.Lanes {
		if err := ctx.Err(); err != nil {
			fmt.Fprintln(command.Stderr, label+" failed:", err)
			return exitFor(err)
		}
		handoff, err := readBoundedCandidate(lane.Handoff, app.GoalHandoffMaxBytes)
		if err != nil {
			fmt.Fprintf(command.Stderr, "%s failed: lane %d handoff: %v\n", label, index+1, err)
			return ExitUsage
		}
		if info, err := os.Stat(lane.Config); err != nil || !info.Mode().IsRegular() {
			fmt.Fprintf(command.Stderr, "%s failed: lane %d requires a readable regular configuration file\n", label, index+1)
			return ExitUsage
		}
		scope, err := command.taskScope(&appCommandFlags{workspace: lane.Workspace, stateDir: lane.StateDir, configPath: lane.Config})
		if err != nil {
			fmt.Fprintf(command.Stderr, "%s failed: lane %d configuration: %v\n", label, index+1, err)
			return ExitUsage
		}
		items = append(items, app.GoalFanoutItem{Scope: scope, Handoff: handoff})
	}
	review, err := command.Service.PreviewGoalFanout(ctx, items)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	if *jsonOutput {
		return command.writeJSONOutput(label, review)
	}
	for index, lane := range review.Lanes {
		pin := lane.Location
		fmt.Fprintf(command.Stdout, "第 %d 路：任务 %s（修订 %d），工作流 %s，定义修订 %d，最多 %d 次模型请求\n", index+1,
			pin.TaskID, pin.TaskRevision, pin.WorkflowID, pin.Plan.DefinitionRevision, lane.MaxModelRequests)
		fmt.Fprintf(command.Stdout, "  工作区：%q\n  状态目录：%q\n", lane.Workspace, lane.StateDir)
	}
	fmt.Fprintf(command.Stdout, "已复核 %d 路，共 %d 次冻结模型请求上限。\n审阅摘要：%s\n", len(review.Lanes), review.MaxModelRequests, review.Digest)
	fmt.Fprintln(command.Stdout, "仅预览，未启动 Worker、程序验证、独立审查或人工验收。")
	return ExitOK
}

// readGoalFanoutManifest 在读取任何逐路文件之前拒绝重复键、未知字段、缺失版本和无明确根路径的输入。
func readGoalFanoutManifest(path string) (goalFanoutManifest, error) {
	raw, err := readBoundedCandidate(path, goalFanoutManifestMaxBytes)
	if err != nil {
		return goalFanoutManifest{}, err
	}
	normalized, err := canonicaljson.Marshal(json.RawMessage(raw))
	if err != nil {
		return goalFanoutManifest{}, fmt.Errorf("expected a single fan-out manifest object without duplicate keys")
	}
	decoder := json.NewDecoder(bytes.NewReader(normalized))
	decoder.DisallowUnknownFields()
	var manifest goalFanoutManifest
	if err := decoder.Decode(&manifest); err != nil || manifest.Version != goalFanoutManifestVersion ||
		len(manifest.Lanes) < 2 || len(manifest.Lanes) > app.GoalFanoutMaxLanes {
		return goalFanoutManifest{}, fmt.Errorf("version %d and 2–%d lanes are required; unknown fields are not accepted", goalFanoutManifestVersion, app.GoalFanoutMaxLanes)
	}
	for i, lane := range manifest.Lanes {
		if !filepath.IsAbs(lane.Workspace) || !filepath.IsAbs(lane.StateDir) || !filepath.IsAbs(lane.Config) || !filepath.IsAbs(lane.Handoff) {
			return goalFanoutManifest{}, fmt.Errorf("lane %d requires absolute workspace, state_dir, config and handoff paths", i+1)
		}
	}
	return manifest, nil
}
