#!/usr/bin/env bash
# 覆盖率阈值检查（棘轮语义：防止 total 覆盖率回归；核心包 ≥80% 为远期目标）。
# 用法：MIN_COVERAGE=53 bash scripts/coverage-check.sh
# 依赖：先由 CI 生成 coverage.txt（go test -coverpkg=./... -coverprofile=coverage.txt ./...）
set -euo pipefail

COV_FILE="${COV_FILE:-coverage.txt}"
MIN_COVERAGE="${MIN_COVERAGE:-53}"

if [[ ! -f "$COV_FILE" ]]; then
  echo "coverage-check: 缺少 $COV_FILE（先运行 go test -coverpkg=./... -coverprofile=$COV_FILE ./...）" >&2
  exit 1
fi

total=$(go tool cover -func="$COV_FILE" | awk '/^total:/ {gsub("%","",$3); print $3}')
echo "coverage total: ${total}%（阈值 ${MIN_COVERAGE}%）"
awk -v t="$total" -v m="$MIN_COVERAGE" 'BEGIN { exit !(t >= m) }' || {
  echo "coverage-check: 回归 — ${total}% < ${MIN_COVERAGE}%" >&2
  exit 1
}
echo "coverage-check: 通过"
