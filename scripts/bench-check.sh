#!/usr/bin/env bash
# 基准回归检查（总纲 §13.3）：新跑基准与 docs/perf-baseline.txt 比对，
# 任一基准 ns/op 回归 > 10% 即失败。CI 与本地均可执行：
#   bash scripts/bench-check.sh
set -euo pipefail

BASELINE="docs/perf-baseline.txt"
# 容差 1.15（v1.3.3）：共享 runner 上 sub-µs 基准的跨机器 min-of-10 噪声
# 实测可达 ~10%（如 MemoryCacheGet 960 vs 基线 872 = +10.13% 误报）；
# 10%→15% 仅吸收跨机器噪声，真实回归（15%+）仍会被拦截。
TOLERANCE="1.15"

if [[ ! -f "$BASELINE" ]]; then
  echo "bench-check: 缺少基线文件 $BASELINE" >&2
  exit 1
fi

TMP=$(mktemp)
BASE_TMP=$(mktemp)
WT_DIR=""
cleanup() {
  rm -f "$TMP" "$BASE_TMP"
  if [[ -n "$WT_DIR" ]]; then
    git worktree remove --force "$WT_DIR" >/dev/null 2>&1 || rm -rf "$WT_DIR"
  fi
}
trap cleanup EXIT

bench_cmd() {
  local dir="$1"
  (cd "$dir" && go test ./database/ ./cache/ ./orm/ -run '^$' -bench . -benchtime=200000x -count=10 2>/dev/null \
    | grep -E '^Benchmark') || true
}

# 新跑基准（count=10 取最小）
bench_cmd . > "$TMP"
if [[ ! -s "$TMP" ]]; then
  echo "bench-check: 未采集到基准数据" >&2
  exit 1
fi

# 配对基线（优先）：在同一个 runner/机器上测 base ref，避免跨 CPU/负载的静态基线误报。
# CI 传入 BENCH_BASE_REF（PR base sha / push before）；Release workflow_call 无该 env 时
# CI=true 回退 HEAD^（上一提交）作为配对基线。本地默认仍回退 docs/perf-baseline.txt。
BASE_REF="${BENCH_BASE_REF:-}"
# tag push 的 github.event.before 为全零 SHA；PR base 缺失时也可能为空或不可达。
# 无效 base 统一归一为空，避免跳过下面 CI 的 HEAD^ 配对基线回退（v2.0.4 修复）。
if [[ -n "$BASE_REF" ]] && ! git rev-parse --verify --quiet "${BASE_REF}^{commit}" >/dev/null 2>&1; then
  BASE_REF=""
fi
if [[ -z "$BASE_REF" && "${CI:-}" == "true" ]] && git rev-parse --verify --quiet HEAD^ >/dev/null 2>&1; then
  BASE_REF="HEAD^"
fi
PAIRED=0
if [[ -n "$BASE_REF" ]] && git rev-parse --verify --quiet "${BASE_REF}^{commit}" >/dev/null 2>&1; then
  WT_DIR=$(mktemp -d)
  if git worktree add --detach --quiet "$WT_DIR" "$BASE_REF" >/dev/null 2>&1; then
    bench_cmd "$WT_DIR" > "$BASE_TMP"
    if [[ -s "$BASE_TMP" ]]; then
      PAIRED=1
    fi
  fi
fi
if [[ "$PAIRED" -eq 1 ]]; then
  echo "bench-check: 使用配对基线 ${BASE_REF}"
else
  cp "$BASELINE" "$BASE_TMP"
  echo "bench-check: 使用静态基线 ${BASELINE}"
fi

# min 提取（count=3 取最小值）：共享 runner 上单次 ns/op 离群波动可达 20%+，
# 均值会被单次毛刺拉爆导致误报（v1.3.3 DEV-004）；min-of-N 是基准比对的
# 标准实践，判定阈值（10%）不变。
# $1=名称 $2=迭代 $3=ns/op
min_of() {
  awk -v name="$1" '$1 ~ "^"name { if (m == "" || $3 < m) m = $3 } END { if (m != "") printf "%.1f", m }' "$2"
}

failed=0
for name in BenchmarkQueryBuilderBuild BenchmarkORMMapRow BenchmarkMemoryStoreGetRaw BenchmarkMemoryCacheGet; do
  base=$(min_of "$name" "$BASE_TMP")
  new=$(min_of "$name" "$TMP")
  if [[ -z "$base" || -z "$new" ]]; then
    echo "✗ $name: 基线或新数据缺失 (base=$base new=$new)"
    failed=1
    continue
  fi
  # awk 浮点比较
  verdict=$(awk -v n="$new" -v b="$base" -v t="$TOLERANCE" \
    'BEGIN { if (n > b * t) print "REGRESSED"; else print "ok" }')
  if [[ "$verdict" == "REGRESSED" ]]; then
    echo "✗ $name: 回归 >15%（基线 ${base}ns/op → 现在 ${new}ns/op）"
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
