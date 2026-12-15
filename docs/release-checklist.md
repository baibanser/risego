# 发布清单（通用流程）

适用于 v1.0.0 起的每个版本。逐版本实绩见「历史发布记录」；v1.0.0 专用的
O01–O07 终态复核与试点预发核对单保留在文末，作为历史基线。

## 1. 发布流程

### 1.1 CHANGELOG 校验

- 存在对应段落且内容完整（Added/Changed/Fixed + 升级说明）：

  ```bash
  VERSION=v1.4.0
  grep -q "## \[$VERSION\]" CHANGELOG.md
  ```

- 行为契约变化（默认值、状态码、错误码、静默语义）必须写入「升级说明」。
- 有意 BREAKING 必须附 ADR 与迁移说明，并在段落标题或条目中标注 `BREAKING`。

### 1.2 门禁全绿（CI quality + integration，文档 05 §9）

- `gofmt -l .` 无输出、`go vet ./...`、`golangci-lint run`。
- `go test ./... -count=1` 与 `go test -race ./...` 零失败、零告警。
- `-tags integration`（CI services：PostgreSQL 16 + MySQL 8）通过。
- 覆盖率双轨棘轮：`scripts/coverage-check.sh`（`docs/coverage-baseline.txt`）；
  integration 口径（`docs/coverage-baseline-int.txt`）。
- S01–S20（[安全清单](security-checklist.md)）全部有用例。
- 基准门禁：`scripts/bench-check.sh`（[性能基线](performance.md)）。
- `go run ./internal/doctest -strict ./docs ./examples`。
- api-surface 再生成无 diff，且 `-diff` 兼容门禁通过（ADR-015，移除/改名导出符号即失败）。
- `mkdocs build --strict`（文档链接与导航完整）。

### 1.3 文档同步

- `README.md`：当前版本、`go install ...@vX.Y.Z`、已知限制、ADR 索引范围。
- `docs/index.md`：当前版本。
- `CHANGELOG.md` 中引用的 ADR 文件真实存在，ADR 索引与实际文件一致。
- `docs/coverage.md` 与两份基线文件同版本更新（数值变化须说明原因）。

### 1.4 打 tag 与产物

```bash
git tag vX.Y.Z && git push --tags   # 触发 docs.yml 构建发布文档站点
goreleaser release --clean          # 六平台 CLI 产物 + checksums.txt
```

校验 `checksums.txt` 后确认 pkg.go.dev 索引可访问。

### 1.5 文档快照策略

- 仅 **major（`x.0.0`）** 冻结 `docs/snapshots/<version>/`；minor/patch 以
  CHANGELOG + git tag 作为历史，不复制文档（避免重复内容与 doctest 双份漂移）。
- `docs/snapshots/v1.0.0/` 为历史门禁基线，保留只读，不再更新。

## 2. API 兼容性判定（ADR-015）

- `gorelease` 自 2026-12 起停止使用（x/exp 归档态、依赖模块代理语义），
  判定统一以 `internal/apisurface -diff` 为准，基线取 PR merge-base 或上个 tag。
- 移除/改名导出符号即 CI 失败；有意 BREAKING 须 ADR + CHANGELOG 迁移说明，
  并显式设置 `API_SURFACE_ALLOW_REMOVALS=1` 放行（需评审）。
- v1.0.0 首版曾执行 `gorelease -version=v1.0.0 -base=none`（输出
  “v1.0.0 is a valid semantic version for this release.”），仅存档，不再作为门禁依据。

## 3. 历史发布记录

| 版本 | 日期 | 主题 | API 兼容判定 |
| --- | --- | --- | --- |
| v1.0.0 | 2026-12-11 | 门禁全绿、双语文档、稳定 API | gorelease `-base=none`（首版，历史存档） |
| v1.1.0 | 2026-12-11 | config / ORM 关联 / Redis 队列 / SQLite | 两次 BREAKING（政策例外，CHANGELOG 已记录） |
| v1.1.2 | 2026-12-11 | 覆盖率阈值固化 + 中梯队修复 | 同上 |
| v1.2.0 | 2026-12-11 | MySQL 方言（ADR-012）、UUID 补全 | 无移除 |
| v1.3.0 | 2026-12-11 | RBAC 主线（ADR-013） | 无移除 |
| v1.3.1–v1.3.2 | 2026-12-12 | docs 站点、非 pgx 事务（ADR-014） | 无移除 |
| v1.3.3 | 2026-12-12 | 安全专项 SEC-001~004 | 无移除 |
| v1.3.4 | 2026-12-12 | 稳定性收官（Redis 队列/限流/锁/门禁/blog-api） | 无移除 |
| v1.4.0 | 2026-12-13 | DX / ORM / 队列 Outbox / 方言 / 可观测性（ADR-016~020） | 无移除（新增符号已登记 surface） |
| v1.5.0 | 2026-12-13 | 生态基础：plugin / storage-s3 / Skills 门禁 / Starter 模板 | 无移除；cache Incr 行为修正见 CHANGELOG 升级说明 |
| v1.6.0 | 2026-12-16 | 模板系统（`view` M1–M4，ADR-022/023）+ 核心架构加固（App/事务/Session/Queue） | 无移除（新增 34 个导出符号已登记 surface）；行为收紧见 CHANGELOG 升级说明 |
| v1.6.1 | 2026-12-16 | 可靠性修复与队列租约所有权（ADR-024：FencedBackend/ClaimToken、Redis Lua 原子化、租约尝试次数、Cache/Storage/JWT/View/CLI 加固） | 无移除（新增符号已登记 surface）；签名收紧与行为变更见 CHANGELOG 升级说明 |
| v1.7.0 | 2026-12-16 | 架构加固与观测边界（ADR-025：Auth Policy、ORM/DB 适配与拆分、ShutdownConfig/OnCommit 池、Session CAS、Plugin/Config、Lease Renewal、Schedule/SMTP） | 无移除（新增 35 个导出符号已登记 surface）；受控变更见 CHANGELOG 升级说明 |
| v1.7.1 | 2026-12-16 | 查询接口去 pgx（BREAKING）+ 剩余审计项闭环（ADR-026：真实 Redis 集成门禁、OnCommit 自动排空、Plugin 弱引用清理、config:check 输出） | 无符号移除（保留符号名）；查询接口返回类型 BREAKING 见 ADR-026/CHANGELOG 迁移说明 |
| v1.7.2 | 2026-12-16 | 正确性修复与请求体上限（ADR-027：Fresh 单锁、Redis 全局 seq ID、CursorPaginate 保留条件、占位符构建期化、Session 冲突合并、WithMaxUpload 总上限） | 无移除；新增 `QueryBuilder.Clone/ResetOrderBy` 已登记 surface；行为变化见 CHANGELOG 升级说明 |
| v1.7.3 | 2026-12-16 | 安全基线（ADR-028：ServerConfig/安全头/CORS、双层登录限流、JWT 轮换/吊销、Argon2 边界、CSRF/Session/readyz、上传/静态/SMTP 加固） | 无移除；新增安全选项/构造器已登记 surface；行为收紧见 CHANGELOG 升级说明 |
| v1.7.4 | 2026-12-16 | 性能与可观测性（ADR-029：validate 去锁、中间件预编译、路由索引/固定标签、限流分片/O(1) Redis、SQL 热路径、队列调度优化、Session 节流、错误映射前移） | 无移除；新增 `database.WithSlowQueryThreshold` 已登记 surface；行为变化见 CHANGELOG 升级说明 |
| v1.7.5 | 2026-12-16 | 生命周期、ORM/DB 边界与工程化（ADR-030：RunContext/WithListener、停机预算统一、ORM 观测、跨方言错误映射、适配器配置、metrics 采集器、config 严格化、starter 安全接线） | 无移除；新增导出符号已登记 surface；行为变化见 CHANGELOG 升级说明 |

## 4. O01–O07 终态复核（v1.0.0 冻结）

| 编号 | 结论 | 状态 |
| --- | --- | --- |
| O01 | MIT（已冻结，LICENSE 在库） | ✅ |
| O02 | github.com/baibanser/risego（go.mod 已定） | ✅ |
| O03 | facade 不提供 | ✅ 已关闭 |
| O04 | 英文目录级 + 核心四章（docs/en/） | ✅ v1.0.0 交付，随 minor 同步 |
| O05 | Redis 队列 v1.1 | ✅ v1.1.0 交付（ADR-008） |
| O06 | Go 最低 1.24（v1.3.3 起上调 1.27，原 D15 废止） | ✅ |
| O07 | Windows 构建矩阵 + 尽力支持 | ✅（CI + goreleaser 含 windows） |

## 5. 试点项目生产预发（v1.0.0 退出标准，保留为模板）

需真实环境执行（本仓库无法代办）。核对单：

- [ ] 试点项目 `go get github.com/baibanser/risego@vX.Y.Z` 构建通过
- [ ] 预发环境：PostgreSQL 16 + Redis 7；`migrate` 执行成功（advisory lock 日志正常）
- [ ] `queue:work` + `schedule:run` 独立进程运行，优雅停机（SIGTERM）顺序日志符合 §11.5
- [ ] `/metrics` 被 Prometheus 抓取（risego_* 指标出现）
- [ ] `/readyz` 在 DB/Redis 故障演练时返回 503 并恢复
- [ ] OTel trace 上报正常（`X-Trace-Id` 响应头出现）
- [ ] 一次完整的发布回滚演练（回滚到上一版本无残留迁移）
- [ ] 结果记录到对应版本 CHANGELOG 的「试点」小节

## 6. P0 缺陷

- v1.0.0 发布时无（全量测试/race/doctest/端到端全绿，见 CHANGELOG rc.1 → v1.0.0）。
- 后续版本的缺陷与修复记录以 CHANGELOG 对应段落为准。
