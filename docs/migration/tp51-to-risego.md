# ThinkPHP 5.1 → RiseGo 迁移指南

本指南覆盖从 ThinkPHP 5.1（TP5.1）工程迁移到 RiseGo V2.0 的主要差异与落地步骤；模板语法细节见
`docs/template/migration-thinkphp51.md`，验证规则细节见 `docs/03-API设计规范.md` §9，ORM 默认路径见
`docs/04-数据库与ORM设计规范.md` §0.1，模板/验证/路由的 V2.0 裁决见 `docs/adr/ADR-073`–`ADR-088`。
本页 Go 代码块由 `doctest -strict` 编译，Shell/YAML 片段标注 `text`。

> **迁移两大高频踩坑点（先看这里）**：
> 1. **TP `where` 不是单一方言**：TP 的 `where('age', '>', 18)` 三参写法与 `where(['k'=>v])` 数组写法在 RiseGo `QueryBuilder.Where(col string, val any)` **不存在**（只有两参 `=` 或命名方法），硬搬会编译报错或把操作符当值绑定。对照表见下方 §3.1。
> 2. **时间戳列名默认不同**：TP5.1 默认 `create_time`/`update_time`/`delete_time`，RiseGo 新项目默认 `created_at`/`updated_at`/`deleted_at`。迁移既有 TP 表时必须显式使用 `rise make:resource ... --timestamps=tp51` 与 `orm.WithTP51Timestamps[T]()`（事务内用 `repo.WithExecutor(tx)`，子关联未显式指定列名时自动继承，ADR-096）；新建表请沿用默认列名，不要全局开启 TP 预设。

## 0. 先建立心智模型：保留什么、放弃什么

| TP5.1 习惯 | RiseGo 做法 | 说明 |
| --- | --- | --- |
| 入口自动调度 `/module/controller/action` | 显式路由注册（`App.Routes`/`Router`/`Group`/`Resource`） | 不做 URL 自动调度、注解路由、目录扫描；`routes/` 是薄接线 |
| 控制器继承 `BaseController`、`$this->request` | 普通结构体 Handler `func(ctx *risego.Context) error`；依赖经构造函数注入 | 无基类/全局容器/服务定位器；`bootstrap` 是唯一装配点 |
| 模型 `Db::name()`、魔术方法/获取器/修改器 | `orm.Repository[T]` + `orm.Builder[T]`；领域行为写普通方法（如 `StatusText()`） | 反射仅用于结构体字段映射；无运行时魔术与隐式查询 |
| 验证器类 + 场景/消息 | `validate:"..."` 为主路径；迁移期用 `tp:"..."` 标签或 `validate.FromRulesE` | 两套写法共用 `*validate.Errors` 与 422 响应；`FromRules` 仅兼容 |
| `Db::transaction` 闭包隐式 `$this` | `db.Transaction(ctx, func(ctx, tx) error { ... })` 显式 `tx` | 闭包内用 `tx` 重建仓储/执行器，禁止用 `db`（`WithTxGuard` 检测） |
| 模板 `{php}`/`{raw}`/任意表达式 | 受限 L1/L2 标签 + 自动转义；分页由受信 `pagination` 输出 | 不提供 `{php}`、`raw`/`html`、通用 `template.HTML` 直通 |
| 门面 `Session`/`Cache`/`Request` 静态调用 | 显式注入依赖；HTTP 内用 `ctx.Session()`、`ctx.Cookie()`、`ctx.SetCookie/ClearCookie`；缓存用 `cache.Store` helper | 无全局 Facade；事务后事件用 `tx.OnCommit`，可靠异步用 `queue.DispatchTx` |

## 1. 应用装配与目录

- `bootstrap` 是唯一显式装配点：读取配置、创建 DB/缓存/队列、注册中间件、路由与 `OnShutdown` 钩子；应用启动只用 `rise new` 生成的默认结构。
- 配置用 `config.Load[T]("name")`（`config/<name>.yaml` + `RISEGO_*` 环境变量覆盖，未知字段/非法值启动失败）。
- 新项目默认 `minimal`：仅生成并读取 `config/database.yaml` 与最小 `.env.example`（`RISEGO_DATABASE_DSN` 启用数据库/`/readyz`/迁移；`RISEGO_APP_ADDR` 可选）；需要 Session/Redis/认证/CSRF/限流/Metrics/OTEL/页面时用 `rise new ... --template api|web|admin`。
- 模块化：`rise make:module billing` 建模块骨架，`rise make:resource Invoice --dir billing` 生成资源（`make:crud` 为兼容别名）；生成器只维护 `app/<module>/module.go`、`bootstrap/modules_gen.go` 标记区与自有文件，不修改 `bootstrap/app.go` 或根 `routes/`。
- 模块配置固定 `config/<module>.yaml`，由模块在 bootstrap 显式 `config.Load[ModuleConfig](moduleDir)`；env 为 `RISEGO_<MODULE大写>_<Go字段名大写>`，不与全局配置隐式合并。

## 2. 路由、资源动作与中间件

- 显式路由与分组：`r.Get/Post/Put/Patch/Delete`，前缀分组 `r.Group("/api/v1", func(g *risego.Group){...})`。
- 路由级选项（V2.0/ADR-074）：方法可变参数 `opts ...RouteOption`：
  - `risego.Use(...)` 路由级中间件：执行顺序 **全局 → 父分组 → 子分组 → 路由选项 → Handler**，逆序收尾；
  - `risego.Where("id", `[0-9]+`)` 参数约束：ServeMux 命中后、Handler 前完整匹配，失败返回 `not_found` 404 包络且不进入 Handler；参数名必须存在于归一化后的路由 pattern（拼写错误注册期 panic；`Resource` 仅作用于含该参数的资源路由，参数不存在同样注册期 panic）；
  - `risego.RouteName("name")` 命名路由（与 `Named` 共用名称表，重复注册期 panic），`App.RouteURL`/`Router.URL` 生成 URL（无 `ctx.URL`）。
- `Router.Fallback(handler, opts...)` 接管未匹配路径；405 仍走 405（不走 Fallback）；仅支持 `Use` 选项。
- 资源路由：核心 `ResourceHandler` 五方法 `Index/Store/Show/Update/Destroy` 兼容；可选 `Create`/`Edit`/`Patch` 接口；实现 `Patch` 时 `PATCH prefix/{id}` 走 `Patch`，否则回落 `Update`；`PUT` 始终 `Update`。`r.Resource("/users", ctrl, opts...)` 支持 `opts ...RouteOption`（`RouteName` 不适用，注册期 panic）。
- TP 变量规则 `:id` 与 `Where` 语法不同：以 `{id}` + `Where` 正则显式表达；复杂命名用显式路由，不依赖隐式调度。

## 3. 请求、响应与统一错误

- 控制器签名固定 `func(ctx *risego.Context) error`；响应经缓冲写出，统一 JSON 包络由 `errs` 产生；业务错误一律 `*errs.Error`，判定用 `errors.Is`，禁止字符串比较错误。
- 新代码请求读取：`ctx.Bind(&dto)` + DTO 标签 / `QueryInt`、`ParamInt64E`、`ParamUUID` 等强类型读取器；不要在新代码使用返回 `any` 的 `ctx.Input/All/Only/Except`（仅旧 TP 迁移兼容）。
- PUT/PATCH 语义：PUT 用 `UpdateFields` 完整更新；PATCH 用 `orm.Optional[T]` + `orm.PatchOf` + `UpdatePatch`（缺键不改、显式 `null` 仅 `:nullable` 允许、空补丁 422）；更新与回查在同一 `db.Transaction` 中。
- 生成 CRUD 默认经认证包装（`routes.RequireAuth`）；`--auth=none` 仅本地原型（路由不接收认证包装、文件头 `//rise:auth=none`，`rise doctor --security` 告警），禁止生产默认使用。

### 3.1 TP5.1 `where` 三种常见写法到 RiseGo 的对照

RiseGo `QueryBuilder.Where` 签名固定为 `Where(column string, value any)`（两参等值；传 `nil` 生成 `IS NULL`），参数值一律走占位符绑定（防 SQL 注入），不提供 TP 三参比较符与数组条件重载。常用对照如下：

| TP5.1 写法 | RiseGo QueryBuilder（`db.Table(...)` 或事务 `tx.Table(...)`） | 说明 |
| --- | --- | --- |
| `where('status', 1)`（两参等值） | `.Where("status", 1)` | 两参同名方法，直接等价 |
| `where('status', null)` | `.Where("archived_at", nil)` | 传 `nil` 自动转为 `IS NULL`（等价 `WhereNull`） |
| `where('age', '>', 18)` / `['age', '<=', 60]` | `.WhereRaw("age > ?", 18)` 或 `.WhereBetween("age", 18, 30)` | **不要写 `Where("age", ">", 18)`（编译失败）**；比较符写在固定 SQL 片段中，值走 `?` 绑定；`IN` 用 `.WhereIn("id", ids...)`，模糊匹配用 `.WhereLike("name", "%kw%")` |
| `where(['status' => 1, 'type' => 'vip'])`（关联数组） | `.Where("status", 1).Where("type", "vip")` | 逐字段链式调用，语义同为 `AND` |
| `whereOr('status', 9)` / 闭包 `where(function($q){...})` | `.WhereOr("status", 9)` / `.WhereGroup(func(q *database.QueryBuilder) { ... })` | 注意 `WhereOr` 也是两参等值 OR；分组括号用 `WhereGroup` |

```go
package tpwhere

import (
	"context"

	"github.com/baibanser/risego/v2/database"
)

// BuildTPWhereQueries 把 TP 常见 where 查询映射为参数化 QueryBuilder（离线可构建，运行时不连接 DB）。
func BuildTPWhereQueries(ctx context.Context, db *database.DB) error {
	// 1) where(['status' => 1, 'name' => '张三']) 等值组合 + Limit
	rows, err := db.Table("user").
		Where("status", 1).
		Where("name", "张三").
		Limit(20).
		Get(ctx)
	if err != nil {
		return err
	}
	_ = rows

	// 2) where('age', '>=', 18) + whereIn('role', ['admin', 'editor']) + whereOr('vip', 1)
	qb := db.Table("user").
		WhereRaw("age >= ?", 18).
		WhereIn("role", "admin", "editor").
		WhereOr("vip", 1).
		WhereGroup(func(q *database.QueryBuilder) {
			q.Where("region", "cn").WhereNull("deleted_at")
		}).
		Limit(50)
	// 可离线检查生成的 SQL 与参数绑定（默认严格范围已满足 Limit）：
	_, _, err = qb.Build()
	return err
}
```

## 4. 验证：`validate` 主路径与 TP 兼容层

- 新代码优先 `validate:"required,max=32"` 结构体标签（go-playground 主路径，逗号分隔参数；管道规则串不适用于 `validate` 标签）或 `tp:"require|max:32"` 标签 / `validate.FromRulesE` 字符串规则 map；同一字段同时存在 `validate` 与 `tp` 标签时 `validate` 优先。
- 字符串规则 map 用 **`validate.FromRulesE`**（返回 `(*RuleSet, error)`，未知/未支持规则明确报错）；`validate.FromRules` 仅兼容旧代码（未知规则仍 panic），迁移期避免继续扩散。
- 场景/消息通过不可变 `RuleSet.Scene(...).Only/Append/Remove(...).Messages(...)` 组合，原 `RuleSet` 可并发复用；`Remove` 空规则列表移除整字段。
- `unique`/`requireCallback` 由应用层经实例 `Validator` 的 `WithRule` 注入闭包（携带 DB/ctx；`validate` 包不 import `database`/`orm`）；`FromRulesE` 与未注入实例执行该规则返回 `invalid_argument`。
- `WithValidator` 可注入 `Context.Bind` 使用的实例验证器；默认实例对未注入 `tp` 规则 fail-fast panic，属于静态配置错误。

```go
package tp51migration

import "github.com/baibanser/risego/v2/validate"

// BuildValidationRules 展示 TP 规则 map → FromRulesE → 场景/消息（所有方法不可变）。
func BuildValidationRules() (*validate.RuleSet, error) {
	rules, err := validate.FromRulesE(map[string]string{
		"title": "require|max:64",
		"email": "require|email",
	})
	if err != nil {
		return nil, err
	}
	return rules.Scene("edit").Messages(map[string]string{"title.require": "标题不能为空"}), nil
}
```

## 5. ORM、关联、查询范围与时间戳

- 默认入口唯一权威为 `docs/04` §0.1：业务模型查询 `repo.Find`/`repo.Query(ctx)...Get/First/Paginate`；跨表/报表/原生 SQL 用 `database.QueryBuilder` 或 `database.QueryAs[T]`/`Scan[T]`。
- 查询范围（V2.0/ADR-086）：顶层读查询未声明 `Limit/Page/NoLimit` 默认在构建期返回 `invalid_argument`（0 SQL）；无限读取必须显式 `NoLimit()`；`Limit(0)`/负数/非法分页报错。1.x 旧代码过渡可用 `database.WithoutRequireQueryLimit()` / `orm.WithoutRequireQueryLimit[T]()` 仅恢复 `LIMIT 0`，不是无限查询。
- 关联（唯一推荐）：`WithBelongsTo/WithHasOne/WithHasMany/WithManyToMany` 声明 + 显式 `Preload("字段")`（批量 IN 查询，避免 N+1；`WithAutoPreload` 默认关闭）。`Load*`/`Load*Str` 仅为高级/非声明式降级；`Field`/`Distinct`/`GroupBy`/`Having`/`Join` 与关系加载互斥（`invalid_argument`）。租户父仓储要求子仓储启用租户列或显式 `WithTenantExempt`；ManyToMany 需租户中间表列或全局例外；缺失/非法租户 fail-closed。
- 时间戳：默认仍是 `created_at/updated_at/deleted_at`；TP5.1 旧库用 `orm.WithTP51Timestamps[T]()`（每仓储显式预设，等价 `create_time/update_time/delete_time` 三列覆盖，重复传入幂等，不能与显式 `WithTimestampColumns`/`WithDeletedAtColumn` 在同一个 `orm.New` 混用，冲突构造期 panic）；迁移 DDL 用 `schema.TP51TimestampsTZ(t)`；生成器 `make:resource --timestamps=tp51` 已使用同一预设；生成器会在目标资源 Service 使用 tp51 时将其选项传播到 `belongs` 关系子仓储，手写关系子仓储仍须显式传 `orm.WithTP51Timestamps[Target]()`。
- 软删除：普通 `Delete` 仍软删（`deleted_at`/`delete_time`）；`Unscoped` 仅移除软删过滤；`OnlyTrashed` 仅看已软删；`Repository.ForceDelete` 物理删除并触发 Hooks/遵守租户 fail-closed。

```go
package tp51migration

import (
	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/orm"
	"github.com/baibanser/risego/v2/schema"
)

// LegacyOrder 使用 TP5.1 列名；每个 orm.New 显式传入预设，无全局开关。
type LegacyOrder struct {
	orm.Model
	Title string `db:"title"`
}

func (LegacyOrder) TableName() string { return "legacy_order" }

func NewLegacyOrderRepo(exec database.Executor) *orm.Repository[LegacyOrder] {
	return orm.New[LegacyOrder](exec, orm.WithTP51Timestamps[LegacyOrder]())
}

// CreateLegacyOrderTable 用 TP51 预设生成 create_time/update_time/delete_time 列。
func CreateLegacyOrderTable(b *schema.Builder) {
	b.Create("legacy_order", func(t *schema.Table) {
		t.BigIncrements("id")
		schema.TP51TimestampsTZ(t)
		t.String("title", 120)
	})
}
```

## 6. 模板与分页

- 显式路由/控制器仍用 `ctx.View("index/index", data)`；视图装配用 `risego.WithViewConfig(view.Config{...})`。`risego.WithTemplates` 已 Deprecated（v2.x 内保留兼容的手工逃生口，二者互斥，后续 major 评审清退计划），新项目与新代码一律用 `WithViewConfig`（Web/Admin Starter 已使用）。
- 模板 L2 子集（ADR-076/093）：`switch/case/default`（`case` 可选 `{/case}` 闭合，与省略闭合等价）、`compare`、`range/in/notin/between/notbetween`、`volist offset/length/mod/empty`、`include var/value`；`{defined}`/`{notdefined}` 检查 PHP 常量而非变量，**不照搬**——数据存在性用 `{present}`/`{notpresent}`/`{empty}`/`{notempty}` 或 `volist empty`。
- 不提供 `{php}`、任意表达式、动态函数、`{load}`、`raw`/`html` 过滤器、通用 `template.HTML` 直通；自动转义默认开启。允许属性/标签列表见 `docs/template/` 各文件。
- 分页 HTML：`paginate.Result[T].PageInfo(baseURL)` + `paginate.Links(pageInfo, opts...)`；Web/Admin Starter 通过 `WithViewFuncs` 显式注册 `pagination`（应用层组合 `paginate.Links`，`view` 不依赖 `paginate`）。默认只渲染当前页前后各 2 页并以首尾页与省略号折叠（`WithWindow` 可调）；分页参数超出末页时钳制；空/单页返回空 HTML。
- 开发期可用 `risego.DevErrorHandler{}` 查看转义 HTML 调试页（`view.*` 错误含 `request_id`/路由/验证字段/cause），生产默认处理器不泄漏 SQL/堆栈/内部路径。

## 7. Session、Cookie 与安全默认

- Session：`ctx.Session()` 返回请求会话；新增 `Has/Delete/Pull/Clear`（`Clear` 保留会话 ID 与 CSRF，清空用户/Flash 数据）；仍保留 Flash、双超时、`Regenerate`、`Destroy`、CAS 语义。
- 默认 Cookie：`__Host-session` + `Secure` + `HttpOnly` + `SameSite=Lax` + `Path=/`；本地 HTTP 开发需显式 `AllowInsecure: true`（仅开发），生产不降级；Session Cookie 经缓冲 Header 写出。
- 新 Cookie API：`ctx.SetCookie(name, value, opts...)` / `ctx.ClearCookie(name, opts...)`；默认 `HttpOnly=true/Secure=true/SameSite=Lax/Path=/`，本地 HTTP 用 `risego.WithInsecure()` 或 `WithSecure(false)`；`__Host-`/`__Secure-`/`SameSite=None` 规则不降级；非法名称/值/属性写入前 panic。
- 生产多实例需配置 Redis Session/缓存；`minimal` 不装配 Session/认证，`api|web|admin` 提供对应进阶层接线。

```go
package tp51migration

import (
	"net/http"
	"time"

	"github.com/baibanser/risego/v2"
)

// SetPreferenceCookie 展示 SetCookie 的安全默认；本地 HTTP 开发才显式 WithInsecure()。
func SetPreferenceCookie(ctx *risego.Context) error {
	ctx.SetCookie("prefs", "dark", risego.WithMaxAge(time.Hour), risego.WithSameSite(http.SameSiteLaxMode))
	return nil
}
```

## 8. CLI、配置与后台任务

| 目的 | 命令 / 入口 | 说明 |
| --- | --- | --- |
| 新项目 | `rise new myapp --module ...` | 默认 `minimal`；生产设施/页面用 `--template api|web|admin` |
| 模块骨架 | `rise make:module billing` | 生成 `app/billing/...`、`module.go`、`routes` 与测试；维护 `bootstrap/modules_gen.go` |
| 资源 CRUD | `rise make:resource Invoice --dir billing` | 主入口；`make:crud` 兼容别名；支持 `--field`/`--uuid`/`--auth=required|none`/`--timestamps=laravel|tp51` |
| 单项骨架 | `rise make:model/service/controller/validate <Name>` | 输出独立可编译最小骨架；完整 CRUD 用 `make:resource` |
| 命令/中间件 | `rise make:command sync` / `rise make:middleware Audit` | 生成 `app/command/sync.go` 并维护 `commands.All()`；中间件 `func(next risego.Handler) risego.Handler` |
| 迁移/队列/调度 | `go run . migrate` / `queue:work` / `schedule:run` | 依赖经 `cli.Options` 在 bootstrap 显式注入；队列/调度推荐独立进程 |
| 配置检查/诊断 | `go run . config:check` / `rise doctor` | 常见配置校验与模块注册表/安全标记诊断 |

- 后台任务：业务写入 + 持久任务必须在同一 `db.Transaction` 内 `queue.DispatchTx`（Transactional Outbox；插入失败回滚业务行）；普通非关键任务用 `queue.DispatchDB`；Handler 必须幂等且尊重 ctx（至少一次投递）。
- `OnCommit` 回调只用于提交后进程内尽力交付（有界队列/溢出上限，失败不回滚已提交事务）；关键持久事件必须用 Outbox。
- 停机：`App.Shutdown` 只排空 HTTP 并执行阶段 hook（`AfterRequests → Scheduler → Queue → Flush → Close`）；资源关闭由 bootstrap 注册 `StageClose` 显式执行，`App` 不拥有 DB/Redis。

## 9. 迁移检查清单

1. 路由全部显式注册；不再依赖隐式 URL 调度；为需要的路由加 `Use`/`Where`/`RouteName`/`Fallback`/资源选项。
2. 验证切换为 `validate` 标签或 `tp`+`FromRulesE`；场景/消息改用不可变 `RuleSet`；`unique`/`requireCallback` 经 `WithRule` 注入；收敛 `FromRules` 调用。
3. ORM 读查询补齐 `Limit/Page/NoLimit`（或使用 `First/Find`/`Paginate`/`Count`/`Chunk`）；删除对隐式 `LIMIT 0` 的依赖。
4. 关联改为 `With*` + 显式 `Preload`；`Load*` 仅保留在暂未迁移的高级路径。
5. TP 旧表用 `WithTP51Timestamps[T]()` + `schema.TP51TimestampsTZ(t)`（或生成器 `--timestamps=tp51`）；表结构默认时间戳列保持不变。
6. 模板移除 `{php}`/`raw`/`html`/任意表达式，使用 L2 子集与 `present/notpresent/empty/notempty`；视图装配改为 `WithViewConfig`，`WithTemplates` 只作旧代码兼容。
7. Session/Cookie 按上节安全默认；开发环境 HTTP 显式 `AllowInsecure`/`WithInsecure`，不带到生产。
8. 队列可靠任务迁到 `DispatchTx` 同事务；检查 Worker/调度停机配置与 `WithShutdownTimeout` 预算。
9. 运行 `gofmt -l .`、`go vet ./...`、`go test ./... -count=1`；数据层设置 `RISEGO_TEST_PG_DSN` 后运行 `go test -tags integration ./... -count=1`，结果均为绿再上线。
