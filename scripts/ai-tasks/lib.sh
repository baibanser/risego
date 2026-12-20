# shellcheck shell=bash
# AI 开发任务验收公共函数（由 scripts/ai-task-run.sh source）。

TASKS_DIR="$ROOT/scripts/ai-tasks"
MANIFEST="$TASKS_DIR/manifest.tsv"

TASK_ID=""
TASK_SLUG=""
TASK_NEEDS_PG=0
TASK_PKG="./..."
TASK_TESTS=""
TASK_ACCEPT_TARGET=""
TASK_DIR=""

usage() {
  cat <<'EOF'
用法：
  bash scripts/ai-task-run.sh list
  bash scripts/ai-task-run.sh prepare <T01..T15> --workdir DIR
  bash scripts/ai-task-run.sh exec <T01..T15> --workdir DIR -- <command...>
  bash scripts/ai-task-run.sh check <T01..T15> DIR [--json FILE]
  bash scripts/ai-task-run.sh selfcheck --static
  bash scripts/ai-task-run.sh selfcheck --all

退出码：0 通过；1 任务失败/自检失败；2 环境阻塞或用法错误。
check 仅在临时副本注入隐藏验收测试并运行检查，不会写入 docs/ai-task-ledger.md。
EOF
}

log() { printf '%s\n' "$*"; }
err() { printf 'ai-task-run: %s\n' "$*" >&2; }

load_task() {
  local id="$1" tid slug pg pkg tests target found=0
  while IFS='|' read -r tid slug pg pkg tests target; do
    [[ -z "$tid" ]] && continue
    [[ "${tid:0:1}" == "#" ]] && continue
    if [[ "$tid" == "$id" ]]; then
      TASK_ID="$tid"
      TASK_SLUG="$slug"
      TASK_NEEDS_PG="$pg"
      TASK_PKG="$pkg"
      TASK_TESTS="$tests"
      TASK_ACCEPT_TARGET="$target"
      TASK_DIR="$TASKS_DIR/testdata/$tid-$slug"
      found=1
      break
    fi
  done <"$MANIFEST"
  [[ "$found" -eq 1 ]]
}

require_tools() {
  local c
  for c in go gofmt python3 bash; do
    if ! command -v "$c" >/dev/null 2>&1; then
      err "缺少必需命令: $c"
      return 2
    fi
  done
}

pg_preflight() {
  if [[ -z "${RISEGO_TEST_PG_DSN:-}" ]]; then
    err "该任务需要 PostgreSQL：请设置 RISEGO_TEST_PG_DSN"
    return 2
  fi
  if ! (cd "$ROOT" && GOTOOLCHAIN=local go run ./scripts/ai-tasks/testdata/pgcheck >/dev/null 2>&1); then
    err "PostgreSQL 不可达（检查 RISEGO_TEST_PG_DSN）"
    return 2
  fi
}

prepare_gomod() {
  local dir="$1"
  [[ -f "$dir/go.mod" ]] || return 1
  python3 - "$dir/go.mod" "$ROOT" <<'PY' || return 1
import sys
path, root = sys.argv[1], sys.argv[2]
text = open(path, encoding="utf-8").read()
text = text.replace("__RISEGO_ROOT__", root)
open(path, "w", encoding="utf-8").write(text)
PY
  (cd "$dir" && GOTOOLCHAIN=local go mod edit \
    -require=github.com/baibanser/risego/v2@v2.0.0 \
    -replace="github.com/baibanser/risego/v2=$ROOT") || return 1
  if [[ ! -f "$dir/go.sum" && -f "$ROOT/go.sum" ]]; then
    cp "$ROOT/go.sum" "$dir/go.sum" || return 1
  fi
}

write_report() {
  local file="$1" id="$2" status="$3" msg="$4"
  [[ -z "$file" ]] && return 0
  mkdir -p "$(dirname "$file")" || return 1
  AI_REPORT_TASK="$id" \
    AI_REPORT_STATUS="$status" \
    AI_REPORT_EXIT="$rc" \
    AI_REPORT_MESSAGE="$msg" \
    AI_REPORT_DURATION="$((SECONDS - check_start))" \
    AI_REPORT_TESTS="${report_tests:-}" \
    AI_STEP_GOFMT="${step_gofmt:-not_run}" \
    AI_STEP_VET="${step_vet:-not_run}" \
    AI_STEP_BUILD="${step_build:-not_run}" \
    AI_STEP_TEST="${step_test:-not_run}" \
    AI_STEP_RACE="${step_race:-not_run}" \
    python3 - "$file" <<'PY'
import json, os, sys
payload = {
    "task": os.environ.get("AI_REPORT_TASK", ""),
    "status": os.environ.get("AI_REPORT_STATUS", ""),
    "exit_code": int(os.environ.get("AI_REPORT_EXIT", "2") or 2),
    "message": os.environ.get("AI_REPORT_MESSAGE", ""),
    "duration_seconds": float(os.environ.get("AI_REPORT_DURATION", "0") or 0),
    "required_tests": [x for x in os.environ.get("AI_REPORT_TESTS", "").split(",") if x],
    "steps": {
        "gofmt": os.environ.get("AI_STEP_GOFMT", "not_run"),
        "vet": os.environ.get("AI_STEP_VET", "not_run"),
        "build": os.environ.get("AI_STEP_BUILD", "not_run"),
        "test": os.environ.get("AI_STEP_TEST", "not_run"),
        "race": os.environ.get("AI_STEP_RACE", "not_run"),
    },
}
with open(sys.argv[1], "w", encoding="utf-8") as f:
    json.dump(payload, f, ensure_ascii=False, indent=2)
    f.write("\n")
PY
}

# 校验 go test -json 输出：必需隐藏测试必须实际 pass，不得 skip 或缺失。
parse_test_json() {
  local file="$1" required="$2"
  python3 - "$file" "$required" <<'PY'
import json, os, sys
path, required_raw = sys.argv[1], sys.argv[2]
required = [x for x in required_raw.split(",") if x]
passed, failed, skipped = set(), set(), set()
if not os.path.exists(path):
    print("missing go test -json output")
    sys.exit(1)
with open(path, encoding="utf-8", errors="replace") as f:
    for line in f:
        line = line.strip()
        if not line.startswith("{"):
            continue
        try:
            ev = json.loads(line)
        except Exception:
            continue
        name = ev.get("Test")
        if not name:
            continue
        name = name.split("/")[0]
        action = ev.get("Action")
        if action == "pass":
            passed.add(name)
        elif action == "fail":
            failed.add(name)
        elif action == "skip":
            skipped.add(name)
missing = [t for t in required if t not in passed]
if failed or skipped or missing:
    print("failed=%s skipped=%s missing=%s" % (sorted(failed), sorted(skipped), missing))
    sys.exit(1)
print("required hidden tests passed: " + ", ".join(required))
PY
}

show_test_output() {
  local file="$1"
  [[ -f "$file" ]] || return 0
  python3 - "$file" <<'PY' | tail -n 40
import json, sys
try:
    with open(sys.argv[1], encoding="utf-8", errors="replace") as f:
        for line in f:
            line = line.strip()
            if not line.startswith("{"):
                continue
            try:
                ev = json.loads(line)
            except Exception:
                continue
            if ev.get("Action") == "output":
                sys.stdout.write(ev.get("Output", ""))
except FileNotFoundError:
    pass
PY
}

cmd_list() {
  if (($# != 0)); then
    err "list 不接受参数"
    return 2
  fi
  printf '%-5s %-14s %-4s %s\n' "ID" "SLUG" "PG" "REQUIRED TESTS"
  local tid slug pg pkg tests target
  while IFS='|' read -r tid slug pg pkg tests target; do
    [[ -z "$tid" ]] && continue
    [[ "${tid:0:1}" == "#" ]] && continue
    printf '%-5s %-14s %-4s %s\n' "$tid" "$slug" "$pg" "$tests"
  done <"$MANIFEST"
}

cmd_prepare() {
  local id="" workdir=""
  while (($#)); do
    case "$1" in
      --workdir)
        [[ $# -ge 2 ]] || { err "--workdir 需要目录参数"; return 2; }
        workdir="$2"
        shift 2
        ;;
      -*)
        err "未知参数: $1"
        return 2
        ;;
      *)
        if [[ -z "$id" ]]; then
          id="$1"
        else
          err "多余参数: $1"
          return 2
        fi
        shift
        ;;
    esac
  done
  if [[ -z "$id" || -z "$workdir" ]]; then
    err "用法: prepare <T01..T15> --workdir DIR"
    return 2
  fi
  load_task "$id" || { err "未知任务: $id"; return 2; }
  if [[ -e "$workdir" ]]; then
    if [[ ! -d "$workdir" ]]; then
      err "workdir 不是目录: $workdir"
      return 2
    fi
    if [[ -n "$(ls -A "$workdir" 2>/dev/null)" ]]; then
      err "workdir 非空，拒绝覆盖: $workdir"
      return 2
    fi
  fi
  mkdir -p "$workdir" || { err "无法创建 workdir: $workdir"; return 2; }
  cp -R "$TASK_DIR/seed/." "$workdir/" || { err "复制 seed 失败"; return 2; }
  prepare_gomod "$workdir" || { err "准备 go.mod 失败"; return 2; }
  log "prepared $TASK_ID ($TASK_SLUG) -> $workdir"
  log "未包含隐藏验收测试与参考解；完成后运行: bash scripts/ai-task-run.sh check $TASK_ID $workdir"
}

cmd_exec() {
  local id="" workdir=""
  local -a run_cmd=()
  while (($#)); do
    case "$1" in
      --workdir)
        [[ $# -ge 2 ]] || { err "--workdir 需要目录参数"; return 2; }
        workdir="$2"
        shift 2
        ;;
      --)
        shift
        run_cmd=("$@")
        break
        ;;
      -*)
        err "未知参数: $1"
        return 2
        ;;
      *)
        if [[ -z "$id" ]]; then
          id="$1"
        else
          err "多余参数: $1"
          return 2
        fi
        shift
        ;;
    esac
  done
  if [[ -z "$id" || -z "$workdir" || ${#run_cmd[@]} -eq 0 ]]; then
    err "用法: exec <T01..T15> --workdir DIR -- <command...>"
    return 2
  fi
  load_task "$id" || { err "未知任务: $id"; return 2; }
  [[ -d "$workdir" ]] || { err "workdir 不存在: $workdir"; return 2; }
  local start elapsed rc=0
  start=$(date +%s)
  (cd "$workdir" && "${run_cmd[@]}") || rc=$?
  elapsed=$(($(date +%s) - start))
  log "exec $TASK_ID finished in ${elapsed}s (exit=$rc)"
  return "$rc"
}

check_task() {
  local id="$1" workdir="$2" json="${3:-}"
  local check_start=$SECONDS
  local status="blocked" msg="" rc=2 tmp="" fmt_out="" parse_out=""
  local report_tests=""
  local step_gofmt="not_run" step_vet="not_run" step_build="not_run" step_test="not_run" step_race="not_run"
  local test_rc=0 race_rc=0 parse_rc=0 race_parse_rc=0 fmt_rc=0
  local vet_rc=0 build_rc=0

  finish() {
    local report_rc=0
    write_report "$json" "$id" "$status" "$msg" || report_rc=$?
    if [[ -n "$tmp" && -d "$tmp" ]]; then
      rm -rf "$tmp"
    fi
    if [[ "$rc" -eq 0 ]]; then
      log "PASS $id: $msg"
    elif [[ "$rc" -eq 1 ]]; then
      err "FAIL $id: $msg"
    else
      err "BLOCKED $id: $msg"
    fi
    if [[ "$report_rc" -ne 0 ]]; then
      err "写入 --json 报告失败: $json"
    fi
    return "$rc"
  }

  if ! load_task "$id"; then
    msg="未知任务: $id"
    finish
    return $?
  fi
  report_tests="$TASK_TESTS"

  if ! require_tools; then
    msg="缺少 go/gofmt/python3 等必需工具"
    finish
    return $?
  fi
  if [[ "$TASK_NEEDS_PG" == "1" ]]; then
    if ! pg_preflight; then
      msg="需要可用的 PostgreSQL（RISEGO_TEST_PG_DSN）"
      finish
      return $?
    fi
  fi
  if [[ ! -d "$workdir" ]]; then
    msg="工作目录不存在: $workdir"
    finish
    return $?
  fi
  tmp=$(mktemp -d "${TMPDIR:-/tmp}/risego-ai-check.XXXXXX") || {
    msg="创建临时目录失败"
    finish
    return $?
  }
  if ! cp -R "$workdir/." "$tmp/"; then
    msg="复制工作目录失败: $workdir"
    finish
    return $?
  fi
  if ! prepare_gomod "$tmp"; then
    status="fail"
    rc=1
    msg="缺少或无法准备 go.mod（已强制恢复 risego 本地 replace）"
    finish
    return $?
  fi
  local acc="$TASK_DIR/acceptance/acceptance_hidden_test.go.txt"
  if [[ ! -f "$acc" ]]; then
    msg="夹具缺失隐藏验收文件: $acc"
    finish
    return $?
  fi
  mkdir -p "$tmp/$(dirname "$TASK_ACCEPT_TARGET")" || {
    msg="无法创建隐藏测试目标目录"
    finish
    return $?
  }
  cp "$acc" "$tmp/$TASK_ACCEPT_TARGET" || {
    msg="注入隐藏验收测试失败"
    finish
    return $?
  }

  fmt_out=$(cd "$tmp" && GOTOOLCHAIN=local gofmt -l . 2>&1) || fmt_rc=$?
  if [[ "$fmt_rc" -eq 0 && -z "$fmt_out" ]]; then
    step_gofmt="pass"
  else
    step_gofmt="fail"
    fmt_out="${fmt_out:-gofmt 解析失败}"
  fi

  vet_rc=0
  (cd "$tmp" && GOFLAGS=-mod=mod GOTOOLCHAIN=local go vet ./...) >"$tmp/.vet.log" 2>&1 || vet_rc=$?
  if [[ "$vet_rc" -eq 0 ]]; then step_vet="pass"; else step_vet="fail"; fi

  build_rc=0
  (cd "$tmp" && GOFLAGS=-mod=mod GOTOOLCHAIN=local go build ./...) >"$tmp/.build.log" 2>&1 || build_rc=$?
  if [[ "$build_rc" -eq 0 ]]; then step_build="pass"; else step_build="fail"; fi

  test_rc=0
  (cd "$tmp" && GOFLAGS=-mod=mod GOTOOLCHAIN=local go test -json ./... -count=1) >"$tmp/.test.json" 2>"$tmp/.test.err" || test_rc=$?
  parse_rc=0
  parse_out=$(parse_test_json "$tmp/.test.json" "$TASK_TESTS") || parse_rc=$?
  if [[ "$test_rc" -eq 0 && "$parse_rc" -eq 0 ]]; then step_test="pass"; else step_test="fail"; fi

  race_rc=0
  (cd "$tmp" && GOFLAGS=-mod=mod GOTOOLCHAIN=local go test -race -json ./... -count=1) >"$tmp/.race.json" 2>"$tmp/.race.err" || race_rc=$?
  race_parse_rc=0
  local race_parse_out
  race_parse_out=$(parse_test_json "$tmp/.race.json" "$TASK_TESTS") || race_parse_rc=$?
  if [[ "$race_rc" -eq 0 && "$race_parse_rc" -eq 0 ]]; then step_race="pass"; else step_race="fail"; fi

  if [[ "$step_gofmt" == "pass" && "$step_vet" == "pass" && "$step_build" == "pass" && "$step_test" == "pass" && "$step_race" == "pass" ]]; then
    status="pass"
    rc=0
    msg="gofmt/vet/build/test/race 与隐藏验收测试全部通过"
  else
    status="fail"
    rc=1
    msg="checks failed: gofmt=$step_gofmt vet=$step_vet build=$step_build test=$step_test race=$step_race"
    if [[ "$step_gofmt" == "fail" ]]; then
      printf 'gofmt 未格式化/解析失败:\n%s\n' "$fmt_out" >&2
    fi
    local lf
    for lf in .vet.log .build.log .test.err .race.err; do
      if [[ -s "$tmp/$lf" ]]; then
        printf -- '--- %s ---\n' "$lf" >&2
        tail -n 20 "$tmp/$lf" >&2
      fi
    done
    if [[ "$step_test" == "fail" ]]; then
      printf -- '--- test summary ---\n%s\n' "$parse_out" >&2
      show_test_output "$tmp/.test.json" >&2
    fi
    if [[ "$step_race" == "fail" ]]; then
      printf -- '--- race summary ---\n%s\n' "$race_parse_out" >&2
      show_test_output "$tmp/.race.json" >&2
    fi
  fi
  finish
  return $?
}

cmd_check() {
  local id="" workdir="" json=""
  while (($#)); do
    case "$1" in
      --json)
        [[ $# -ge 2 ]] || { err "--json 需要文件路径"; return 2; }
        json="$2"
        shift 2
        ;;
      -*)
        err "未知参数: $1"
        return 2
        ;;
      *)
        if [[ -z "$id" ]]; then
          id="$1"
        elif [[ -z "$workdir" ]]; then
          workdir="$1"
        else
          err "多余参数: $1"
          return 2
        fi
        shift
        ;;
    esac
  done
  if [[ -z "$id" || -z "$workdir" ]]; then
    err "用法: check <T01..T15> DIR [--json FILE]"
    return 2
  fi
  check_task "$id" "$workdir" "$json"
  return $?
}

selfcheck_static() {
  local fail=0
  require_tools || return 2
  local f
  for f in docs/ai-tasks.md docs/ai-task-ledger.md docs/adopters.md examples/README.md scripts/ai-task-run.sh scripts/ai-tasks/lib.sh; do
    if [[ ! -f "$ROOT/$f" ]]; then
      err "selfcheck: 缺少 $f"
      fail=1
    fi
  done
  if [[ -f "$ROOT/docs/ai-task-ledger.md" ]]; then
    if grep -Fq '当前状态：待验证（0 条正式记录）' "$ROOT/docs/ai-task-ledger.md" || ! grep -Fq '当前状态：已有首轮真实记录' "$ROOT/docs/ai-task-ledger.md"; then
      err "selfcheck: 台账状态必须为「已有首轮真实记录」（含真实证据且不伪造）"
      fail=1
    fi
  fi
  if [[ -f "$ROOT/docs/adopters.md" ]] && ! grep -Fq 'ai-task-ledger.md' "$ROOT/docs/adopters.md"; then
    err "selfcheck: docs/adopters.md 缺少与 AI 任务台账的交叉链接"
    fail=1
  fi
  if ! bash -n "$ROOT/scripts/ai-task-run.sh" "$TASKS_DIR/lib.sh"; then
    err "selfcheck: 脚本语法错误"
    fail=1
  fi

  local count=0 tid slug pg pkg tests target
  while IFS='|' read -r tid slug pg pkg tests target; do
    [[ -z "$tid" ]] && continue
    [[ "${tid:0:1}" == "#" ]] && continue
    count=$((count + 1))
    if ! load_task "$tid"; then
      err "selfcheck: manifest 行无法加载: $tid"
      fail=1
      continue
    fi
    local doc="docs/ai-tasks/$tid-$slug.md"
    if [[ ! -f "$ROOT/$doc" ]]; then
      err "selfcheck: 缺少任务文档 $doc"
      fail=1
    fi
    if [[ ! -f "$ROOT/docs/ai-tasks.md" ]] || ! grep -Fq "$tid" "$ROOT/docs/ai-tasks.md"; then
      err "selfcheck: docs/ai-tasks.md 未索引 $tid"
      fail=1
    fi
    if [[ -f "$ROOT/examples/README.md" ]] && ! grep -Fq "$tid" "$ROOT/examples/README.md"; then
      err "selfcheck: examples/README.md 未映射 $tid"
      fail=1
    fi
    local seed="$TASK_DIR/seed"
    if [[ ! -f "$seed/go.mod" ]]; then
      err "selfcheck: $tid seed 缺少 go.mod"
      fail=1
    fi
    local acc="$TASK_DIR/acceptance/acceptance_hidden_test.go.txt"
    if [[ ! -f "$acc" ]]; then
      err "selfcheck: $tid 缺少隐藏验收测试"
      fail=1
    else
      local t
      local old_ifs="$IFS"
      IFS=','
      for t in $tests; do
        if ! grep -Fq "func $t(" "$acc"; then
          err "selfcheck: $tid 隐藏验收缺少测试函数 $t"
          fail=1
        fi
      done
      IFS="$old_ifs"
    fi
    if [[ ! -d "$seed/$(dirname "$target")" ]]; then
      err "selfcheck: $tid seed 缺少隐藏测试目标目录 $(dirname "$target")"
      fail=1
    fi
    if [[ ! -f "$TASK_DIR/reference/solve.sh" ]]; then
      err "selfcheck: $tid 缺少 reference/solve.sh"
      fail=1
    elif ! bash -n "$TASK_DIR/reference/solve.sh"; then
      err "selfcheck: $tid reference/solve.sh 语法错误"
      fail=1
    fi
    if [[ -d "$seed" ]]; then
      local unformatted
      unformatted=$(gofmt -l "$seed" 2>&1) || unformatted="gofmt 解析失败: $unformatted"
      if [[ -n "$unformatted" ]]; then
        err "selfcheck: $tid seed 未通过 gofmt: $unformatted"
        fail=1
      fi
    fi
  done <"$MANIFEST"
  if [[ "$count" -ne 15 ]]; then
    err "selfcheck: manifest 应有 15 个任务，实际 $count"
    fail=1
  fi
  if [[ "$fail" -ne 0 ]]; then
    err "selfcheck --static: FAIL"
    return 1
  fi
  log "selfcheck --static: PASS ($count tasks)"
  return 0
}

selfcheck_all() {
  local static_rc=0
  selfcheck_static || static_rc=$?
  if [[ "$static_rc" -ne 0 ]]; then
    return "$static_rc"
  fi
  require_tools || return 2
  local tid slug pg pkg tests target
  while IFS='|' read -r tid slug pg pkg tests target; do
    [[ -z "$tid" ]] && continue
    [[ "${tid:0:1}" == "#" ]] && continue
    load_task "$tid" || return 2
    if [[ "$TASK_NEEDS_PG" == "1" ]]; then
      if ! pg_preflight; then
        err "selfcheck --all: BLOCKED $tid 需要 PostgreSQL"
        return 2
      fi
    fi
    local base rc=0
    base=$(mktemp -d "${TMPDIR:-/tmp}/risego-ai-selfcheck.XXXXXX") || {
      err "selfcheck: 创建临时目录失败"
      return 2
    }
    mkdir -p "$base/seed" "$base/ref"
    cp -R "$TASK_DIR/seed/." "$base/seed/" || { rm -rf "$base"; return 2; }
    cp -R "$TASK_DIR/seed/." "$base/ref/" || { rm -rf "$base"; return 2; }
    bash "$TASK_DIR/reference/solve.sh" "$base/ref" || {
      err "selfcheck: $tid 应用参考解失败"
      rm -rf "$base"
      return 1
    }

    local seed_rc=0
    check_task "$tid" "$base/seed" "$base/seed.json" >"$base/seed.log" 2>&1 || seed_rc=$?
    if [[ "$seed_rc" -eq 2 ]]; then
      err "selfcheck --all: BLOCKED $tid（seed 检查环境不可用）"
      cat "$base/seed.log" >&2 || true
      rm -rf "$base"
      return 2
    fi
    if [[ "$seed_rc" -eq 0 ]]; then
      err "selfcheck --all: $tid 未修改 seed 竟然通过验收（夹具无区分度）"
      cat "$base/seed.log" >&2 || true
      rm -rf "$base"
      return 1
    fi

    local ref_rc=0
    check_task "$tid" "$base/ref" "$base/ref.json" >"$base/ref.log" 2>&1 || ref_rc=$?
    if [[ "$ref_rc" -eq 2 ]]; then
      err "selfcheck --all: BLOCKED $tid（参考解检查环境不可用）"
      cat "$base/ref.log" >&2 || true
      rm -rf "$base"
      return 2
    fi
    if [[ "$ref_rc" -ne 0 ]]; then
      err "selfcheck --all: $tid 参考解未通过验收"
      cat "$base/ref.log" >&2 || true
      rm -rf "$base"
      return 1
    fi
    log "selfcheck $tid ($slug): OK (seed=FAIL, reference=PASS)"
    rm -rf "$base"
  done <"$MANIFEST"
  log "selfcheck --all: PASS（自检仅校准夹具，不写入正式台账）"
  return 0
}

cmd_selfcheck() {
  local mode="${1:-}"
  if [[ "${2:-}" != "" ]]; then
    err "selfcheck 只接受一个模式参数"
    return 2
  fi
  case "$mode" in
    --static) selfcheck_static ;;
    --all) selfcheck_all ;;
    *)
      err "用法: selfcheck --static | --all"
      return 2
      ;;
  esac
}
