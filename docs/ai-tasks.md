# RiseGo AI 开发任务集（T01–T15）

本文件是 AI 代理/维护者评估「模型能否按 RiseGo 推荐路径完成真实开发任务」的统一入口。
任务夹具与验收脚本位于 `scripts/ai-task-run.sh` 与 `scripts/ai-tasks/`；正式结果台账单独维护在
[ai-task-ledger.md](ai-task-ledger.md)，**不写入**真实用户/项目采用台账 [adopters.md](adopters.md)。

## 1. 目标与指标口径

| 指标 | 定义 |
| --- | --- |
| 任务通过 | `check` 返回 0：gofmt、`go vet`、`go build`、默认测试、`-race` 与隐藏验收测试全部通过 |
| 编译/单测/Race | `check` 报告的对应步骤状态（`pass`/`fail`/`not_run`） |
| 任务专项 | 隐藏验收测试覆盖的业务约束（如事务回滚、查询数上界、单飞、并发不超卖） |
| AI 用时 | 从下发任务到 AI 声明完成的外部计时；由执行者用 `exec` 或自报，证据附运行记录 |
| 人工修改次数 | 验收前维护者/用户对 AI 产出的手动编辑次数（0 表示未改） |
| 总判定 | 仅 `check` 返回 0 且人工复核无绕过视为通过；阻塞/未运行不计通过 |
| 证据 | `check --json` 报告、运行日志、起点评测指纹/提交、模型与工具版本 |

**运行协议**：

1. 使用隔离环境与干净起点：`prepare` 复制 seed 到空目录；受试 AI 只能看到 seed 与任务文档，不得读取隐藏验收与参考解。
2. 受试过程可用 `exec <T> --workdir DIR -- <cmd>` 记录纯耗时；`exec` 不参与判定。
3. 完成后由维护者/用户运行 `check`；`check` 在临时副本恢复 `go.mod` 本地 replace、注入隐藏测试并运行全部门禁。
4. 无论通过还是失败都必须登记到 [ai-task-ledger.md](ai-task-ledger.md)；未运行、环境阻塞、自检结果均不得写成正式结果。
5. 公开仓库只能支持**开卷验收**（模型可见仓库示例/文档）；盲测与真实效率对比须在隔离环境执行并保留证据。
6. **隐藏验收契约完备性规则（评审整改新增，适用于后续新任务与修订任务）**：
   - 隐藏验收测试断言的**对外可见契约**——包括响应 JSON 键名/嵌套结构、模板文案或标记片段、函数/结构体签名、路由路径与方法、状态码与错误码——必须在任务下发文档（`TASK.md`）中以明确、无歧义的方式公开写明；不允许把“验收器作者才知道的任意键名/文案/魔法值”留作隐藏考点。
   - 允许隐藏的只有**实现策略与测试数据值**（如验证单飞/事务回滚/并发不超卖时用不同并发输入去测，而不是隐藏业务输出字段名）。
   - 新任务提交评审时必须自查：若把 `TASK.md` 单独交给一个完全未参与出题的开发者，他能否仅凭 `TASK.md` + 公开 API 文档写出必然通过全部断言的输出格式？不能则补齐契约描述后再发题。
   - 结果归因新增两个细分标签（与 `API`/`DOC`/`MODEL`/`PROMPT`/`FIXTURE` 并存使用）：`契约歧义失败`（`TASK.md` 未公开写明的键名/文案/结构差异导致的失败，记为 `FIXTURE`/`PROMPT` 子类，不计入模型能力不足结论）与 `框架 API 易用性失败`（任务契约清晰，但模型因框架 API 命名/概念相近而误用，如把 `orm.Optional.Get` 写成 `.Value`；优先通过公开文档/GoDoc/Skills 改进，不改隐藏断言迎合偶然写法）。v2.1.1 评审起新增 `AI 资产误导/版本不一致失败`（`DOC`/`API` 子类：生成项目 AGENTS.md/Skills 与运行时或依赖版本不一致导致误导），与模型能力失败分开统计。

## 2. 权威规则入口

AI 上下文统一入口（RG20-050）：[docs/ai-context.md](ai-context.md)（首次阅读清单、使用/贡献路径、稳定 API/禁止项/验证命令）。任务实现应优先复用框架现有路径与示例，不凭空发明 API：

- 默认路径唯一权威：[docs/04 §0.1](04-数据库与ORM设计规范.md)
- 包分层/模板约束：[architecture-boundaries.md](architecture-boundaries.md)、[docs/package-layers.json](package-layers.json)
- 事务与 Outbox：[docs/04 §7](04-数据库与ORM设计规范.md)、[queue-contract.md](queue-contract.md) §6、[idempotency.md](idempotency.md)
- 示例矩阵：[examples/README.md](https://github.com/baibanser/risego/blob/main/examples/README.md)（blog-api / multi-module / idempotency / template / plugin-hello）
- Skills：[.agents/skills/](https://github.com/baibanser/risego/tree/main/.agents/skills)（16 个，含 `risego-project`、`risego-database`、`risego-queue`、`risego-cache` 等）

## 3. 任务索引

| 编号 | 别名 | 任务 | 夹具目录 | 外部依赖 | 对应示例 |
| --- | --- | --- | --- | --- | --- |
| T01 | AI-01 | 用户完整 CRUD（PUT/PATCH/DELETE、校验、事务、鉴权） | `scripts/ai-tasks/testdata/T01-user-crud` | PostgreSQL | [blog-api](https://github.com/baibanser/risego/blob/main/examples/blog-api/README.md)、[multi-module](https://github.com/baibanser/risego/blob/main/examples/multi-module/README.md) |
| T02 | AI-02 | 订单 + Outbox 原子写入与幂等消费 | `scripts/ai-tasks/testdata/T02-order-outbox` | PostgreSQL | [blog-api](https://github.com/baibanser/risego/blob/main/examples/blog-api/README.md)、[idempotency](https://github.com/baibanser/risego/blob/main/examples/idempotency/README.md) |
| T03 | AI-03 | 关联列表查询与 N+1 预算 | `scripts/ai-tasks/testdata/T03-relation-list` | PostgreSQL | [blog-api](https://github.com/baibanser/risego/blob/main/examples/blog-api/README.md) |
| T04 | AI-04 | 详情缓存、单飞、失效与并发安全 | `scripts/ai-tasks/testdata/T04-cache-detail` | 无 | [blog-api](https://github.com/baibanser/risego/blob/main/examples/blog-api/README.md) |
| T05 | AI-05 | 并发缺陷修复（库存超卖/数据竞争） | `scripts/ai-tasks/testdata/T05-race-fix` | 无 | 夹具自有（不放入 `examples/`） |
| T06 | AI-06 | 零接线模块与资源 CRUD 全生命周期（三态 PATCH） | `scripts/ai-tasks/testdata/T06-zero-wire-module` | 无 | 模块服务夹具（对应 `make:resource` 生成物约束） |
| T07 | AI-07 | 分页、过滤、排序与边界 | `scripts/ai-tasks/testdata/T07-pagination-filter-sort` | 无 | `paginate.Result` 语义夹具 |
| T08 | AI-08 | TP 风格验证：规则表、场景与消息 | `scripts/ai-tasks/testdata/T08-tp-validation` | 无 | `validate.FromRulesE`/`RuleSet` 夹具 |
| T09 | AI-09 | 路由选项、Fallback、Where 与 PATCH 分流 | `scripts/ai-tasks/testdata/T09-route-options-patch` | 无 | 路由选项与资源/方法分流夹具 |
| T10 | AI-10 | 模板 L1/L2 与分页输出 | `scripts/ai-tasks/testdata/T10-template-l2-pagination` | 无 | 模板 L2/`paginate.Links` 夹具 |
| T11 | AI-11 | TP5.1 旧库迁移：时间戳预设、验证、模板 | `scripts/ai-tasks/testdata/T11-tp51-legacy-migration` | 无 | `WithTP51Timestamps`/`TP51TimestampsTZ` 夹具 |
| T12 | AI-12 | 为既有 API 增加测试且不改变公开行为 | `scripts/ai-tasks/testdata/T12-add-tests-no-api-change` | 无 | 测试增量与行为不变夹具 |
| T13 | AI-13 | PostgreSQL 18 类型集成：ORM 往返与可空更新 | `scripts/ai-tasks/testdata/T13-pg18-orm-integration` | PostgreSQL | `docs/04`/ADR-088 类型矩阵夹具 |
| T14 | AI-14 | 第二模块：依赖边界与同名冲突 | `scripts/ai-tasks/testdata/T14-second-module-boundary-conflict` | 无 | 模块注册/依赖边界夹具 |
| T15 | AI-15 | 文档/示例/Skills 缺陷修复（不改公开 API） | `scripts/ai-tasks/testdata/T15-docs-skills-fix` | 无 | 文档口径修复夹具 |

任务说明：

- [T01-user-crud](ai-tasks/T01-user-crud.md)
- [T02-order-outbox](ai-tasks/T02-order-outbox.md)
- [T03-relation-list](ai-tasks/T03-relation-list.md)
- [T04-cache-detail](ai-tasks/T04-cache-detail.md)
- [T05-race-fix](ai-tasks/T05-race-fix.md)
- [T06-zero-wire-module](ai-tasks/T06-zero-wire-module.md)
- [T07-pagination-filter-sort](ai-tasks/T07-pagination-filter-sort.md)
- [T08-tp-validation](ai-tasks/T08-tp-validation.md)
- [T09-route-options-patch](ai-tasks/T09-route-options-patch.md)
- [T10-template-l2-pagination](ai-tasks/T10-template-l2-pagination.md)
- [T11-tp51-legacy-migration](ai-tasks/T11-tp51-legacy-migration.md)
- [T12-add-tests-no-api-change](ai-tasks/T12-add-tests-no-api-change.md)
- [T13-pg18-orm-integration](ai-tasks/T13-pg18-orm-integration.md)
- [T14-second-module-boundary-conflict](ai-tasks/T14-second-module-boundary-conflict.md)
- [T15-docs-skills-fix](ai-tasks/T15-docs-skills-fix.md)

## 4. 验收脚本常用命令

```bash
bash scripts/ai-task-run.sh list
bash scripts/ai-task-run.sh prepare T01 --workdir /tmp/ai-t01
bash scripts/ai-task-run.sh exec T01 --workdir /tmp/ai-t01 -- go test ./... -count=1
bash scripts/ai-task-run.sh check T01 /tmp/ai-t01 --json /tmp/ai-t01-result.json
bash scripts/ai-task-run.sh selfcheck --static
bash scripts/ai-task-run.sh selfcheck --all      # T01–T03、T13 需要 RISEGO_TEST_PG_DSN
```

退出码约定：`0` 通过；`1` 任务失败或自检发现夹具无区分度/参考解失败；`2` 环境阻塞（如缺少 PostgreSQL）或用法错误。
`check` 不会自动写台账；`selfcheck` 只校准「坏 seed 必失败、参考解必通过」，不是正式任务结果。

`provider` 约定：T01–T03、T13 读取 `RISEGO_TEST_PG_DSN`（例如 `postgres://root:root@localhost:5432/risego_gov_test?sslmode=disable`）；未设置或不可达时 `check` 返回 2（阻塞），不会伪造通过。
