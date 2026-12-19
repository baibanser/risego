# RiseGo AI 开发任务集（T01–T05）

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

## 2. 权威规则入口

任务实现应优先复用框架现有路径与示例，不凭空发明 API：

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

任务说明：

- [T01-user-crud](ai-tasks/T01-user-crud.md)
- [T02-order-outbox](ai-tasks/T02-order-outbox.md)
- [T03-relation-list](ai-tasks/T03-relation-list.md)
- [T04-cache-detail](ai-tasks/T04-cache-detail.md)
- [T05-race-fix](ai-tasks/T05-race-fix.md)

## 4. 验收脚本常用命令

```bash
bash scripts/ai-task-run.sh list
bash scripts/ai-task-run.sh prepare T01 --workdir /tmp/ai-t01
bash scripts/ai-task-run.sh exec T01 --workdir /tmp/ai-t01 -- go test ./... -count=1
bash scripts/ai-task-run.sh check T01 /tmp/ai-t01 --json /tmp/ai-t01-result.json
bash scripts/ai-task-run.sh selfcheck --static
bash scripts/ai-task-run.sh selfcheck --all      # T01–T03 需要 RISEGO_TEST_PG_DSN
```

退出码约定：`0` 通过；`1` 任务失败或自检发现夹具无区分度/参考解失败；`2` 环境阻塞（如缺少 PostgreSQL）或用法错误。
`check` 不会自动写台账；`selfcheck` 只校准「坏 seed 必失败、参考解必通过」，不是正式任务结果。

`provider` 约定：T01–T03 读取 `RISEGO_TEST_PG_DSN`（例如 `postgres://root:root@localhost:5432/risego_gov_test?sslmode=disable`）；未设置或不可达时 `check` 返回 2（阻塞），不会伪造通过。
