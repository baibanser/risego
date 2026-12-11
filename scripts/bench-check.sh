#!/usr/bin/env bash
# 基准回归检查（总纲 §13.3）：新跑基准与 docs/perf-baseline.txt 比对，
# 任一基准 ns/op 回归 > 10% 即失败。CI 与本地均可执行：
#   bash scripts/bench-check.sh
set -euo pipefail

BASELINE="docs/perf-baseline.txt"
TOLERANCE="1.10"

if [[ ! -f "$BASELINE" ]]; then
  echo "bench-check: 缺少基线文件 $BASELINE" >&2
  exit 1
fi

# 新跑基准（count=3 取均值）
TMP=$(mktemp)
trap 'rm -f "$TMP"' EXIT
go test ./database/ ./cache/ ./orm/ -run '^$' -bench . -benchtime=200000x -count=3 2>/dev/null \
  | grep -E '^Benchmark' > "$TMP" || true

if [[ ! -s "$TMP" ]]; then
  echo "bench-check: 未采集到基准数据" >&2
  exit 1
fi

# 均值提取：$1=名称 $2=迭代 $3=ns/op
mean_of() {
  awk -v name="$1" '$1 ~ "^"name { s += $3; c++ } END { if (c > 0) printf "%.1f", s / c }' "$2"
}

failed=0
for name in BenchmarkQueryBuilderBuild BenchmarkORMMapRow BenchmarkMemoryStoreGetRaw BenchmarkMemoryCacheGet; do
  base=$(mean_of "$name" "$BASELINE")
  new=$(mean_of "$name" "$TMP")
  if [[ -z "$base" || -z "$new" ]]; then
    echo "✗ $name: 基线或新数据缺失 (base=$base new=$new)"
    failed=1
    continue
  fi
  # awk 浮点比较
  verdict=$(awk -v n="$new" -v b="$base" -v t="$TOLERANCE" \
    'BEGIN { if (n > b * t) print "REGRESSED"; else print "ok" }')
  if [[ "$verdict" == "REGRESSED" ]]; then
    echo "✗ $name: 回归 >10%（基线 ${base}ns/op → 现在 ${new}ns/op）"
    failed=1
  else
    echo "✓ $name: ${new}ns/op（基线 ${base}ns/op）"
  fi
done

if [[ "$failed" -ne 0 ]]; then
  echo "bench-check: 存在性能回归" >&2
  exit 1
fi
echo "bench-check: 通过"
