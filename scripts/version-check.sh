#!/usr/bin/env bash
# 版本一致性校验（R1）：以 cmd/rise/main.go 的 Version 为唯一版本来源。
# 用法：bash scripts/version-check.sh
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
cd "$ROOT"

VER=$(sed -nE 's/^var Version = "(v[0-9]+\.[0-9]+\.[0-9]+)"$/\1/p' cmd/rise/main.go | head -1)
if [[ -z "$VER" ]]; then
  echo "version-check: 无法从 cmd/rise/main.go 解析 var Version" >&2
  exit 1
fi
echo "version: $VER"

fail=0

# CHANGELOG 顶部段
if ! grep -qE "^## \[${VER}\]" CHANGELOG.md; then
  echo "✗ CHANGELOG.md 顶部缺少 [${VER}] 段落" >&2
  fail=1
fi

# README 当前版本声明与 go install
if ! grep -qE "当前版本：\*\*${VER}" README.md; then
  echo "✗ README.md 缺少当前版本 ${VER} 声明" >&2
  fail=1
fi
if ! grep -qE "go install github.com/baibanser/risego/cmd/rise@${VER}" README.md; then
  echo "✗ README.md 的 go install 版本不是 ${VER}" >&2
  fail=1
fi

# docs/index.md 当前版本
if ! grep -qE "当前：${VER}" docs/index.md; then
  echo "✗ docs/index.md 缺少当前版本 ${VER} 声明" >&2
  fail=1
fi

# git 标签不得领先于 Version（存在 .git 时）
if [[ -d .git ]]; then
  while IFS= read -r tag; do
    [[ -z "$tag" ]] && continue
    if [[ "$tag" =~ ^v([0-9]+)\.([0-9]+)\.([0-9]+)$ ]]; then
      cur_major=${VER#v}; cur_major=${cur_major%%.*}
      cur_minor=${VER#v*.}; cur_minor=${cur_minor%%.*}
      cur_patch=${VER##*.}
      t_major=${BASH_REMATCH[1]}; t_minor=${BASH_REMATCH[2]}; t_patch=${BASH_REMATCH[3]}
      newer=0
      if (( t_major > cur_major )); then newer=1
      elif (( t_major == cur_major && t_minor > cur_minor )); then newer=1
      elif (( t_major == cur_major && t_minor == cur_minor && t_patch > cur_patch )); then newer=1
      fi
      if (( newer == 1 )); then
        echo "✗ git 标签 ${tag} 领先于 Version ${VER}" >&2
        fail=1
      fi
    fi
  done < <(git tag --list 'v*' 2>/dev/null || true)
fi

if (( fail != 0 )); then
  echo "version-check: 失败" >&2
  exit 1
fi
echo "version-check: 通过"
