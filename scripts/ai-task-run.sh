#!/usr/bin/env bash
# RiseGo AI 开发任务验收脚本（T01–T05）。
# 用法：bash scripts/ai-task-run.sh <list|prepare|exec|check|selfcheck> ...
# 退出码：0 通过 / 1 任务失败或自检失败 / 2 环境阻塞或用法错误。
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
# shellcheck source=ai-tasks/lib.sh
source "$ROOT/scripts/ai-tasks/lib.sh"

run_command() {
  local cmd="${1:-}"
  if [[ -z "$cmd" ]]; then
    usage
    return 2
  fi
  shift
  case "$cmd" in
    list) cmd_list "$@" ;;
    prepare) cmd_prepare "$@" ;;
    exec) cmd_exec "$@" ;;
    check) cmd_check "$@" ;;
    selfcheck) cmd_selfcheck "$@" ;;
    -h | --help | help) usage; return 0 ;;
    *)
      err "未知子命令: $cmd"
      usage
      return 2
      ;;
  esac
}

rc=0
run_command "$@" || rc=$?
exit "$rc"
