// [INPUT]: 通过 App 审阅用例核对。操作者显式指定的正十进制 Issue 编号，可选 JSON 输出。
// [OUTPUT]: 固定仓库的 Issue 身份、时间、状态和元数据摘要。
// [POS]: 仅调用应用层匿名观察，不装配工作区、不建任务、不授予权限。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 本文件提供 Cairn 公开 Issue 元数据查询入口。
// Author: fxbin
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strconv"

	"github.com/fxbin/cairn/internal/app/review"
)

// taskIssueObserve 要求唯一明确的编号，参数有误时不发请求，也不回显输入或远端文本。
func (command Command) taskIssueObserve(ctx context.Context, args []string) int {
	const label = "task issue-observe"
	flags := flag.NewFlagSet(label, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	jsonOutput := flags.Bool("json", false, "emit metadata as JSON")
	var number uint64
	flags.Func("issue", "exact Cairn Issue number", func(raw string) error {
		n, err := strconv.ParseUint(raw, 10, 64)
		if number != 0 || err != nil || n == 0 || strconv.FormatUint(n, 10) != raw {
			return errors.New("expected one positive decimal Issue number")
		}
		number = n
		return nil
	})
	if flags.Parse(args) != nil || flags.NArg() != 0 || number == 0 {
		fmt.Fprintln(command.Stderr, "usage: cairn "+label+" --issue <n> [--json]")
		return ExitUsage
	}

	obs, err := review.ObserveCairnIssue(ctx, number)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed: public Issue metadata unavailable or inconsistent")
		return ExitFailed
	}
	if *jsonOutput {
		return command.writeJSONOutput(label, obs)
	}
	fmt.Fprintf(command.Stdout, "%s#%d repository_id=%d issue_id=%d state=%s locked=%t created_at=%s updated_at=%s metadata_sha256=%s; metadata only, no approval\n",
		obs.Repository, obs.Number, obs.RepositoryID, obs.IssueID, obs.State, obs.Locked, obs.CreatedAt, obs.UpdatedAt, obs.MetadataSHA256)
	return ExitOK
}
