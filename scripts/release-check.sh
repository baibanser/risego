#!/usr/bin/env bash
# 发布前预检（R1）：版本一致 + 工作区检查 + 基础门禁。
# 用法：bash scripts/release-check.sh [--full] [--allow-dirty]
# 不创建标签、不推送；正式发布按 docs/release-checklist.md 手工执行。
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
cd "$ROOT"

FULL=0
ALLOW_DIRTY=0
for arg in "$@"; do
  case "$arg" in
    --full) FULL=1 ;;
    --allow-dirty) ALLOW_DIRTY=1 ;;
    *) echo "未知参数: $arg" >&2; exit 2 ;;
  esac
done

VER=$(bash scripts/version-check.sh | sed -n 's/^version: //p')
if [[ -z "$VER" ]]; then
  echo "release-check: 无法读取版本" >&2
  exit 1
fi

if (( ALLOW_DIRTY == 0 )) && [[ -n "$(git status --porcelain)" ]]; then
  echo "release-check: 工作区不干净；请先提交或在预检时显式加 --allow-dirty" >&2
  git status --short
  exit 1
fi

if git rev-parse -q --verify "refs/tags/${VER}" >/dev/null 2>&1; then
  echo "release-check: 标签 ${VER} 已存在（已发布标签不可复用/移动）" >&2
  exit 1
fi

test -z "$(gofmt -l .)" || { echo "release-check: gofmt 未通过"; gofmt -l .; exit 1; }
go vet ./...
go test ./... -count=1
go test -race ./... -count=1
go run ./internal/doctest -strict ./docs ./examples ./README.md .agents/skills ./internal/templates/appskills
TMP_SURF=$(mktemp)
TMP_S3_SURF=$(mktemp)
TMP_BASE=$(mktemp -d)
trap 'rm -rf "$TMP_SURF" "$TMP_S3_SURF" "$TMP_BASE"' EXIT
go run ./internal/apisurface . "$TMP_SURF"
diff -u api-surface.json "$TMP_SURF"
go run ./internal/apisurface storage/s3 "$TMP_S3_SURF"
diff -u storage/s3/api-surface.json "$TMP_S3_SURF"
REL_TAG=$(git describe --tags --abbrev=0 2>/dev/null || true)
go run ./internal/skillcheck -skills .agents/skills \
  -surface api-surface.json,storage/s3/api-surface.json -version "$VER" -release-tag "$REL_TAG"
go run ./internal/skillcheck -skills internal/templates/appskills \
  -surface api-surface.json,storage/s3/api-surface.json -version "$VER" -release-tag "$REL_TAG"
if BASE=$(bash scripts/api-baseline.sh); then
  if [[ -n "$BASE" ]]; then
    git archive "$BASE" | tar -x -C "$TMP_BASE"
    go run ./internal/apicheck -base "$TMP_BASE" -current .
    go run ./internal/apicheck -base "$TMP_BASE/storage/s3" -current storage/s3
  fi
fi
bash scripts/ai-task-run.sh selfcheck --static
# 发布候选必须满足 --release 版本口径（CHANGELOG 第一段即当前 Version）。
bash scripts/version-check.sh --release

# 与 CI quality 对齐的静态/文档门禁（v2.1.1 评审 P1-3）。
if command -v golangci-lint >/dev/null 2>&1; then
  golangci-lint run
else
  echo "release-check: 需要 golangci-lint（CI 固定 v2.16.0），请先安装后重试" >&2
  exit 1
fi
go run ./internal/doclinks -root .
if command -v mkdocs >/dev/null 2>&1; then
  mkdocs build --strict
else
  echo "release-check: 需要 mkdocs（python3 -m pip install -r requirements-docs.txt），请先安装后重试" >&2
  exit 1
fi
if command -v goreleaser >/dev/null 2>&1; then
  goreleaser release --snapshot --clean
else
  echo "release-check: 未安装 goreleaser，跳过 snapshot dry-run（CI Release 仍会校验）" >&2
fi

if (( FULL == 1 )); then
  go test -coverpkg=./... -coverprofile=/tmp/risego-release-cov.txt ./... >/dev/null
  COV_FILE=/tmp/risego-release-cov.txt bash scripts/coverage-check.sh
  bash scripts/bench-check.sh
fi

echo "release-check: 通过（${VER}）。打标签与推送请按 docs/release-checklist.md 手工执行。"
