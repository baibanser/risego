# 第 17 章 扩展库

RiseGo 的扩展能力不是一个"插件市场"，而是分层的 Go 包与显式装配协议。核心层、可选层、专业层各有明确边界；`plugin` 包只定义一段注册契约，应用按顺序调用 `Register`，没有全局注册表、反射发现或运行时加载。新增公开包还需要登记包层级、附 ADR 并保持默认关闭。

## 本章解决什么

- 理解 `core` / `optional` / `professional` 三层包的含义与依赖方向。
- 用 `plugin.Func` 或实现 `Plugin` 接口组装插件，并声明依赖顺序。
- 在 bootstrap 中显式注入 DB/Cache/Queue/Logger 依赖，而不是靠服务定位器。
- 区分框架内置驱动（memory/redis/database）与独立 module（如 `storage/s3`）。
- 为新公开包/符号走准入流程：包层级登记、ADR、默认关闭、文档同步。
- 把 TP5.1 的服务提供者、门面与 Hook 总线思维转换为显式装配。

## TP5.1 对照速览

| 能力 | TP5.1 | RiseGo | 差异提示 |
| --- | --- | --- | --- |
| 扩展注册 | 配置文件 `service` 数组 + 服务提供者 | bootstrap 显式 `plugin.Register(app, deps, plugins...)` | 无全局注册表、无自动发现 |
| 依赖注入 | 门面 `Facade` 静态调用 | `plugin.Deps` 显式传入 DB/Cache/Queue/Logger | 请求级 Context 不进注册阶段 |
| 依赖顺序 | 服务提供者按配置顺序 | `Dependent.Dependencies()` 拓扑排序 | 缺失/循环依赖返回 `invalid_argument` |
| Hook 机制 | `Hook::add/listen` 全局监听 | 固定替代点（如 `tx.OnCommit`、阶段 hook） | 不新增通用 Hook/Behavior 总线 |
| 驱动扩展 | 更换配置驱动名 | 显式 import 可选包并注入实例 | 驱动是普通 Go 包，非字符串配置 |
| 云存储 | 文件系统 + 门面 | `storage.Store` + 独立 module `storage/s3` | 独立 module，不进核心依赖闭包 |
| 新公开能力 | Composer 包自动发现 | 登记 `package-layers.json` + ADR + 默认 off | 破坏性变更需 CHANGELOG `BREAKING` |

TP5.1 用服务提供者与门面实现"全局可用"，RiseGo 改为显式装配：

```php
<?php
// TP5.1：服务提供者全局注册 + 门面静态访问
return [
    'service' => [
        \app\common\service\CacheService::class,
        \app\common\service\StorageService::class,
    ],
];
// 业务侧：Cache::get('key'); Storage::disk('s3')->put(...);
```

## RiseGo 用法

### 17.1 包层级与依赖方向

包层级以 `docs/package-layers.json` 与 `docs/architecture-boundaries.md` 为准：

| 层级 | 代表包 | 默认状态 |
| --- | --- | --- |
| core | `risego`、`errs`、`database`、`orm`、`validate`、`cache`、`queue`、`session`、`middleware`、`paginate`、`lang`、`cli` | 随框架引入，能力仍按需装配 |
| optional | `cache/memory`、`cache/redis`、`cache/database`、`session/database`、`storage`、`storage/local`、`crypt`、`event`、`mail`、`view/i18n`、`database/decimal`、`queue/driver/redisbackend`、`schedule/pgrecorder`、`storage/s3`（独立 module） | 默认关闭，显式 import/注入 |
| professional | `audit`、`auth/rbac`、`auth/mfa`、`auth/oidc`、`idempotency`、`openapi`、`plugin` | 实验性/受限，opt-in |

强制方向：`errs` 是第 0 层，不依赖任何框架包；`tenant` 只依赖标准库与 `errs`；`database`/`orm`/`validate`/`cache`/`queue` 不依赖根包；`idempotency` 只依赖 `errs`/`database`；`plugin`/`openapi` 单向依赖根包；根包不得反向依赖可选包（depguard）；模板只能 import core。CI 由 depguard 与 `internal/archcheck` 守卫，`go.mod` 里看得见依赖方向。

### 17.2 插件契约

`Plugin` 接口只有三个方法：`Name()` 唯一标识、`Version()` 版本展示（建议 SemVer，`Register` 不校验格式）、`Register(app, deps) error`。`Register` 只做装配（中间件/关闭钩子/驱动注入），MUST NOT 发起网络请求，且 MUST NOT 调用 `app.Routes`（`App.Routes` 只能调用一次且在全部全局中间件之后执行，ADR-102）。插件路由以参数化函数（如 `func RegisterRoutes(r *risego.Router, deps Deps)`）导出，由 bootstrap 在唯一一次 `app.Routes(func(r *risego.Router){ ... })` 中按依赖顺序显式组合调用。可选 `Dependent` 接口声明依赖的其他插件名，必须在同次注册列表中且先于本插件。

```go
package extensiondoc

import (
	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/plugin"
)

// SetupPlugins 展示显式装配：函数式插件 + 依赖声明 + 失败即停。
func SetupPlugins(app *risego.App) error {
	logger := plugin.Func("demo-logger", "v1.0.0", func(app *risego.App, deps plugin.Deps) error {
		deps.Logger.Info("plugin registered")
		return nil
	})
	storage := plugin.Func("demo-storage", "v1.0.0", func(app *risego.App, deps plugin.Deps) error {
		return nil
	})
	// 依赖声明可用实现 Dependent 的类型；无依赖时保持声明顺序。
	return plugin.Register(app, plugin.Deps{}, logger, storage)
}
```

需要声明依赖时，用实现 `Dependent` 的类型替代 `plugin.Func`：

```go
package extensiondoc

import (
	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/plugin"
)

// typedPlugin 声明依赖 demo-logger，注册时会被排到被依赖者之后。
type typedPlugin struct{}

func (typedPlugin) Name() string    { return "typed-storage" }
func (typedPlugin) Version() string { return "v1.0.0" }
func (typedPlugin) Dependencies() []string {
	return []string{"demo-logger"}
}
func (typedPlugin) Register(app *risego.App, deps plugin.Deps) error {
	return nil
}
```

注册语义（`plugin/plugin.go`）：

- `app` 为 nil、插件为 nil、`Name()` 为空、同名重复注册都返回 `invalid_argument`。
- 同一 App 实例只允许成功进入一次 `Register`（`ClaimPluginRegistration`）；重复调用返回错误。
- `Register` 内禁止调用 `app.Routes`；路由扩展通过插件导出的路由函数在 bootstrap 唯一 `app.Routes` 中组合（避免 `Routes 只能调用一次` 或 `路由已构建后不得再注册全局中间件` panic）。
- 依赖按拓扑排序，缺失依赖或循环依赖返回 `invalid_argument`；无依赖约束时保持声明顺序。
- 任一插件返回错误即停止，不再调用后续插件；已发生的外副作用不回滚，当前 App 视为不可启动并整体丢弃，不得再 `Run`。
- 插件返回 `*errs.Error` 时保留原业务码；未知错误包装为 `internal_error` 并附插件名。

`plugin.Deps` 的应用级依赖字段均可为 nil，`Logger` 为 nil 时由 `Register` 注入 `slog.Default()`；请求级 `Context` 不进入注册阶段。DB 字段类型为最小接口 `plugin.Database`（`*database.DB` 实现），避免插件依赖具体驱动。

### 17.3 可选能力的显式装配

可选包不是"配置开关"，而是普通 Go 包：要用就 import，并在 bootstrap 创建实例后注入。

```text
# 典型装配顺序（示意，按项目实际 bootstrap 调整）
store := redis.New(redis.Options{Addr: os.Getenv("REDIS_ADDR")})   // cache/redis
app.Use(middleware.Session(sessionRedis.New(...), cfg))            // session/redis
local, _ := local.New("./uploads")                                 // storage/local
app.Routes(func(r *risego.Router) {
    r.Get("/files/{name}", fileHandler(local))                     // 显式注入 store
})
```

`storage/s3` 是独立 module（独立 `go.mod` 与 api-surface），核心 require 不引入其依赖；`view/i18n.Funcs` 返回 `template.FuncMap`，需经 `WithViewFuncs` 显式合并到 `view.Config.Funcs`；`metrics.NewCollector` 周期采集器默认无后台 goroutine，需显式构造。专业层能力（如 `idempotency`、`audit`、`openapi`）同理：默认 off，显式 import + 配置 + 注册。

### 17.4 不做 PHP 式全局注册

- 没有 `init()` 副作用：框架包与模板不得在 `init()` 注册全局状态、发网络请求或改默认配置。
- 没有服务定位器：依赖通过构造函数、`cli.Options`、`plugin.Deps` 或 App 选项传入；`bootstrap` 是唯一装配点。
- 没有反射发现/目录扫描：`make:module`/`make:resource` 生成 `app/<module>/module.go` 与 `bootstrap/modules_gen.go` 标记区；`make:command` 维护 `commands.All()`；都不读运行时目录。
- 没有通用 Hook 总线：TP5.1 的 10 个 Hook 位置在 `docs/02` §7.1 有固定替代；事务后回调用 `tx.OnCommit`，可靠持久事件用 `queue.DispatchTx`，停机逻辑用 `App.OnShutdown` 阶段 hook。

### 17.5 新增公开能力的准入

新增公开包/符号/Option 必须：登记 `docs/package-layers.json`（属 core/optional/professional 哪一层，或 symbol_exceptions）、附 `docs/adr/` 中的 ADR、默认关闭或行为不变、同步文档/Skills/示例、更新 `api-surface.json`。破坏性变更需在 CHANGELOG 标注 `BREAKING` 并附迁移说明；`internal/apisurface -diff` 对移除或改名的导出符号会拦截。新增模板依赖必须保持 core-only 闭包（`internal/archcheck` 守卫）。

## 与 TP5.1 的关键差异

!!! warning "迁移注意"
    - 没有服务提供者数组或 Composer 自动发现：插件是普通 Go module + 显式 `plugin.Register`；把扩展塞进配置文件不会生效。
    - 没有门面/Facade：`Cache::get()`、`Storage::disk()` 式静态调用要改成持有 `cache.Store`/`storage.Store` 实例并显式传递。
    - 没有 `Hook::add/listen` 全局监听：不要试图建立通用 Behavior 总线；使用框架给定的固定替代点，事务后进程内回调不保证跨实例持久。
    - 注册阶段禁止网络请求：`Register` 只做装配；需要在启动期连通性检查时用 `rise doctor --database/--redis` 或应用自身健康检查。
    - 注册失败没有回滚事务：已装配的插件不撤销，App 必须整体丢弃；不要在 `Register` 里做不可逆的外部写入。
    - `plugin` 包是实验性（v2.x 内同样受 SemVer 门禁冻结，`experimental` 仅表示接口设计可能在下一 major 调整）：不要把核心业务逻辑强绑在插件契约上；依赖方向只能是 plugin → 根包，不得反向。
    - 可选包不等于"配置打开就生效"：忘记 import 或注入实例会在运行时报 `internal_error`（如 `queue:work 需要 cli.Options.Worker`），不是静默降级。

## 常见错误与排查

| 现象 | 原因 | 处理 |
| --- | --- | --- |
| `plugin: 插件 "xxx" 重复注册` | 同名插件传入两次 | 检查 `Name()` 唯一性 |
| `plugin: 同一 App 只能调用一次 Register` | 对同一 App 二次注册 | 合并为一次调用，或新建 App |
| `app: Routes 只能调用一次` / `路由已构建后不得再注册全局中间件` | 插件在 `Register` 内调用了 `app.Routes` | 插件改为导出路由函数，由 bootstrap 唯一一次 `app.Routes` 组合调用（ADR-102） |
| `循环依赖: a -> b -> a` | `Dependent.Dependencies()` 成环 | 调整依赖声明，确保被依赖者先注册 |
| 注册返回 `invalid_argument` 但无业务码 | 插件返回了普通 error | 用 `*errs.Error` 携带稳定业务码 |
| 根包 import 可选包被 depguard 拦截 | 依赖方向反了 | 改为在应用/bootstrap 层装配 |
| 模板引入 optional/professional 包失败 | archcheck core-only 闭包检查 | 模板只 import core，扩展放应用代码 |
| 编译找不到 `storage/s3` | 独立 module 未 require | 在应用 `go.mod` 显式引入该 module |
| `view` 模板里没有 `pagination` 函数 | 未注册 view func | 用 `WithViewFuncs` 显式注册 `paginate.Links` 组合 |

## 相关章节

- [第 16 章 命令行](15-cli.md)：`make:module`/`make:command` 与 `cli.Options` 显式注册。
- [第 15 章 杂项](14-misc.md)：缓存/会话/存储驱动的可选装配。
- [第 8 章 数据库](07-database.md)：严格依赖方向与事务边界。
- [附录](18-appendix.md)：ADR 索引与包层级速查。
- 权威参考：[`docs/package-layers.json`](../package-layers.json)、[`docs/architecture-boundaries.md`](../architecture-boundaries.md)、`plugin/plugin.go`、`docs/05-实施与质量验收规范.md` §7。
