# RiseGo v1.x → v2.0 迁移指南

本指南汇总 V2.0 相对 v1.8.2 的行为变化与迁移步骤；逐项裁决见 `docs/adr/ADR-073`–`ADR-092`，与
`CHANGELOG.md` 的 `v2.0.0` 条目保持一致。公开导出符号以 `api-surface.json` 为准：v2.0 不删除/改名
既有公开符号，但模块路径升级为 `/v2` 且 17 项签名变化按 major 放行（ADR-092）；部分默认行为、生成物和模板输出发生变化，需按本页检查。

## 0. 模块路径与导入迁移（ADR-092，必做）

v2.0 是 Go major 版本，模块路径从 `github.com/baibanser/risego` 升为 **`github.com/baibanser/risego/v2`**，按 Go module 规则必须显式带 `/v2`。

```go
package v1tov2module

import (
	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/orm"
)

type orderRow struct{ orm.Model }

var (
	_ = risego.New
	_ = database.New
	_ = orm.New[orderRow]
)
```

- 更新 `go.mod` 与全部 import 为 `github.com/baibanser/risego/v2/...`；旧 `github.com/baibanser/risego/...` 不会解析到 v2.0.0。
- 本地开发/replace 同样使用 `/v2`：

```bash
go mod edit -replace=github.com/baibanser/risego/v2=../risego
go get github.com/baibanser/risego/v2@v2.0.0
go install github.com/baibanser/risego/v2/cmd/rise@v2.0.0
```

- `storage/s3` 保持独立嵌套 module 路径 `github.com/baibanser/risego/storage/s3`，其内部核心导入已同步 `/v2`；依赖核心 v2 时使用 `/v2` 依赖。
- 17 项签名变化（0 移除/改名）见 `docs/adr/ADR-092` 与相对基线 `v1.8.2` 的 `api-surface -diff`：`cli.Options.Commands`、`Router/Group` 路由方法 `...RouteOption`、`Router.Resource`、`RouteInfo` 新字段；将方法当函数值/接口实现或依赖结构体字段集合的代码需同步调整。
- `api-surface -diff` 相对 v1.8.2 的放行需 ADR-092 与 CI 仓库变量（`API_SURFACE_ALLOW_REMOVALS=1`、`API_SURFACE_BREAKING_ADR=ADR-092`）；使用者迁移只需按本节改 import/go.mod。

## 1. 行为变化速查

| 变化 | 旧行为（v1.x） | v2.0 新行为 | 迁移方式 |
| --- | --- | --- | --- |
| 读查询范围（ADR-086） | 顶层读未声明 `Limit/Page/NoLimit` 默认渲染 `LIMIT 0` 空集 | 默认严格：构建期 `invalid_argument`（0 SQL） | 显式 `Limit/Page/NoLimit`；单条用 `First`/`Find`，分页用 `Paginate`；过渡期兼容逃生口 `WithoutRequireQueryLimit` 仅恢复 `LIMIT 0` |
| `minimal` Starter（ADR-087） | 复用基础模板，生成 7 份配置模板与完整 `.env.example` | 仅生成并读取 `config/database.yaml` + 最小 `.env.example`（`RISEGO_DATABASE_DSN` 启用 DB） | 新项目使用；已有项目不自动改写；需要 Session/认证/OTEL 等改用 `--template api|web|admin` |
| 路由选项（ADR-074） | 仅有全局/分组中间件 | `RouteOption`（`Use`/`RouteName`/`Where`）、`Router.Fallback`；路由方法增加 `opts ...RouteOption` | 源码兼容；方法当函数值/接口实现的极少数代码需调整签名；按需使用显式选项 |
| 资源路由（ADR-074/079） | `Resource` 5 动作 | 可选 `Create`/`Edit`/`Patch`；实现 `Patch` 的控制器 `PATCH` 走 `Patch`（否则回落 `Update`）；`Resource` 接受 `opts ...RouteOption` | 检查既有控制器：若实现 `Patch` 确认三态语义；未实现保持兼容 |
| 验证 TP 兼容（ADR-075） | 仅 `FromRules`/有限标签规则 | `validate:"..."` 主路径；`tp:"..."` 标签支持完整规则表；推荐 `FromRulesE`（未知规则返回错误）；`unique`/`requireCallback` 经实例 `WithRule` 注入 | 新代码用 `validate` 或 `tp`+`FromRulesE`；`FromRules` 保留为兼容（未知规则 panic），逐步收敛；规则见 `docs/03` §9 |
| 模板（ADR-076） | L1 子集 | 新增 L2 子集（`switch/compare/range/in/between`、`volist` 属性、`include var/value`）；`{defined}` 不照搬，使用 `present/notpresent/empty/notempty` | 检查原按普通文本输出的旧标签；`{php}`/`raw`/任意表达式仍不提供；自动转义不变 |
| 时间戳预设（ADR-078） | 仅显式 `WithTimestampColumns`/`WithDeletedAtColumn` | 新增 `orm.WithTP51Timestamps[T]()` 与 `schema.TP51TimestampsTZ(t)`；生成器 `--timestamps=tp51` | 默认列名仍 `created_at/updated_at/deleted_at`；TP 旧库在 `orm.New` 显式传预设，不能与显式列选项混用（构造期 panic） |
| Session/Cookie（ADR-082） | Session 无 `Has/Delete/Pull/Clear`；无 `SetCookie` | Session 新增 `Has/Delete/Pull/Clear`；`Context.SetCookie/ClearCookie` 安全默认（`Secure/HttpOnly/SameSite=Lax/Path=/`） | 新代码可用便利 API；本地 HTTP 开发显式 `AllowInsecure: true`/`WithInsecure()`；生产不降级 |
| CLI 生成器（ADR-079/085） | `make:crud` 为主；单项 `make:*` 不完整 | `make:resource` 为主入口（`make:crud` 兼容别名）；`make:command`/`make:middleware`；`--auth=required|none`、`--timestamps=laravel|tp51`、`--uuid`；`doctor` 一致性检查 | 新项目/文档用 `make:resource`；`--auth=none` 仅本地原型并带 `//rise:auth=none` 标记（`doctor --security` 告警）；生成器只改自有文件与标记区 |
| 关联查询与查询辅助（ADR-077/088） | 以 `Load*` 辅助为主；数组读取不支持 | 推荐 `With*` + 显式 `Preload`；`Value/Column/Chunk/OnlyTrashed/ForceDelete/Scope`；PG 数组映射到 Go 切片；`Field` 与关系加载互斥；查询 `Field` 等投影限制更明确 | 生成器/示例已使用推荐路径；`Load*` 降级为高级逃生口；PG 数组字段可用 `[]string`/`[]int32` 等；`Field`+`Preload` 返回 `invalid_argument` |
| 生命周期/Hook（ADR-083/084/080） | 部分语义未形式化 | 生命周期阶段、OnCommit 有界溢出（默认 64）、Worker 关闭重排与 Hook 映射固定；`DevErrorHandler` 调试页增强 | 检查 `WithShutdownTimeout` 预算（严格小于 App 阶段/Hook/剩余预算）；关键持久事件用 `queue.DispatchTx`；不新增通用 Hook 总线 |
| 依赖/上下文文档（ADR-087/089） | `WithRequireQueryLimit` opt-in；AI 入口分散 | 默认严格；Starter 模板闭包零 optional/professional；AI 上下文统一到 `docs/ai-context.md` 与子目录 `AGENTS.md` | 新代码不再需要 `WithRequireQueryLimit`（保留为显式要求严格/覆盖逃生口）；AI 任务先读 `docs/ai-context.md` |

## 2. 读查询严格范围迁移（最常见）

1. 搜索所有 `db.Table(...).Get/First/Value/Count`、`*.Query(...).Get(...)`、`Build()/SQL()` 示例；凡顶层读查询未显式声明范围的调用补 `Limit(n)`、`Page(page, perPage)` 或显式无限 `NoLimit()`。
2. 单行读取用 `First`/`Find`/`Value`；分页用 `Paginate`；聚合 `Count` 不受范围限制但仍忽略范围。
3. 过渡期无法一次迁移的旧路径，可在 `database.New` 使用 `database.WithoutRequireQueryLimit()` 或在仓储使用 `orm.WithoutRequireQueryLimit[T]()`；**它只恢复旧 `LIMIT 0` 安全空集，不是无限查询**。无限读必须 `NoLimit()`。
4. `WithRequireQueryLimit`/`RequireQueryLimit` 保留为显式要求严格（覆盖逃生口）；`Limit(0)`/负数/非法分页继续报错；超出末页返回空 `Items` 且 `Total/Page/PerPage` 正确。

```go
package v1tov2

import (
	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/orm"
)

type Order struct{ orm.Model }

// LegacyRepo 仅用于过渡期：仓储级逃生口恢复 1.x 的 LIMIT 0（不是无限读取）。
func LegacyRepo(exec database.Executor) *orm.Repository[Order] {
	return orm.New[Order](exec, orm.WithoutRequireQueryLimit[Order]())
}
```

## 3. 配置、生成器与资源生命周期

- 已有项目配置加载不变（`config.Load[T]` YAML + `RISEGO_*` env 覆盖、未知字段/非法值 fail-fast）；**仅新生成的 minimal 项目**配置模板收敛为 `config/database.yaml`。
- 新项目先 `rise new myapp --module ...`（默认 minimal）；需要生产设施时 `--template api|web|admin`。升级已有项目无需重新生成。
- 旧 `WithTemplates` 维持 Deprecated（1.x 保留；与 `WithViewConfig` 互斥），新代码与文档统一用 `WithViewConfig`；分页模板函数通过 `WithViewFuncs` 注册 `paginate.Links`。
- 资源关闭仍由 bootstrap 显式注册 `StageClose`/`StageFlush`；`App` 不拥有 DB/Redis；队列/调度独立进程用组件自身 `Run`/`WithShutdownTimeout`。

## 4. 验证与模板迁移

- 新 DTO 用 `validate:"..."`；TP 风格 DTO 用 `tp:"..."`（`validate` 优先）；字符串规则 map 用 `validate.FromRulesE`，通过 `RuleSet.Scene/Only/Append/Remove/Messages` 组合场景与消息（不可变、可并发复用）。
- `unique`/`requireCallback` 用 `validate.New(validate.WithRule(...))` 注入闭包；`WithValidator` 注入到应用/`Context.Bind`。
- 模板迁移细节见 `docs/migration/tp51-to-risego.md` §6 与 `docs/template/migration-thinkphp51.md`。

## 5. 升级检查清单

- [ ] `go test ./... -count=1` 与 `go test -race ./... -count=1` 通过；若有数据层，`RISEGO_TEST_PG_DSN=... go test -tags integration ./... -count=1` 通过。
- [ ] 所有读数查询显式范围；确认没有依赖隐式 `LIMIT 0` 的业务逻辑。
- [ ] 关系查询使用 `With*`+`Preload` 或确认 `Load*` 仍为受控逃生口；数组字段按切片类型映射并对元素失败做错误处理。
- [ ] 验证规则表/场景/消息与 `docs/03` §9 一致；`FromRules` 调用已收敛到迁移专用。
- [ ] 模板无需 `{php}`/`raw`/任意表达式；TP 模板属性按 `docs/template/migration-thinkphp51.md` 核对。
- [ ] Session/Cookie 在本地 HTTP 显式启用开发逃生口，生产配置保持安全默认；Worker/调度停机预算满足约束。
- [ ] 模块路径与 import 已更新为 `github.com/baibanser/risego/v2/...`（go.mod、全部源码、CLI 安装/replace）；`storage/s3` 依赖/replace 指向 `/v2`。
- [ ] 重新生成 `api-surface.json`（如有公开 API 变更）并运行 `go run ./internal/doctest -strict ...`、`skillcheck`、`go test ./cmd/rise`。

## 6. v2.0.0 → v2.0.1 补丁升级

v2.0.1 无公开 Go API 移除或签名变更（`paginate.WithWindow` 为增量 API），IMPORT 仍为 `github.com/baibanser/risego/v2`，无需重建项目或重新生成模板。

- **模板版本（`.risego-version`）兼容**：`rise doctor` 对项目模板版本与 CLI 版本采用同 major/minor 兼容——同 major/minor 内项目 patch ≤ CLI patch 通过，因此 v2.0.0 生成的项目升级到 v2.0.1 CLI 不会因模板版本检查失败；项目 patch 更新或跨 major/minor 仍失败并提示升级 CLI 或运行 `rise new` 重新对齐。**v1.x → v2.0.1 属于跨 major 升级**：验证样例中需将项目 `.risego-version` 更新为 `v2.0.1`（或使用 `rise new` 重新对齐模板）后 `rise doctor` 才通过。
- **PostgreSQL 支持范围收窄为 18**：自 v2.0.1 起支持矩阵仅包含 PostgreSQL 18；`rise doctor` 对低于 18 的服务端版本报错（无数据库配置的检查不受影响）。仍依赖 PostgreSQL 16 的项目应升级数据库至 PostgreSQL 18，或继续使用 v2.0.0。
- **升级检查清单（v2.0.0 → v2.0.1）**：
  - [ ] CLI 升级：`go install github.com/baibanser/risego/v2/cmd/rise@v2.0.1` 或更新本地 replace/依赖至 v2.0.1；
  - [ ] `rise version` 输出 `v2.0.1`；在既有 v2.0.0 项目执行 `rise doctor`，模板版本检查通过（`.risego-version=v2.0.0`）；
  - [ ] 数据库确认 PostgreSQL 18.x（`SELECT current_setting('server_version_num')` ≥ 180000）；
  - [ ] `go test ./... -count=1` 通过（如有数据层，配置 `RISEGO_TEST_PG_DSN` 后运行集成测试）；
  - [ ] 验证证据与已知限制见 `docs/audit/v2.0.1-verification.md` 与本仓库 `docs/migration/v1-to-v2.md` 历史升级记录。

## 7. v2.0.1 → v2.0.2 补丁升级

v2.0.2 无公开 Go API 移除或签名变更，import 路径仍为 `github.com/baibanser/risego/v2`，无需重建项目或重新生成模板。

- **行为变更（深层嵌入字段）**：匿名嵌入结构体层级超过两层的模型此前深层字段被静默忽略，现改为构造期报错（`orm.New` 返回 `invalid_argument` 并 panic）。升级前请检查模型嵌入结构，将需要映射的字段展平至两层以内或显式声明。
- **无符号整型主键**：`uint`/`uint32`/`uint64` 主键在 `≤ MaxInt64` 范围可正常 `Save`/`SaveVersion`；超过 `int64` 范围返回 `invalid_argument`。PostgreSQL `BIGINT` 列仍限制在 `int64` 范围内，调用方须自行校验存储边界。
- **批量写入语义**：`CreateAll` 部分批次失败时返回已成功写入行数（此前固定返回 0）；`UpdateByIDs`/`DeleteByIDs` 的 Hooks 与 raw 路径统一在入口去重。依赖旧返回值/重复触发行为的代码需相应调整。
- **升级检查清单（v2.0.1 → v2.0.2）**：
  - [ ] CLI 升级：`go install github.com/baibanser/risego/v2/cmd/rise@v2.0.2` 或更新本地 replace/依赖至 v2.0.2；
  - [ ] `rise version` 输出 `v2.0.2`；在既有 v2.0.1 项目执行 `rise doctor`，模板版本检查通过（`.risego-version=v2.0.1`）；
  - [ ] 检查模型是否存在超过两层的匿名嵌入结构体，并按上述行为变更调整；
  - [ ] `go test ./... -count=1` 通过（如有数据层，配置 `RISEGO_TEST_PG_DSN` 后运行集成测试）；
  - [ ] 验证证据见 `docs/audit/v2.0.2-verification.md`。

## 8. v2.0.2 → v2.0.3 补丁升级

v2.0.3 无公开 Go API 移除或签名变更，import 路径仍为 `github.com/baibanser/risego/v2`，无需重建项目或重新生成模板；`api-surface.json` 再生成无 diff。

- **分页 `BaseURL` 收紧（ADR-094）**：`paginate.Links` 仅接受站内本地路径/查询。传入外部绝对 URL 或带 scheme/host（`javascript:`、`data:`、`http:`、`//host`）、反斜杠、控制字符或编码斜杠混淆为 `//` 开头的值时，忽略 `BaseURL` 并回退为同源 `?page=N` 链接；请传入固定本地路由路径，禁止取请求 `URL.Path`/Referer/query 等不可信值。
- **行锁必须事务执行（ADR-094）**：非事务 `db.Table(...)` / `orm.New[T](db)` 上执行 `ForUpdate`/`ForShare` 现于构建/执行期返回 `invalid_argument`（此前静默生成语句、语句结束即释放锁）。请在 `db.Transaction` 闭包内用 `tx.Table(...)` 或 `orm.New[T](tx)`。纯构建模式 `NewQueryBuilder` 行为不变。
- **示例认证配置**：`examples/blog-api/config/auth.yaml` 默认密钥改为低熵公开占位，仅本地演示；生产部署必须用 ≥32 字节 `RISEGO_AUTH_SECRET` 覆盖。
- **升级检查清单（v2.0.2 → v2.0.3）**：
  - [ ] CLI 升级：`go install github.com/baibanser/risego/v2/cmd/rise@v2.0.3` 或更新本地 replace/依赖至 v2.0.3；
  - [ ] `rise version` 输出 `v2.0.3`；在既有 v2.0.2 项目执行 `rise doctor`，模板版本检查通过（`.risego-version=v2.0.2`）；
  - [ ] 检查所有 `paginate.PageInfo{BaseURL: ...}` / `PageInfo(baseURL)` 仅使用本地静态路径，不取请求 URL/Header；
  - [ ] 检查 `ForUpdate`/`ForShare` 调用均在 `Transaction` 闭包 `tx` 上执行；
  - [ ] `go test ./... -count=1` 通过；验证证据见 `docs/audit/v2.0.3-verification.md`。

## 9. v2.0.3 → v2.0.4 补丁升级（替代发布）

v2.0.4 是 v2.0.3 tag 推送后 Release 工作流因基准门禁静态基线噪声误报失败（未产出 Release 产物）的替代发布，代码、公开 API 与行为与 v2.0.3 一致，无额外兼容性变更。

- **升级检查清单（v2.0.2 → v2.0.4）**：直接按 §8 的 v2.0.4 版本动作执行，将 `go install github.com/baibanser/risego/v2/cmd/rise@v2.0.4` / 依赖版本更新为 v2.0.4，`rise version` 输出 `v2.0.4`，其余行为检查同 §8；验证证据见 `docs/audit/v2.0.4-verification.md`。
