// [INPUT]: 操作者独立提供的固定仓库、仓库 ID、Issue 编号、Issue ID 和修订摘要。
// [OUTPUT]: task create 可选的一整组来源；缺失、重复或非规范输入均拒绝，不回显原值。
// [POS]: 只解析本地元数据，不获取 Issue，不从正文推断来源，不授予执行或验收权限。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 本文件提供持久任务创建时的显式来源参数。
// Author: fxbin
package cli

import (
	"errors"
	"strconv"

	"github.com/fxbin/cairn/internal/app"
)

// taskCreateSourceFlags 保留每次出现的原值，区分未提供、空串和重复参数。
type taskCreateSourceFlags struct {
	repository, repositoryID, issue, issueID, revision stringListFlag
}

// register 仅为创建入口注册，不能通过更新既有任务补写来源。
func (f *taskCreateSourceFlags) register(flags *appCommandFlags) {
	flags.Var(&f.repository, "issue-repository", "exact repository: fxbin/cairn")
	flags.Var(&f.repositoryID, "issue-repository-id", "exact repository database ID: 1339594836")
	flags.Var(&f.issue, "issue", "positive decimal Issue number")
	flags.Var(&f.issueID, "issue-id", "positive decimal Issue database ID")
	flags.Var(&f.revision, "issue-revision", "operator-supplied Issue revision (sha256: followed by 64 lowercase hex digits; nonzero)")
}

// source 只在整组省略时保留旧任务。非法数字映射为零，交给来源合同统一拒绝。
func (f taskCreateSourceFlags) source() (*app.TaskIssueSource, error) {
	if len(f.repository)+len(f.repositoryID)+len(f.issue)+len(f.issueID)+len(f.revision) == 0 {
		return nil, nil
	}
	if len(f.repository) != 1 || len(f.repositoryID) != 1 || len(f.issue) != 1 || len(f.issueID) != 1 || len(f.revision) != 1 {
		return nil, errors.New("issue source requires exactly one each of --issue-repository, --issue-repository-id, --issue, --issue-id and --issue-revision")
	}
	decimal := func(value string) uint64 {
		n, err := strconv.ParseUint(value, 10, 64)
		if err != nil || strconv.FormatUint(n, 10) != value {
			return 0
		}
		return n
	}
	source := &app.TaskIssueSource{
		Repository: f.repository[0], RepositoryID: decimal(f.repositoryID[0]),
		Issue: decimal(f.issue[0]), IssueID: decimal(f.issueID[0]), IssueRevision: f.revision[0],
	}
	if err := source.Validate(); err != nil {
		return nil, err
	}
	return source, nil
}
