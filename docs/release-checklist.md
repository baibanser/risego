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
- `-tags integration`（CI services：PostgreSQL 18 + Redis 7）通过。
- 覆盖率双轨棘轮：`scripts/coverage-check.sh`（`docs/coverage-baseline.txt`）；
  integration 口径（`docs/coverage-baseline-int.txt`）。
- S01–S20（[安全清单](security-checklist.md)）全部有用例。
- 基准门禁：`scripts/bench-check.sh`（[性能基线](performance.md)）。
- `go run ./internal/doctest -strict ./docs ./examples ./README.md .agents/skills ./internal/templates/appskills`。
- api-surface 再生成无 diff（根模块 + `storage/s3`）；API 兼容性由 `internal/apicheck`（`x/exp/apidiff` 类型语义比对，ADR-095）校验，基线取 `.release-baseline` 指向的最近成功 Release tag（PR 与 tag 统一口径），移除/改名导出符号或签名不兼容变更即失败；v2.x 内不存在绕过旁路。
- `mkdocs build --strict`（文档链接与导航完整）。
- 生命周期联动：`go test -tags integration -run 'TestLifecycle' . -count=1`（真实 PostgreSQL/Redis/Queue/Scheduler）通过。
- AI 任务夹具：`scripts/release-check.sh` 运行 `selfcheck --static`；CI integration（PostgreSQL 18 矩阵）运行 `selfcheck --all`，仅校准夹具且不写 `docs/ai-task-ledger.md`。

### 1.3 文档同步

- `README.md`：当前版本、`go install ...@vX.Y.Z`、已知限制、ADR 索引范围。
- `docs/index.md`：当前版本。
- `CHANGELOG.md` 中引用的 ADR 文件真实存在，ADR 索引与实际文件一致。
- `docs/coverage.md` 与两份基线文件同版本更新（数值变化须说明原因）。

### 1.4 打 tag 与产物（先验证候选提交，后打 tag；v2.1.1 评审 P1-3）

发布硬门槛在打 tag 之前执行，推荐路径：

1. 将版本提交（`Version`、CHANGELOG 首段、README/docs 版本声明；`.release-baseline` 保持为上一成功发布版本）推送到 `main`，确认 `main` 的完整 CI/docs/security 已通过；
2. 在 GitHub Actions 手动触发 `Release` 工作流并输入待发布版本（如 `v2.1.2`）：`verify`（完整复用 CI）与 `security` 全绿后，`candidate` job 校验 `version-check.sh --release` 并执行 `goreleaser release --snapshot --clean` dry-run，**全部通过才在同一 commit 创建并推送 tag**，随后 `release` job 发布产物；
3. 本地预检：`bash scripts/release-check.sh --full`（已包含 `golangci-lint run` v2.16.0、`internal/doclinks`、`mkdocs build --strict`、`version-check.sh --release`、`skillcheck` 与 `apicheck`；本地已安装 `goreleaser` 时追加 snapshot dry-run）；
4. 不要手工执行本地 `goreleaser release --clean`（发布产物仅由 GitHub Release 工作流产出，经 `environment: release` 保护与 cosign keyless 签名）；
5. 发布成功后在下一版本提交中把 `.release-baseline` 更新为本次成功发布的 tag（失败/废弃 tag 不得写入），确保 PR 与 tag 的 `apicheck` 基线始终指向最近一次通过 CI/Release 的正式版本。

校验 `checksums.txt` 后确认 pkg.go.dev 索引可访问。

- **标签只增不改**：已推送的 `v*` 标签禁止移动或删除。历史 `v1.7.5`/`v1.7.6`
  曾指向同一提交（版本常量仍为 v1.7.5）属历史异常；后续按新版本递增发布，
  不再复用/移动旧标签。
- 发布前运行 `go test ./cmd/rise -run TestVersion` 与 `bash scripts/version-check.sh`：
  校验 `Version`、README/docs、README `go install @version`、CHANGELOG 顶部与 git 标签不领先常量；
  发布 job 使用 `bash scripts/version-check.sh --release`，额外要求 `CHANGELOG.md` 第一条二级标题即当前 `Version` 段落。
- `bash scripts/release-check.sh [--full]` 为发布前本地预检（工作区干净、标签未占用、版本一致、
  gofmt/vet/单测/race/doctest/apisurface/`apicheck`/`skillcheck`/`version-check --release`/`golangci-lint`/`doclinks`/`mkdocs --strict`；`--full` 追加覆盖率与基准门禁）；脚本不自动打 tag/push；
  tag 已创建后的发布 job 不重复调用该脚本，由完整 CI 依赖与 `--release` 版本校验承担等价门禁。
- GB 供应链（v1.7.9 起，v2.1.1 评审 P1-3 调整为候选验证后打 tag）：`Release` 工作流支持 `workflow_dispatch` 输入待发布版本，`verify` 完整复用 `ci.yml`、`security` 复用 `security.yml`，全绿后 `candidate` job 执行 `version-check.sh --release` + `goreleaser release --snapshot --clean` dry-run 才在同一已验证 commit 创建 tag；push tag 路径保留完整 `verify`/`security` 安全网；随后 `release` job（`environment: release`）再执行 `scripts/version-check.sh --release` 并运行 goreleaser；发布 job 绑定 `environment: release`（需在 GitHub 仓库设置保护规则/审批）；使用 syft 生成 SBOM 并以
  cosign keyless（bundle 格式）签名 `checksums.txt` 为 `checksums.txt.sigstore.json`；本地/维护者按 release 页面产物校验：
  `cosign verify-blob --certificate-identity 'https://github.com/baibanser/risego/.github/workflows/release.yml@refs/tags/<tag>' --certificate-oidc-issuer 'https://token.actions.githubusercontent.com' --bundle checksums.txt.sigstore.json checksums.txt`、
  `sha256sum -c checksums.txt`；SBOM 可使用 `syft`/SCA 工具读取。
- Go 支持策略（ADR-052）：**最低 Go 1.27，坚持 1.27**；CI 质量 job 以 `GOTOOLCHAIN=local` 固定验证 1.27.x，PG18+Redis 集成使用 1.27.x，macOS 运行 `-short` 单测、Windows 执行构建；不承诺低于 1.27 的 Go 或其它 OS/架构完整测试（欢迎 issue/PR）；Go 最低版本调整仅在 minor 评审显式决策。
- 本地未安装 `mkdocs` 时，CI `docs` job 执行 `mkdocs build --strict` 作为文档门禁。

### 1.5 文档快照策略

- 仅 **major（`x.0.0`）** 冻结 `docs/snapshots/<version>/`；minor/patch 以
  CHANGELOG + git tag 作为历史，不复制文档（避免重复内容与 doctest 双份漂移）。
- `docs/snapshots/v1.0.0/` 为历史门禁基线，保留只读，不再更新。

## 2. API 兼容性判定（ADR-015）

- `gorelease` 自 2026-12 起停止使用；v2.0.5 起 API 兼容性判定统一由 `internal/apicheck`
  （`golang.org/x/exp/apidiff` 基于 `go/types` 的类型语义比对，ADR-095）与
  `internal/apisurface`（`go/packages` 全深度 `api-surface.json` 事实源一致性）共同完成。
  基线由 `scripts/api-baseline.sh` 解析：优先使用仓库受控指针 `.release-baseline`（最近一次通过
  CI/Release 的正式版本 tag），PR 与 tag 触发统一口径，避免 merge-base 或失败/废弃 tag 污染基线；
  指针缺失时回退历史启发式，无历史基线时显式跳过并提示；基线源码通过 `git archive` 干净导出。
- 移除/改名导出符号或任何 `apidiff` 判定为不兼容的变更即 CI 失败（含跨包同名移动、参数/返回值/结构体字段签名变化）。
  v2.x 内 **不存在** 可放行 BREAKING 的仓库变量或本地环境变量（`compatgate` 强制校验模块路径 `/vN` 主版本真实递增）。
  仅有计划升 major（如 `/v2` → `/v3`）且合入新 ADR（不得复用 ADR-092）时，才可在手动触发工作流时传入 `breaking_adr`。
- 嵌套独立 module `storage/s3` 同样受 `apicheck` 门禁：CI 与 `scripts/release-check.sh` 从根模块执行
  `go run ./internal/apicheck -base "$BASE_DIR/storage/s3" -current storage/s3`（模块路径无 `/vN` 视为 major=1）。
- v1.7.11（ADR-036）：v1.7.10 在 1.x 内移除 MySQL/SQLite/Dialect API 记为历史兼容例外；自 v1.7.11 起恢复 tag 触发 API 门禁（不再跳过 `refs/tags/v*`），1.x 仅允许增量符号，重点禁止移除/改名/签名不兼容变更。
- v1.7.12（ADR-037）：框架侧 P0 治理，无导出 API 变更（`api-surface.json` 无 diff）；CI integration job 增加 PostgreSQL 16/18 双版本矩阵，覆盖率棘轮仅 PG16；Action 上质量口径覆盖率门禁因 `schedule 91.45% < 92.9%` 失败，标签保留不移动，以 v1.7.13 替代发布。
- v1.7.13（ADR-037 替代发布）：补 `schedule` 确定性覆盖率用例，本地 `schedule 100%`、质量口径 total 82.9% 门禁通过；其余内容同 v1.7.12，无导出 API 变更。
- v1.0.0 首版曾执行 `gorelease -version=v1.0.0 -base=none`（输出
  “v1.0.0 is a valid semantic version for this release.”），仅存档，不再作为门禁依据。
- **SemVer 与弃用政策（ADR-031）**（历史政策，已由 ADR-095 取代）：1.x 内禁止 BREAKING（公开签名、返回类型、
  导出符号移除/改名）；弃用必须标注 `// Deprecated:` 并至少保留 2 个 minor
  过渡期；移除/改名仅在 2.0 且附 ADR；`API_SURFACE_ALLOW_REMOVALS=1` 仅允许
  在 major 分支且对应 ADR 已合入时使用（现行规则见上：v2.x 内不存在本地/仓库变量放行，仅模块路径主版本递增 + 新 ADR 窗口）。

### 2.1 发布前人工治理检查（GitHub 仓库设置，无法仅靠仓库文件强制）

- [ ] 分支保护启用：`main` 要求 PR + 至少 1（关键路径建议 2）名评审通过 + 必需 CI 检查（quality/integration/docs/security）
- [ ] API 兼容门禁核验：确认仓库 Settings → Variables 中**不再存在** `API_SURFACE_ALLOW_REMOVALS` / `API_SURFACE_BREAKING_ADR` 常驻放行变量（ADR-095 后 CI 已不读取，保留只会误导评审）；major 发布若涉及 BREAKING，确认模块路径已升 `/v<major>`、新 ADR 已合入且手动触发时传入 `breaking_adr`；`storage/s3` 保留独立 module path 并同样受 `apicheck` 门禁
- [ ] BREAKING 放行 ADR 人工确认：`apicheck` 仅校验 ADR 文件存在且非 ADR-092，不校验新近性；每次放行需人工确认 `apicheck` 输出的 ADR 标题为本次变更新增/更新的裁决 ADR，并经 ADR CODEOWNERS 评审通过（ADR-095）
- [ ] CODEOWNERS 生效：ADR/安全/发布/数据层/认证目录变更由所有者评审
- [ ] 发布 tag 由受保护分支创建；Release workflow 使用 `id-token: write` 完成 cosign keyless 签名
- [ ] 外部渗透测试/安全评审完成（记录范围、日期与未关闭项；Critical/High 清零）
- [ ] **真实外部预发验收门槛（下一 minor 版本 v2.1.0 起作为发布硬门槛）**：在干净的新应用项目中（`rise new` 从零生成，未对框架源码打本地补丁）接入**真实预发 PostgreSQL 与 Redis**，完成至少一条核心业务链路的预发部署冒烟（迁移 → 启动 → CRUD/认证 → 队列 Outbox 投递 → 优雅停机重启）；若有外部采用团队试用，将项目名、日期、环境、RiseGo 版本、已知限制如实追加到 `docs/adopters.md`（未执行前保持现有“待验证（0 条记录）”如实声明，禁止伪造采用记录或把 `selfcheck`/本机单测替代外部预发证据）。**当前状态（v2.1.1 复审记录）：v2.1.0/v2.1.1 发布时未留存干净项目预发冒烟证据，该硬门槛尚待补齐；下一次正式发布前必须完成并把证据链接写入发布说明与 `docs/audit/`，否则不得发布。**
- [ ] 声明 LTS 版本（如适用）：更新 SUPPORT.md / 本文件终止日期
- [ ] 确认依赖更新（dependabot）与安全公告无未处置的 Critical/High

## 3. 历史发布记录

> v1.7.14–v1.7.17 已发布记录的完整说明见 `CHANGELOG.md` 与 `README.md` 版本摘要；v1.7.18 于 2026-12-19 因 CI lint/mkdocs 门禁失败未完成发布（标签保留不移动），由 v1.7.19 替代发布。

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
| v1.7.7 | 2026-12-16 | 企业级加固：阻断缺陷清零与发布治理（ADR-031：逐层错误映射、CSRF 私有标记、嵌套事务 panic 回滚、事务错误分类、非 pgx Ping/Close、Redis 锁 TTL、内存缓存并发、PG 空队列 Lag、脚手架配置严格化、`Context.ServeHTTP`、CRUD 204、版本/文档门禁） | 无移除；新增 `(*Context).ServeHTTP` 已登记 surface；行为变化见 CHANGELOG 升级说明 |
| v1.7.7（未完成发布） | 2026-12-16 | 企业级加固与阶段 2 能力（ADR-031/032/033）；Release 因 Cosign 签名参数失败 | 标签保留不移动；替代版本 v1.7.8 |
| v1.7.8 | 2026-12-16 | CI 修复：Cosign bundle 签名、GolangCI 告警清零 | 无 API/行为变化；使用 v1.7.8 产物替代 v1.7.7 |
| v1.7.9 | 2026-12-17 | 评审整改与安全加固（ADR-034：正确性/稳定性、数据层默认与显式超时/重试、迁移 checksum/预构建/锁超时、OIDC JWKS、API 语义签名门禁、Release verify+security、ORM 分页上限 100、脚手架默认鉴权与文档一致性） | 无符号移除；新增导出符号已登记 surface；行为变化见 CHANGELOG 升级说明 |
| v1.7.10 | 2026-12-17 | PostgreSQL 单库收口（ADR-035）：移除 MySQL/SQLite 适配器、Dialect 抽象与非 pgx 路径，依赖移除 mysql/sqlite 驱动；测试改用隔离 schema 本地 PostgreSQL；修复 ORM UUID 映射与 session SaveVersion 参数编号 | BREAKING：移除导出符号（ADR-015 major≥2 放行条件未满足，1.x 门禁会拦截）；迁移说明见 CHANGELOG v1.7.10 |
| v1.7.11 | 2026-12-17 | 企业级审查整改与 1.x API 冻结（ADR-036：数据库超时/取消映射 504/499、Remember panic 隔离、队列停机 drain（WithShutdownTimeout）、指标 method 归一、异步审计排空与 panic 隔离、OIDC 状态清理、Starter 安全默认、状态码/边界校验、gosec）；数据层覆盖率四包 ≥85%、示例烟雾测试 | 无兼容变更；新增 queue.WithShutdownTimeout；记录 v1.7.10 为历史例外并恢复 tag API 门禁；分项覆盖率基线上调（database 87.5/migrate 85.0/orm 89.0/queue 86.0） |
| v1.7.12（未完成发布） | 2026-12-17 | 框架侧 P0 治理（ADR-037：PostgreSQL 16/18 支持矩阵与 Doctor 最低版本校验、嵌套事务 broken/清理/序列化语义、ORM After Hook 失败契约锁定、Transactional Outbox 标准与 blog-api 示例、幂等规范与 `examples/idempotency`） | 无导出 API 变更（surface 无 diff）；Release/CI 因质量口径覆盖率门禁 `schedule 91.45% < 92.9%` 失败；标签保留不移动；替代版本 v1.7.13 |
| v1.7.13 | 2026-12-17 | 替代发布：同 v1.7.12 + `schedule` 确定性覆盖率用例（ADR-037） | 无导出 API 变更；本地 PG18 集成/竞态/覆盖率、质量口径覆盖率（schedule 100%，total 82.9%）、doctest、mkdocs strict、lint、版本一致性通过；嵌套事务行为变化见 CHANGELOG 升级说明 |
| v1.7.18（未完成发布） | 2026-12-19 | 评审整改与治理收尾（ADR-041–052）；Release 因 `golangci-lint` 与 `mkdocs build --strict` 门禁失败 | 标签保留不移动；替代版本 v1.7.19 |
| v1.7.19 | 2026-12-19 | 替代发布：同 v1.7.18 + CI lint 修复（ineffassign/staticcheck/unused）与 mkdocs 严格链接修复（docs/01 adopters 链接） | 无移除/0 签名变更，新增 159 导出符号（1.x 兼容）；本地全量单测/race/集成/覆盖率/基准/doctest/golangci-lint/mkdocs strict/API 门禁通过 |
| v1.7.20（未完成发布） | 2026-12-19 | 第二轮复审整改与 CRUD 生成器增强（ADR-053–057）；Release 因 CI `golangci-lint`（staticcheck SA1019）、`mkdocs build --strict`（docs/04 内联代码链接解析）与 OIDC 测试样本偶发失败 | 标签保留不移动；替代版本 v1.7.21 |
| v1.7.21（未完成发布） | 2026-12-19 | 替代发布 v1.7.20（CI lint/mkdocs/OIDC 修复）；Release 因 quality `--short` 查询超时测试偶发失败与分项覆盖率门禁（crypt 93.02<93.4、orm 88.83<89.0、migrate 84.89<85.0、idempotency 85.28<87.9）失败 | 标签保留不移动；替代版本 v1.7.22 |
| v1.7.22（未完成发布） | 2026-12-19 | 替代发布 v1.7.21（测试稳定性与覆盖率修复）；Release 因 CI 服务容器拉取 `public.ecr.aws` postgres/redis 镜像触发 `Data limit exceeded` 失败 | 标签保留不移动；替代版本 v1.7.23 |
| v1.7.23 | 2026-12-19 | 替代发布：同 v1.7.22 + CI service 容器镜像改用 `mirror.gcr.io/library/*`（postgres 16/18-alpine、redis 7-alpine），避开 ECR Public 数据配额与 Docker Hub 鉴权/限流 | 无移除/0 签名变更，新增 8 个导出符号（1.x 兼容）；`release-check --full`、mkdocs strict、镜像 manifest 可达性验证通过 |
| v1.8.0（未完成发布） | 2026-12-20 | v1.8 治理发布（ADR-062–072） | Release/Security 因 DAST 脚本在默认 minimal 模板下 `/metrics` 404 失败；标签保留不移动；替代版本 v1.8.1 |
| v1.8.2 | 2026-12-20 | 示例配置文档完善：blog-api `config/*.yaml` 全量配置项注释/默认值/环境变量说明；database 连接池与 JWT audience 可配置；新增配置加载测试 | 无公开 API 变更（api-surface 无 diff）；`release-check --full`、全量/race/集成/doctest/双 surface/lint/mkdocs/selfcheck/DAST 通过 |
| v1.8.1 | 2026-12-20 | 替代发布：同 v1.8.0 治理内容 + DAST 脚本显式 `--template api`（minimal 不含 /metrics/CSRF） | 公开导出 API 兼容（0 移除/0 签名变更）；全量/race/集成/doctest/双 surface/lint/mkdocs/selfcheck/DAST/release-check --full 通过 |
| v1.7.24 | 2026-12-19 | 多模块与 ORM 开发体验专项整改（阶段一至三，ADR-058–061）：模块路由/`--dir`/原子生成/`make:module`/多模块示例；CRUD PUT/PATCH 三态与 `:nullable`；查询严格范围模式 opt-in、租户关系 fail-closed、ORM 文档示例 doctest 校验 | 无移除/0 签名变更，新增 8 个导出符号（1.x 兼容）；`release-check`、全量/race/集成/doctest/mkdocs strict/API 门禁通过 |
| v2.0.1 | 2026-12-21 | 生产级质量收尾整改（安全扫描 fail-open、ADR/文档校准、版本工程、验证矩阵）；PostgreSQL 支持范围收窄为 18 | 无公开 API 移除/签名变更；本地验证矩阵与 `v1.8.2 → v2.0.1` 升级样例通过，见 `docs/audit/v2.0.1-verification.md` |
| v2.0.2 | 2026-12-21 | ORM 与 PostgreSQL 18 深度专项审计整改：无符号整型主键 Save panic、CreateAll 部分失败影响行数、批量 ID 去重、深层嵌入字段构造期报错；新增开发手册 | 无公开 API 移除/签名变更；行为变更见 CHANGELOG 升级说明与 `docs/migration/v1-to-v2.md` §7；门禁与验证证据见 `docs/audit/v2.0.2-verification.md` |
| v2.1.2（未完成发布） | 2026-12-26 | 复审治理（ADR-098）与数据层专项审查治理（ADR-099）：`.env` 加载/AI 资产与 CLI JSON 门禁对齐；迁移双向 checksum 与先规划后执行、写路径 fail-closed、JSONPath 类型化、缓存锁命名空间隔离、观测与 Schema 收口 | CI quality 分项覆盖率棘轮回归（config/cli/migrate），标签保留不移动；替代版本 v2.1.3 |
| v2.1.3 | 2026-12-26 | 替代发布：同 v2.1.2 治理内容 + 补齐 config/cli/migrate 覆盖率回归测试 | 无移除/0 签名变更（纯增量新增）；行为收紧见 CHANGELOG v2.1.2 升级说明；验证记录见 `docs/audit/v2.1.1-remediation.md` |
| v2.1.4（未完成发布） | 2026-12-26 | 综合评审治理（ADR-100/101/102/103）：数据层专项与复审残余、架构/性能/统一性与基础设施双链、四维正确性/安全/性能/可维护性整改 | CI quality 与 cross-platform (macOS) 的 `migrate/review_v213_test.go` 两用例失败（catalog 查询未隔离 schema、未遵循 `-short`）；标签保留不移动；替代版本 v2.1.5 |
| v2.1.5 | 2026-12-26 | 替代发布：同 v2.1.4 治理内容 + 修复 `migrate/review_v213_test.go` 测试隔离与 `-short` 门禁 | 无移除/0 签名变更（纯增量新增）；行为收紧见 CHANGELOG v2.1.4 升级说明 |
| v2.1.6 | 2026-12-26 | 官方示例按 v2.1.5 推荐默认路径重建：blog-api 六份严格配置与 Redis 缓存/基础设施双链/资源关闭钩子、multi-module 模块级配置与可选 ORM、idempotency 改用框架可选包、插件与模板契约对齐 | 无公开 API 或行为变更（`api-surface.json` 无 diff）；示例内部函数签名调整见 CHANGELOG v2.1.6 升级说明 |

## 4. O01–O07 终态复核（v1.0.0 冻结）

| 编号 | 结论 | 状态 |
| --- | --- | --- |
| O01 | MIT（已冻结，LICENSE 在库） | ✅ |
| O02 | github.com/baibanser/risego/v2（go.mod 已定） | ✅ |
| O03 | facade 不提供 | ✅ 已关闭 |
| O04 | 英文目录级 + 核心四章（docs/en/） | ✅ v1.0.0 交付，随 minor 同步 |
| O05 | Redis 队列 v1.1 | ✅ v1.1.0 交付（ADR-008） |
| O06 | 最低 Go 1.27（坚持 1.27；原 1.24/D15 已废止，CI `GOTOOLCHAIN=local` 验证 1.27.x，ADR-052） | ✅ |
| O07 | Windows 构建矩阵 + 尽力支持 | ✅（CI + goreleaser 含 windows） |

## 5. 试点项目生产预发（v1.0.0 退出标准，保留为模板）

需真实环境执行（本仓库无法代办）。核对单：

- [ ] 试点项目 `go get github.com/baibanser/risego/v2@vX.Y.Z` 构建通过
- [ ] 预发环境：PostgreSQL 18（v2.0.1 起支持范围收窄为 18）+ Redis 7；`migrate` 执行成功（advisory lock 日志正常）
- [ ] `queue:work` + `schedule:run` 独立进程运行，优雅停机（SIGTERM）顺序日志符合 §11.5
- [ ] `/metrics` 被 Prometheus 抓取（risego_* 指标出现）
- [ ] `/readyz` 在 DB/Redis 故障演练时返回 503 并恢复
- [ ] OTel trace 上报正常（`X-Trace-Id` 响应头出现）
- [ ] 一次完整的发布回滚演练（回滚到上一版本无残留迁移）
- [ ] 结果记录到对应版本 CHANGELOG 的「试点」小节

## 6. P0 缺陷

- v1.0.0 发布时无（全量测试/race/doctest/端到端全绿，见 CHANGELOG rc.1 → v1.0.0）。
- 后续版本的缺陷与修复记录以 CHANGELOG 对应段落为准。
