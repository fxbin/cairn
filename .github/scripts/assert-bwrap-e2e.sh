#!/usr/bin/env bash
# assert-bwrap-e2e.sh 在带 bubblewrap 的 Linux 环境中实跑沙箱门禁用例，
# 并断言用例真实执行：bwrap 缺失或无法建立命名空间、输出出现 SKIP、
# 目标用例缺少 PASS 记录，任一情况都让作业失败，而不是绿着通过。
# CI 的 bwrap-e2e job 调用本脚本；本地 privileged 容器可用同一脚本复现。
# [INPUT]: 从 CI 或本机容器读取当前检出目录及可用的 bwrap。
# [OUTPUT]: 执行沙箱与信号用例，检查真实通过的记录。
# [POS]: CI 的 bwrap 作业入口。Git 信任只作用于此脚本及其子进程。
# [PROTOCOL]: Update this header on change, then check AGENTS.md
# Author: fxbin
set -euo pipefail

# 容器以 root 运行。只信任当前挂载的检出目录，让构建可以读取 VCS 信息。
export GIT_CONFIG_COUNT=1
export GIT_CONFIG_KEY_0=safe.directory
GIT_CONFIG_VALUE_0="$(pwd -P)"
export GIT_CONFIG_VALUE_0
# 固定验证用例从 Cairn 的环境白名单启动，不能继承宿主的 Go 参数。
unset GOFLAGS

sandbox_tests="TestExecCommandRejectsWriteToWorkspaceParent TestExecCommandAllowsWriteInsideWorkspace TestExecCommandAllowsReadOutsideWorkspace"
signal_test="TestSecondInterruptPreemptsCancellation"

# require_bwrap 断言 bwrap 可执行且能建立命名空间；只有版本号存在不代表可用。
require_bwrap() {
	command -v bwrap >/dev/null || {
		echo "bwrap 缺失：沙箱路径无法被验证" >&2
		exit 1
	}
	bwrap --version
	bwrap --unshare-all --die-with-parent --ro-bind / / -- /bin/true || {
		echo "bwrap 无法建立命名空间：环境不具备真实沙箱能力" >&2
		exit 1
	}
}

# required_tests 是本次运行必须出现 PASS 的用例名，由调用方在 run_verbose 前设置。
required_tests=""

# run_verbose 执行一条测试命令并做防空转断言：
#   1. 任何 --- SKIP 都视为失败（用例被跳过不等于通过）；
#   2. 每个 required_tests 用例都必须出现 --- PASS 记录；
#   3. 测试命令本身必须退出 0。
run_verbose() {
	local label="$1"
	shift
	local log status failed name
	log="$(mktemp)"
	set +e
	"$@" 2>&1 | tee "$log"
	status=${PIPESTATUS[0]}
	set -e
	failed=0
	if grep -q -- "--- SKIP" "$log"; then
		echo "防空转失败：${label} 出现 --- SKIP，用例未真实执行" >&2
		failed=1
	fi
	for name in $required_tests; do
		if ! grep -Eq -- "--- PASS: ${name}([[:space:]]|$)" "$log"; then
			echo "防空转失败：${label} 缺少 ${name} 的 PASS 记录" >&2
			failed=1
		fi
	done
	if [ "$status" -ne 0 ]; then
		echo "${label} 失败（exit ${status}）" >&2
		failed=1
	fi
	rm -f "$log"
	return "$failed"
}

require_bwrap

required_tests="$sandbox_tests"
run_verbose "沙箱写边界用例" go test -v ./internal/runtime/tools \
	-run "^(${sandbox_tests// /|})$" -count=1

required_tests="$signal_test"
run_verbose "第二次信号抢占用例" go test -v ./test/e2e -tags=e2e \
	-run "^${signal_test}$" -count=1
