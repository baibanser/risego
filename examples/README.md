# RiseGo 官方示例索引

本目录列出仓库内可运行的官方示例、覆盖能力与对应 AI 开发任务。
示例中的业务代码展示「框架推荐用法」；AI 任务说明见 [docs/ai-tasks.md](../docs/ai-tasks.md)，
正式评测台账见 [docs/ai-task-ledger.md](../docs/ai-task-ledger.md)（与真实项目采用台账 [docs/adopters.md](../docs/adopters.md) 分开）。

## 示例矩阵

| 示例 | 覆盖能力 | 运行 / 测试 | 对应 AI 任务 | 外部依赖 / 说明 |
| --- | --- | --- | --- | --- |
| [blog-api](blog-api/README.md) | 全栈 CRUD、RBAC、用户 PUT/PATCH/DELETE 与投影校验、用户详情缓存与失效、文章列表 `include` 声明式关联、业务写 + Outbox 同事务、Web MVC | `go test -short ./examples/blog-api/... -count=1`；PG 集成：`go test -tags integration ./examples/blog-api/... -count=1` | T01、T02、T03、T04 | 集成测试需 PostgreSQL；缓存为单实例内存实现（生产用 Redis） |
| [multi-module](multi-module/README.md) | 多模块目录与依赖边界、模块级配置 `config/<module>.yaml`、跨模块接口注入、ORM 双后端、`rootroutes.RequireAuth` 接线 | `go test ./examples/multi-module/... -count=1`；PG 集成：`go test -tags integration ./examples/multi-module/... -count=1` | T01（模块化结构与边界参照） | 默认内存仓储无需外部服务；集成测试需 PostgreSQL |
| [idempotency](idempotency/README.md) | 幂等键状态机、唯一键抢占、同 key 载荷冲突、失败回滚、并发等待重放 | `cd examples/idempotency && go test ./... -count=1` | T02（幂等消费参照） | 需 PostgreSQL |
| [template](template/README.md) | 模板继承/片段/过滤器、`WithViewConfig` 与 `WithViewFuncs`、`view:check` / `view:list` 门禁 | `go run ./examples/template view:check`；`go test ./examples/template/... -count=1` | — | 无外部依赖 |
| [plugin-hello](plugin-hello/README.md) | 插件注册、依赖声明与实验性 `plugin` 包边界 | `go test ./examples/plugin-hello/... -count=1` | — | `plugin` 为实验性能力，不承诺 1.x 兼容 |
| [T05 并发修复夹具](https://github.com/baibanser/risego/blob/main/scripts/ai-tasks/testdata/T05-race-fix) | 内存库存并发超卖种子、串行测试、隐藏屏障并发验收与参考修复 | `bash scripts/ai-task-run.sh selfcheck --all`（T05 分支无需数据库） | T05 | 位于 `scripts/ai-tasks/testdata/T05-race-fix`，不参与默认 `go test ./...` |
| T06–T15 任务夹具（2.0 增补） | 模块 CRUD 三态 PATCH、分页过滤排序、TP 验证、路由选项/Fallback/PATCH、模板 L2/分页、TP5.1 旧库迁移、补测试、PG18 ORM 类型、多模块边界、文档/Skills 修复 | `bash scripts/ai-task-run.sh list`；`bash scripts/ai-task-run.sh selfcheck --static`；真实 PG 任务（T13）用 `RISEGO_TEST_PG_DSN=... bash scripts/ai-task-run.sh selfcheck --all` | T06、T07、T08、T09、T10、T11、T12、T13、T14、T15 | 位于 `scripts/ai-tasks/testdata/T06…T15-*`；隐藏验收/参考解不随 prepare 提供；不参与默认 `go test ./...` |

> **示例质量门禁（RG20-061）**：示例生产代码只使用推荐 ORM/生命周期/配置路径，不使用 `WithTemplates`、`FromRules`、`orm.Load*`、`UpdateByID`、旧 RBAC/TP 兼容入口（迁移说明除外）；`go test ./internal/examplecheck -count=1` 校验示例矩阵与禁用 API，`go test -short ./examples/... -count=1` 编译/运行示例单测，CI quality job 执行；集成测试需 PostgreSQL（`go test -tags integration ./examples/... -count=1`）。
>
> `T01`–`T05` 是 AI 开发任务编号（`AI-01`–`AI-05` 为任务集别名），每个任务的起点、约束、验收命令和隐藏验收说明见
> [docs/ai-tasks.md](../docs/ai-tasks.md) 及 `docs/ai-tasks/T01-user-crud.md` … `T05-race-fix.md`。
> 示例用于校准“AI 应当写出什么”，实际模型表现必须以隔离环境运行并登记到
> [docs/ai-task-ledger.md](../docs/ai-task-ledger.md)，不得用自检代替正式结果。

## 常用运行方式

```bash
# blog-api（需 PostgreSQL；先执行 migrate 与 db:seed）
go run ./examples/blog-api migrate
go run ./examples/blog-api db:seed
go run ./examples/blog-api serve
go run ./examples/blog-api queue:work

# multi-module（默认内存后端，可直接启动）
go run ./examples/multi-module

# template
go run ./examples/template serve
```
