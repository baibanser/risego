#!/usr/bin/env bash
# 解析 API 兼容性比对的基线 ref。
# 用法：PR_BASE=<sha> GITHUB_REF_TYPE=<branch|tag> GITHUB_REF_NAME=<name> bash scripts/api-baseline.sh
# 输出：可被 git show 使用的基线 ref（空输出 = 无历史基线，调用方应跳过比较）。
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
cd "$ROOT"

base=""
if [[ -n "${PR_BASE:-}" ]]; then
  base=$(git merge-base "$PR_BASE" HEAD 2>/dev/null || true)
elif [[ "${GITHUB_REF_TYPE:-}" == "tag" || "${GITHUB_REF:-}" == refs/tags/* ]]; then
  tag="${GITHUB_REF_NAME:-${GITHUB_REF#refs/tags/}}"
  # tag 触发时不能取当前 tag 自身作为基线；从父提交可达历史找上一 tag。
  if [[ -n "$tag" ]]; then
    base=$(git describe --tags --abbrev=0 "${tag}^" 2>/dev/null || true)
  fi
else
  base=$(git describe --tags --abbrev=0 --tags 2>/dev/null || git rev-parse HEAD~1 2>/dev/null || true)
fi

printf '%s\n' "$base"
