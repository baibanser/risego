#!/usr/bin/env bash
# 生成 starter 项目并执行黑盒安全基线检查（DAST smoke，v1.7.7）：
#   安全响应头、/metrics 令牌鉴权、CSRF 拒绝、404 包络、健康检查。
# 使用 --template api：minimal 默认仅核心层，不含 /metrics 与 CSRF 中间件。
# 用法：bash scripts/dast-baseline.sh
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
TMP=$(mktemp -d "${TMPDIR:-/tmp}/risego-dast-XXXXXX")
PID=""
cleanup() {
  if [[ -n "$PID" ]]; then kill "$PID" 2>/dev/null || true; wait "$PID" 2>/dev/null || true; fi
  rm -rf "$TMP"
}
trap cleanup EXIT

cd "$ROOT"
go build -o "$TMP/rise" ./cmd/rise
(cd "$TMP" && "$TMP/rise" new app --module dastapp --template api >/dev/null)
PROJ="$TMP/app"
cd "$PROJ"
go mod edit -replace "github.com/baibanser/risego/v2=$ROOT"
go mod tidy >/dev/null 2>&1
go build -o "$TMP/server" .

PORT=$(python3 - <<'PY'
import socket
s = socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1]); s.close()
PY
)
TOKEN="dast-token-$$"
APP_ADDR="127.0.0.1:$PORT" METRICS_TOKEN="$TOKEN" "$TMP/server" serve >"$TMP/server.log" 2>&1 &
PID=$!
BASE="http://127.0.0.1:$PORT"

status() { curl -sS -o "$TMP/body" -w "%{http_code}" "$@"; }
fail() { echo "✗ dast-baseline: $1" >&2; [[ -f "$TMP/body" ]] && cat "$TMP/body" >&2; [[ -f "$TMP/server.log" ]] && tail -20 "$TMP/server.log" >&2; exit 1; }

for _ in $(seq 1 100); do
  code=$(curl -s -o /dev/null -w "%{http_code}" "$BASE/api/v1/healthz" || true)
  [[ "$code" == "200" ]] && break
  sleep 0.1
done
[[ "$code" == "200" ]] || fail "服务未启动 (healthz=$code)"

# 健康检查
[[ "$(status "$BASE/api/v1/healthz")" == "200" ]] || fail "healthz 应 200"

# /metrics 无令牌 → 401；带令牌 → 200 且安全头齐全
[[ "$(status "$BASE/metrics")" == "401" ]] || fail "无令牌 /metrics 应 401"
headers=$(curl -sS -D - -o "$TMP/metrics" -H "Authorization: Bearer $TOKEN" "$BASE/metrics")
[[ "$headers" == *" 200"* ]] || fail "带令牌 /metrics 应 200"
for h in "X-Content-Type-Options: nosniff" "X-Frame-Options: DENY" "Content-Security-Policy:" "Strict-Transport-Security:" "Referrer-Policy:"; do
  grep -qi "$h" <<<"$headers" || fail "响应缺少安全头 $h"
done
grep -q "risego_http_requests_total" "$TMP/metrics" || fail "/metrics 缺少业务指标"

# CSRF：跨站风格 POST（无令牌/错误令牌）→ 403
[[ "$(status -X POST -H "Content-Type: application/json" -d '{"a":1}' "$BASE/api/v1/healthz")" == "403" ]] || fail "无 CSRF 令牌 POST 应 403"
[[ "$(status -X POST -H "Content-Type: application/json" -H "X-Csrf-Token: wrong" -d '{"a":1}' "$BASE/api/v1/healthz")" == "403" ]] || fail "错误 CSRF 令牌应 403"

# 404 包络
[[ "$(status "$BASE/definitely-missing")" == "404" ]] || fail "未知路由应 404"
grep -q '"code":"not_found"' "$TMP/body" || fail "404 应为规范错误包络"

echo "dast-baseline: 通过（healthz/metrics-auth/security-headers/csrf/404）"
