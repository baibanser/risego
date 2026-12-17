# ADR-037：框架侧 P0 治理（PostgreSQL 18 兼容、嵌套事务边界与 After Hook 契约）

- 状态：已采纳（v1.7.13，替代未完成发布的 v1.7.12）
- 日期：2026-12-17
- 影响文档：README、docs/04-数据库与ORM设计规范、docs/05-实施与质量验收规范、docs/queue-contract、docs/idempotency、docs/observability、docs/release-checklist、docs/en/quick-start、docs/coverage、llms.txt、mkdocs.yml、ci.yml、examples
- 依据：企业级审查优先级矩阵与 2026-12-17 治理评审结论

## 背景

审查优先级矩阵（P0）确认框架侧存在以下待治理项：

1. PostgreSQL 18 兼容未经 CI 验证：CI integration job 仅使用 `postgres:16-alpine`，Doctor 不校验服务器版本，文档仅声明 PostgreSQL 16。
2. 嵌套事务（SAVEPOINT）清理错误被静默丢弃（`ROLLBACK TO SAVEPOINT`/`RELEASE SAVEPOINT` 失败无感知），且 40001/40P01 序列化/死锁错误可被外层捕获后继续提交，违反“序列化失败需整事务重试”的语义。
3. ORM After Hook 在 SQL 已执行后调用并返回错误，但未在文档/godoc 中明确“错误不会自动回滚写入”，且钩子覆盖矩阵（哪些写方法触发/不触发）未登记，调用方易按“失败未写入”直接重试。
4. Transactional Outbox（`queue.DispatchTx`）已有实现但缺少强制标准与端到端示例；`examples/blog-api` 仍采用“先落库后 `DispatchDB`”的经典丢失窗口。
5. 幂等处理仅有“handler 责任”的原则声明，缺少 HTTP `Idempotency-Key`、消费端 inbox/CAS、支付回调与反模式的标准文档及可运行示例。
6. v1.7.11 起 1.x 公共 API 冻结（ADR-036），治理不得移除/改名导出符号或改公开签名。

## 结论

### 1. PostgreSQL 16/18 支持矩阵（无导出 API 变更）

- CI `integration` job 增加 `pg: ["16", "18"]` 矩阵（失败不中断其余版本），集成测试与 `-race` 在两个版本执行；覆盖率棘轮仅在 PG16 执行以保持基线口径。
- `rise doctor` 的 `pingDB` 查询 `current_setting('server_version_num')::int`，低于 160000 返回明确错误；作为 CLI 行为补充，不涉及导出 API。
- 文档支持矩阵统一为 PostgreSQL 16 / 18 验证矩阵。本地 PostgreSQL 18（root/root）实跑结果为本次验收依据。

### 2. 嵌套事务边界加固（`database`，无导出签名变更）

- `Tx` 增加未导出根事务状态（`root` + `broken`）；嵌套清理失败、`SAVEPOINT` 创建失败、成功路径 `RELEASE` 失败或内层返回序列化冲突/死锁（`isSerializationFailure`）时标记根事务 broken。
- `DB.Transaction` 在提交前检查 broken：即使外层捕获内层错误并返回 nil，也回滚并返回 broken 原因。
- 清理使用独立超时（`context.WithoutCancel` + 5s）；清理失败不再静默丢弃，顶层返回 `internal_error` 并用 `errors.Join` 保留原始业务错误与清理错误为 cause，原始错误仍可经 `errors.Is` 追溯；普通 40001/40P01 保留 `db.deadlock` 以便 `WithRetry` 识别。
- 普通内层错误保持 CORE-005 契约（返回调用方；捕获后外层可提交；透传整体回滚）；panic 路径清理失败同样标记 broken 后重抛。
- 修正文档/注释的嵌套深度告警描述为“超过三层（创建第 4 层）Warn”。

### 3. ORM After Hook 失败语义锁定（v1.x 不变，文档+测试）

- 明确并锁定当前行为，不改钩子签名/返回/回滚行为（1.x 冻结）：
  - `Before*` 在 SQL 前执行，返回 error 中止操作且 SQL 不执行；
  - `After*` 在 SQL 后执行，返回 error 原样返回且**不自动回滚**已执行写入；非事务调用下写入已持久化，MUST NOT 当作未写入直接重试；需回滚 MUST 在 `DB.Transaction` 内调用并透传错误；
  - 首个返回 error 的同类钩子中止后续同类钩子；钩子 panic 不隔离；
  - 覆盖矩阵：`Create`/`Save`/`Delete`/`Restore` 触发；`CreateAll`/`UpdateByID`/`UpdateByIDs`/`DeleteByIDs`/`Builder.Upsert` 及 Builder 批量 Update/Delete 不触发。
- `orm/hooks.go` godoc、`docs/04 §5.1`、README 同步；新增真实 PostgreSQL 测试覆盖非事务持久化、事务内透传回滚、首错中止与 `UpdateByID` 不触发。
- 2.0 再评估是否提供自动事务包络或新的 After Hook 安全 API。

### 4. Transactional Outbox 标准与示例

- `docs/queue-contract.md` 新增 §6“关键业务事件（Transactional Outbox）标准”：关键事件 MUST 在显式事务内 `queue.DispatchTx`；MUST NOT 用 `event.Bus`/`tx.OnCommit`/先提交后投递承载关键事件；handler MUST 幂等；payload/Unique/重试/trace/指标/运维要求。
- `examples/blog-api` 的 `PostService.Create` 改为单事务写 post + `queue.DispatchTx`，移除“先落库后 `DispatchDB`”丢失窗口；新增 PG 测试验证任务同事务写入与投递失败回滚。

### 5. 幂等处理规范与示例

- 新增 `docs/idempotency.md`：框架边界（at-least-once、不提供 exactly-once）、HTTP `Idempotency-Key` 状态机、消费端唯一键/CAS/inbox/Redis 局限、支付回调与退款建议、`WithRetry`/事务组合、反模式。
- 新增 `examples/idempotency/`：基于 PostgreSQL 唯一键 + `database.Transaction` 的最小幂等实现与测试（重放、载荷冲突、失败回滚可重试、并发同 key 仅执行一次、参数校验）；定位为业务层示例，不新增框架公共 API。
- `mkdocs.yml`、`llms.txt`、README 文档索引与 `docs/observability.md` 交叉链接同步。

### 6. 延后事项

- 框架侧 P1/P2：队列失败运维指标/CLI 补强、Doctor 多实例部署检查、备份恢复与迁移回滚演练清单、业务级 OTel 示例与 DB OTel 集成评估。
- 妙音门业务侧：多城市数据范围权限、预约并发控制、账务并发扣款、支付回调/退款可靠性（不在本次框架仓库范围）。
- 发布版本号与发布 CHANGELOG 段未在本次变更；后续补丁版本发布时按 `scripts/version-check.sh` 同步版本声明与 CHANGELOG。

## 兼容性与升级说明

- **导出 API**：无新增/移除/改名/签名变更；`api-surface.json` 应保持无 diff。
- **行为变化**：嵌套事务清理失败或序列化/死锁错误会使根事务不可提交并返回错误（此前清理错误被忽略、序列化错误可能被外层捕获后提交）；Doctor 对 PostgreSQL <16 返回失败。建议以 `database.WithRetry` 包裹需要重试的整个根事务。
- **文档/示例**：新增/更新文档与示例包；`docs/snapshots/` 不修改。
- **验证**：本地 PostgreSQL 18 下运行全量单元/集成/race、doctest strict、API surface、版本一致性及文档样例测试，结果记录于 `docs/audit-2026-12-17.md`。
