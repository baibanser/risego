#!/usr/bin/env bash
# 解析 API 兼容性比对的基线 ref。
# 用法：PR_BASE=<sha> GITHUB_REF_TYPE=<branch|tag> GITHUB_REF_NAME=<name> bash scripts/api-baseline.sh
# 输出：可被 git show 使用的基线 ref（空输出 = 无历史基线，调用方应跳过比较）。
#
# 基线优先级（v2.1.1 评审 P1-3）：
#   1. 仓库受控指针 .release-baseline（由发布流程在成功 Release 后更新，指向最近一次
#      通过 CI/Release 的正式版本 tag）；PR 与 tag 触发统一使用它，避免未发布提交或失败/
#      废弃 tag 污染兼容性基线；
#   2. 指针缺失或指向不存在 tag 时回退最近可达 tag（仅兼容旧克隆/历史场景）。
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
cd "$ROOT"

base=""
if [[ -f .release-baseline ]]; then
  cand=$(grep -v '^[[:space:]]*#' .release-baseline | tr -d '[:space:]' | head -n1 || true)
  if [[ -n "$cand" ]] && git rev-parse -q --verify "refs/tags/${cand}" >/dev/null 2>&1; then
    base="$cand"
  fi
fi

if [[ -z "$base" ]]; then
  if [[ "${GITHUB_REF_TYPE:-}" == "tag" || "${GITHUB_REF:-}" == refs/tags/* ]]; then
    tag="${GITHUB_REF_NAME:-${GITHUB_REF#refs/tags/}}"
    # tag 触发时不能取当前 tag 自身作为基线；从父提交可达历史找上一 tag。
    if [[ -n "$tag" ]]; then
      base=$(git describe --tags --abbrev=0 "${tag}^" 2>/dev/null || true)
    fi
  else
    base=$(git describe --tags --abbrev=0 --tags 2>/dev/null || true)
  fi
fi

printf '%s\n' "$base"
