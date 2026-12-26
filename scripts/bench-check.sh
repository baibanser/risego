#!/usr/bin/env bash
# 基准回归检查（总纲 §13.3）：新跑基准与基线比对，任一基准 ns/op 或 allocs/op
# 回归 > 15% 即失败（ADR-102）。覆盖数据库/缓存/ORM/根包 HTTP·路由
# 与 view 模板基准。CI 与本地均可执行：
#   bash scripts/bench-check.sh           # 本地默认与同机 HEAD 配对（无 git 时用静态基线）
#   bash scripts/bench-check.sh --static  # 强制使用 docs/perf-baseline.txt 静态基线
set -euo pipefail

BASELINE="docs/perf-baseline.txt"
# 容差 1.15（v1.3.3）：共享 runner 上 sub-µs 基准的跨机器 min-of-10 噪声
# 实测可达 ~10%（如 MemoryCacheGet 960 vs 基线 872 = +10.13% 误报）；
# 10%→15% 仅吸收跨机器噪声，真实回归（15%+）仍会被拦截。
TOLERANCE="1.15"

FORCE_STATIC=0
for arg in "$@"; do
  case "$arg" in
    --static) FORCE_STATIC=1 ;;
    *)
      echo "bench-check: 未知参数 $arg（仅支持 --static）" >&2
      exit 2
      ;;
  esac
done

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

# 门禁基准清单：数据层 4 + 根包 HTTP/路由 4 + view 模板 7（ADR-102）。
BENCH_NAMES=(
  BenchmarkQueryBuilderBuild
  BenchmarkORMMapRow
  BenchmarkMemoryStoreGetRaw
  BenchmarkMemoryCacheGet
  BenchmarkHTTPRouterDispatch
  BenchmarkHTTPMiddlewareChain
  BenchmarkContextPerRequest
  BenchmarkRouteMatchContext
  BenchmarkNewCompile
  BenchmarkRenderSimpleMap
  BenchmarkRenderConditionLoop
  BenchmarkRenderInclude
  BenchmarkRenderExtend
  BenchmarkRenderGlobals
  BenchmarkRenderParallel
)

# bench_cmd <dir> <outfile>：运行门禁基准并写入 outfile。
# 任何一次 go test 失败（编译错误/基准 panic/测试失败）都返回非零，不再吞错（MAIN-02）。
bench_cmd() {
  local dir="$1" out="$2"
  (
    cd "$dir" || exit 1
    # 数据层 + 根包：固定迭代 200000x，count=10 取 min
    go test ./database/ ./cache/ ./orm/ . -run '^$' \
      -bench '^(BenchmarkQueryBuilderBuild|BenchmarkORMMapRow|BenchmarkMemoryStoreGetRaw|BenchmarkMemoryCacheGet|BenchmarkHTTPRouterDispatch|BenchmarkHTTPMiddlewareChain|BenchmarkContextPerRequest|BenchmarkRouteMatchContext)$' \
      -benchmem -benchtime=200000x -count=10 || exit $?
    # view 模板：编译/渲染耗时更高，20000x count=5 控制门禁时长
    go test ./view -run '^$' \
      -bench '^(BenchmarkNewCompile|BenchmarkRenderSimpleMap|BenchmarkRenderConditionLoop|BenchmarkRenderInclude|BenchmarkRenderExtend|BenchmarkRenderGlobals|BenchmarkRenderParallel)$' \
      -benchmem -benchtime=20000x -count=5 || exit $?
  ) > "$out" 2>&1
}

# 新跑基准（ns/op 与 allocs/op 均取 min-of-N）
if ! bench_cmd . "$TMP"; then
  echo "bench-check: 当前工作区基准执行失败（详见输出）" >&2
  sed -n '1,160p' "$TMP" >&2 || true
  exit 1
fi
if [[ ! -s "$TMP" ]]; then
  echo "bench-check: 未采集到基准数据" >&2
  exit 1
fi

# 配对基线（优先）：在同一个 runner/机器上测 base ref，避免跨 CPU/负载的静态基线误报。
# CI 传入 BENCH_BASE_REF（PR base sha / push before）；Release workflow_call 无该 env 时
# CI=true 回退 HEAD^（上一提交）。本地默认优先使用同机 HEAD 配对；--static 显式使用
# docs/perf-baseline.txt（无 git 可用时也回退静态基线）。
BASE_REF="${BENCH_BASE_REF:-}"
# tag push 的 github.event.before 为全零 SHA；PR base 缺失时也可能为空或不可达。
# 无效 base 统一归一为空，避免跳过下面 CI 的 HEAD^ 配对基线回退（v2.0.4 修复）。
if [[ -n "$BASE_REF" ]] && ! git rev-parse --verify --quiet "${BASE_REF}^{commit}" >/dev/null 2>&1; then
  BASE_REF=""
fi
if [[ -z "$BASE_REF" && "${CI:-}" == "true" ]] && git rev-parse --verify --quiet HEAD^ >/dev/null 2>&1; then
  BASE_REF="HEAD^"
fi
if [[ "$FORCE_STATIC" -eq 0 && -z "$BASE_REF" ]] && git rev-parse --verify --quiet HEAD >/dev/null 2>&1; then
  BASE_REF="HEAD"
fi
PAIRED=0
if [[ "$FORCE_STATIC" -eq 0 && -n "$BASE_REF" ]]; then
  if ! git rev-parse --verify --quiet "${BASE_REF}^{commit}" >/dev/null 2>&1; then
    echo "bench-check: 配对基线 ${BASE_REF} 不可解析" >&2
    exit 1
  fi
  WT_DIR=$(mktemp -d)
  if ! git worktree add --detach --quiet "$WT_DIR" "$BASE_REF" >/dev/null 2>&1; then
    echo "bench-check: 创建配对基线 worktree 失败（base=${BASE_REF}）" >&2
    exit 1
  fi
  if ! bench_cmd "$WT_DIR" "$BASE_TMP"; then
    echo "bench-check: 配对基线（${BASE_REF}）基准执行失败，不回退静态基线" >&2
    sed -n '1,160p' "$BASE_TMP" >&2 || true
    exit 1
  fi
  if [[ ! -s "$BASE_TMP" ]]; then
    echo "bench-check: 配对基线（${BASE_REF}）未采集到基准数据" >&2
    exit 1
  fi
  PAIRED=1
fi
if [[ "$PAIRED" -eq 1 ]]; then
  echo "bench-check: 使用配对基线 ${BASE_REF}"
else
  if [[ "$FORCE_STATIC" -eq 1 ]]; then
    echo "bench-check: 使用静态基线 ${BASELINE}（--static）"
  else
    echo "bench-check: 使用静态基线 ${BASELINE}"
  fi
  cp "$BASELINE" "$BASE_TMP"
fi

# min 提取（count=10 / view count=5 取最小值）：共享 runner 上单次 ns/op 离群波动
# 可达 20%+，均值会被单次毛刺拉爆导致误报（v1.3.3 DEV-004）；min-of-N 是基准比对
# 的标准实践，判定阈值 15% 不变（ADR-102 修正过时注释）。
# $1=名称 $2=文件 $3=字段下标（3=ns/op，7=allocs/op；-benchmem 输出含 B/op 列）
min_field() {
  awk -v name="$1" -v field="$3" '
    ($1 == name || index($1, name "-") == 1) {
      v = $field + 0
      if (m == "" || v < m) m = v
    }
    END { if (m != "") { if (field == 3) printf "%.1f", m; else printf "%.0f", m } }
  ' "$2"
}

failed=0
for name in "${BENCH_NAMES[@]}"; do
  new_ns=$(min_field "$name" "$TMP" 3)
  new_alloc=$(min_field "$name" "$TMP" 7)
  if [[ -z "$new_ns" || -z "$new_alloc" ]]; then
    echo "✗ $name: 新数据缺失 (ns=$new_ns allocs=$new_alloc)"
    failed=1
    continue
  fi
  base_ns=$(min_field "$name" "$BASE_TMP" 3)
  base_alloc=$(min_field "$name" "$BASE_TMP" 7)
  # 配对基线（旧版本）可能不含新增基准：打印 SKIP，不拿跨机静态基线时间误比对。
  if [[ "$PAIRED" -eq 1 && ( -z "$base_ns" || -z "$base_alloc" ) ]]; then
    echo "SKIP $name: 配对基线 ${BASE_REF} 无该基准条目（新增基准，跳过跨机静态比对）"
    continue
  fi
  if [[ -z "$base_ns" || -z "$base_alloc" ]]; then
    echo "✗ $name: 基线缺失 (ns=$base_ns allocs=$base_alloc)"
    failed=1
    continue
  fi
  ns_verdict=$(awk -v n="$new_ns" -v b="$base_ns" -v t="$TOLERANCE" \
    'BEGIN { if (n > b * t) print "REGRESSED"; else print "ok" }')
  alloc_verdict=$(awk -v n="$new_alloc" -v b="$base_alloc" -v t="$TOLERANCE" \
    'BEGIN { if (b <= 0) { print (n > 0 ? "REGRESSED" : "ok") } else { print (n > b * t ? "REGRESSED" : "ok") } }')
  if [[ "$ns_verdict" == "REGRESSED" ]]; then
    echo "✗ $name: ns/op 回归 >15%（基线 ${base_ns}ns/op → 现在 ${new_ns}ns/op）"
    failed=1
  elif [[ "$alloc_verdict" == "REGRESSED" ]]; then
    echo "✗ $name: allocs/op 回归 >15%（基线 ${base_alloc} → 现在 ${new_alloc}）"
    failed=1
  else
    echo "✓ $name: ${new_ns}ns/op, ${new_alloc} allocs/op（基线 ${base_ns}ns/op, ${base_alloc} allocs/op）"
  fi
done

if [[ "$failed" -ne 0 ]]; then
  echo "bench-check: 存在性能回归" >&2
  exit 1
fi
echo "bench-check: 通过"
