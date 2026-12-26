#!/usr/bin/env bash
# [INPUT]: Git 暂存区中的文件名与文本。
# [OUTPUT]: 本地材料、私有配置、日志或个人桌面路径入库时返回失败。
# [POS]: 提交前和 CI 共用。仅报告类别，不打印路径或正文。
# [PROTOCOL]: Update this header on change, then check AGENTS.md

set -eu
cd "$(git rev-parse --show-toplevel)"
# 检查完整索引，覆盖强制暂存和已跟踪文件。
tracked=$(git ls-files -- docs .agent .vidt benchmarks results .env '.env.*' \
    ':(glob)**/keys.env' ':(glob)**/operation-log.jsonl')
if [[ -n "$tracked" ]]; then
  echo '版本库含本地材料或私有配置。' >&2
  exit 1
fi
if git grep --cached -qI -E '/(Users|home)/[^/[:space:]]+/(Desktop|Documents|Downloads)/|[A-Za-z]:[\\/]+Users[\\/]+[^\\/]+[\\/]+(Desktop|Documents|Downloads)[\\/]' --; then
  echo '检测到个人目录路径。请改用虚构工作区。' >&2
  exit 1
else
  result=$?
  [[ "$result" == 1 ]] || exit "$result"
fi
