#!/usr/bin/env bash
# 覆盖率阈值检查（Q6：全仓 total 门禁 + 逐包棘轮分项门禁）。
# 用法：MIN_COVERAGE=61 bash scripts/coverage-check.sh
# 依赖：先由 CI 生成 coverage.txt（go test -coverpkg=./... -coverprofile=coverage.txt ./...）
#
# 分项基线：docs/coverage-baseline.txt（每行 `包名<TAB>最低覆盖率`，# 开头为注释）。
# 语义为棘轮（防回归），不是目标值——核心包 ≥80%、数据层 ≥85% 是逐步逼近的
# 目标（见 docs/coverage.md），只允许上调基线、禁止下调。
#
# -coverpkg=./... 会为每个测试二进制重复记录同一代码块：按块位置去重取
# max count（与 go tool cover 的合并语义一致）后按语句数加权聚合：
#   - 顶层包（模块路径首段；仓库根包计为 risego）全部纳入分项棘轮；
#   - 公开子包（如 auth/oidc、auth/rbac 等，含路径分隔符）可按需在基线中
#     单列覆盖值（ADR-102），防止子包回归被同目录高覆盖包平均掩盖。
# cmd/internal/examples 不设基线。
set -euo pipefail

COV_FILE="${COV_FILE:-coverage.txt}"
MIN_COVERAGE="${MIN_COVERAGE:-61}"
BASELINE="${BASELINE:-docs/coverage-baseline.txt}"

# 临时文件使用 mktemp + trap 清理，避免并发工作区共用固定 /tmp 文件名互相覆盖
# 及符号链接预置风险（MAIN-01，ADR-103）。
PKG_TMP=$(mktemp)
trap 'rm -f "$PKG_TMP"' EXIT

if [[ ! -f "$COV_FILE" ]]; then
  echo "coverage-check: 缺少 $COV_FILE（先运行 go test -coverpkg=./... -coverprofile=$COV_FILE ./...）" >&2
  exit 1
fi

# ---- 全仓 total 门禁（既有棘轮）----
total=$(go tool cover -func="$COV_FILE" | awk '/^total:/ {gsub("%","",$3); print $3}')
echo "coverage total: ${total}%（阈值 ${MIN_COVERAGE}%）"
awk -v t="$total" -v m="$MIN_COVERAGE" 'BEGIN { exit !(t >= m) }' || {
  echo "coverage-check: total 回归 — ${total}% < ${MIN_COVERAGE}%" >&2
  exit 1
}

# ---- 分项棘轮（Q6）----
if [[ ! -f "$BASELINE" ]]; then
  echo "coverage-check: 缺少分项基线 $BASELINE" >&2
  exit 1
fi

awk '
NR == 1 && $1 == "mode:" { next }  # profile 头行（v1.4.0 C3 后续：mode 行会产生 tot=0 假包 → 除零）
{
  pos=$1; stmts=$2+0; count=$3+0
  if (!(pos in maxc) || count > maxc[pos]) { maxc[pos]=count; st[pos]=stmts }
}
END {
  for (p in maxc) {
    file=substr(p,1,index(p,":")-1)
    sub(/^github\.com\/baibanser\/risego(\/v2)?\//,"",file)
    # 顶层包聚合
    if (file ~ /\//) top=substr(file,1,index(file,"/")-1); else top="risego"
    if (st[p] > 0) { tot[top]+=st[p]; cov[top]+= (maxc[p]>0 ? st[p] : 0) }
    # 子包（模块相对目录）聚合：仅输出至少两级的子包（auth/oidc 等），
    # 顶层包（file 为 pkg/x.go）不在此重复输出。
    n=split(file, parts, "/")
    if (n > 2) {
      subpkg=parts[1]
      for (i=2; i<n; i++) subpkg=subpkg "/" parts[i]
      if (subpkg !~ /^(internal|cmd|examples)(\/|$)/ && st[p] > 0) {
        ptot[subpkg]+=st[p]; pcov[subpkg]+= (maxc[p]>0 ? st[p] : 0)
      }
    }
  }
  for (k in tot) if (tot[k] > 0) printf "%s %.2f\n", k, 100*cov[k]/tot[k]
  for (k in ptot) if (ptot[k] > 0) printf "%s %.2f\n", k, 100*pcov[k]/ptot[k]
}' "$COV_FILE" > "$PKG_TMP"

failed=0
# 正向：基线中每个包不得低于其基线值（+0.001 容浮点表示误差）
while IFS=$'\t' read -r pkg min; do
  [[ "$pkg" =~ ^# ]] && continue
  [[ -z "${pkg// }" ]] && continue
  cur=$(awk -v p="$pkg" '$1==p {print $2}' "$PKG_TMP")
  if [[ -z "$cur" ]]; then
    echo "✗ $pkg: profile 中无该包（代码被删或包名变更？请核对 ${BASELINE}）"
    failed=1
    continue
  fi
  if awk -v c="$cur" -v m="$min" 'BEGIN { exit !(c + 0.001 >= m) }'; then
    echo "✓ $pkg: ${cur}% >= 基线 ${min}%"
  else
    echo "✗ $pkg: ${cur}% < 基线 ${min}%（分项回归——禁止倒退，请补测试；有意变更须同步下调基线并在 CHANGELOG 说明）"
    failed=1
  fi
done < "$BASELINE"

# 反向：profile 中出现的顶层包必须登记（防绕过）；子包按需在基线单列（ADR-102）
for pkg in $(awk '$1 !~ /\// {print $1}' "$PKG_TMP" | grep -vE '^(cmd|internal|examples)$' || true); do
  if ! grep -q "^${pkg}$(printf '\t')" "$BASELINE"; then
    echo "✗ $pkg: 分项基线缺失（新包请在 $BASELINE 登记初始值）"
    failed=1
  fi
done

if [[ "$failed" != 0 ]]; then
  echo "coverage-check: 分项覆盖率回归" >&2
  exit 1
fi
echo "coverage-check: 通过"
