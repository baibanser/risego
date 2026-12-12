# v1.0.0 发布清单（总纲 §15.5 / M10）

## 发布流程

1. **CHANGELOG 校验**：`## [v1.0.0]` 段落存在且完整（本仓库 CI 可加 step：`grep -q "## \[v1.0.0\]" CHANGELOG.md`）。
2. **门禁全绿**（§13.5）：
   - `go test ./... -race -count=1` ✅（CI）
   - S01–S20 ✅（docs/security-checklist.md）
   - 性能预算 ✅（docs/performance.md，allocs 修订已记录）
   - doctest ✅（-strict）；api-surface 再生成无 diff ✅；api-surface diff 兼容门禁 ✅（ADR-015，移除即失败）
   - `gorelease`：✅ 见下方记录（首个版本无基线，无破坏性变更）
3. **文档快照**：`docs/snapshots/v1.0.0/`（本目录上一级，随版本冻结）。
4. **发布**：`git tag v1.0.0 && git push --tags` → goreleaser（CI 或本机 `goreleaser release --clean`）→ 校验 checksums.txt → pkg.go.dev 索引确认。
5. **安全发布**：SECURITY.md 渠道生效；占位邮箱替换为实际邮箱（v1.0.0 发布前 MUST）。

## gorelease 记录（2026-12-11 执行）

```
$ go run golang.org/x/exp/cmd/gorelease@latest -version=v1.0.0 -base=none
# summary
v1.0.0 is a valid semantic version for this release.
```

结果：✅ 门禁 #6 通过。首版无基线（`-base=none`，远端仓库尚未推送导致
自动查找基线失败属预期）；后续版本以 v1.0.0 为基线，minor 禁止破坏性
变更（§15.4），判定以 gorelease 报告为准。

## O01–O07 终态复核（总纲附录 C）

| 编号 | 结论 | 状态 |
| --- | --- | --- |
| O01 | MIT（已冻结，LICENSE 在库） | ✅ |
| O02 | github.com/baibanser/risego（go.mod 已定） | ✅ |
| O03 | facade 不提供 | ✅ 已关闭 |
| O04 | 英文目录级 + 核心四章（docs/en/） | ✅ v1.0.0 交付 |
| O05 | Redis 队列 v1.1 | ✅ 排期确认 |
| O06 | Go 最低 1.24 | ✅（go.mod = 1.24） |
| O07 | Windows 构建矩阵 + 尽力支持 | ✅（CI + goreleaser 含 windows） |

## 试点项目生产预发（M10 退出标准）

需真实环境执行（本仓库无法代办）。核对单：

- [ ] 试点项目 `go get github.com/baibanser/risego@v1.0.0` 构建通过
- [ ] 预发环境：PostgreSQL 16 + Redis 7；`migrate` 执行成功（advisory lock 日志正常）
- [ ] `queue:work` + `schedule:run` 独立进程运行，优雅停机（SIGTERM）顺序日志符合 §11.5
- [ ] `/metrics` 被 Prometheus 抓取（十项 risego_* 指标出现）
- [ ] `/readyz` 在 DB/Redis 故障演练时返回 503 并恢复
- [ ] OTel trace 上报正常（X-Trace-Id 响应头出现）
- [ ] 一次完整的发布回滚演练（回滚到上一版本无残留迁移）
- [ ] 结果记录到 CHANGELOG v1.0.0「试点」小节

## P0 缺陷

无（M10 门禁执行时全量测试/race/doctest/端到端全绿，见 CHANGELOG rc.1 → v1.0.0）。
