# 第 3 章 架构

本章解释 RiseGo 为什么“没有容器、没有门面、没有全局 Hook 总线”：应用级依赖在 `bootstrap` 一次性构造并注入，请求级数据只在 `*risego.Context` 中流动，事务级 `*database.Tx` 只作为显式参数传递。理解这三条边界，后面关于路由、控制器、请求与响应的写法就都能自洽。依据主要来自 `docs/02-总体架构设计规范.md`、`docs/03-API设计规范.md` 与 `examples/blog-api/bootstrap/app.go`。

## 本章解决什么

- 分清三类数据：应用级依赖（`*database.DB`、`cache.Store`）、请求级数据（`*risego.Context`）、事务级句柄（`*database.Tx`）。
- 理解分层与依赖方向：`errs` 是最底层，核心包不得依赖根包，框架包不得 import `app/...`。
- 掌握唯一装配点 `bootstrap` 的职责：读配置、建组件、构造 Service、注册中间件与路由、登记停机钩子。
- 看懂请求生命周期与缓冲响应模型，知道 Handler 返回错误时缓冲响应会被丢弃。
- 知道 TP5.1 的 10 个 Hook 分别由哪些显式组件替代，以及优雅停机的固定顺序。

## TP5.1 对照速览

| 能力 | TP5.1 | RiseGo | 差异提示 |
| --- | --- | --- | --- |
| 架构风格 | MVC + 门面 + 容器 | 分层 + 构造函数注入 | 无全局服务定位器 |
| 应用初始化 | `app_init` Hook | `bootstrap.New` 显式构造 | 装配点唯一且可读 |
| 依赖获取 | `Container::get` / `Db::name` | 构造函数参数传入 | 无 `ctx.DB()` 等访问器 |
| 业务分层 | controller + model | controller / service / model / validate | Controller 不写 SQL |
| 请求上下文 | `$this->request` 长期持有 | 每请求新建 `*Context`，返回后不持有 | 不池化，异步需 `WithoutCancel` |
| 事务 | `Db::transaction` 闭包隐式 `$this` | `db.Transaction(ctx, func(ctx, tx) error)` | 闭包内用 `tx` 重建仓储 |
| 事件拦截 | `Hook::listen` / Behavior | 中间件 / `event.Bus` / `orm.Hooks` | 无通用 Hook 总线 |
| 错误处理 | 异常 + 统一异常处理器 | `*errs.Error` + `DefaultErrorHandler` | 判定用 `errors.Is` |
| 停机 | 无统一阶段 | `App.OnShutdown` 固定五阶段 | App 不拥有 DB/Redis |

TP5.1 侧典型是门面静态调用加容器取服务：

```php
<?php
// TP5.1：门面 + 容器
$user = Db::name('user')->where('id', 1)->find();
$cacheKey = 'user:1';
$cached = Cache::get($cacheKey);
$service = app()->make(UserService::class);
```

RiseGo 侧同样的依赖在 bootstrap 构造一次，再经构造函数传给 Service 与 Controller：

```text
// 节选，完整实现见 examples/blog-api/bootstrap/app.go
db := database.New(pool)
userRepo := orm.New[model.User](db)
cacheStore := memory.New()
userSvc := service.NewUserService(db, userRepo, cacheStore)

app := risego.New(risego.WithDB(db))
app.Routes(func(r *risego.Router) {
	r.Group("/api/v1", func(g *risego.Group) {
		g.Get("/users", controller.NewUserController(userSvc).Index)
	})
})
```

## RiseGo 用法

### 分层与依赖规则

包依赖方向由 depguard 与架构测试守护，违反即 CI 失败（见 `docs/02-总体架构设计规范.md` §2）：

```text
errs（第 0 层，零框架依赖）
   ↑ 被所有层引用
risego 根包（App / Context / Handler）
   ↓ 只允许根包向下依赖
router / middleware / database / validate / session / cache
   ↓
internal/*（实现细节，不对外承诺）
```

关键规则：`database`、`orm`、`validate`、`cache`、`queue` 不得依赖根包（可依赖 `errs`）；框架包不得 import `app/...` 或 `examples/...`；可选重依赖（如云 SDK）独立成 module。`docs/package-layers.json` 给出机器可读的 core / optional / professional 归层清单。

### 唯一装配点 bootstrap

`bootstrap/app.go` 负责全部装配，运行期没有容器解析：

```text
// 装配顺序示意（见 docs/02-总体架构设计规范.md §6）
func New(ctx context.Context) (*risego.App, error) {
	cfg, err := config.Load[Config]("config")
	if err != nil {
		return nil, err
	}
	pool, err := database.Open(ctx, database.Options{DSN: cfg.DB.DSN})
	if err != nil {
		return nil, err
	}
	db := database.New(pool)

	cacheStore := memory.New()
	users := service.NewUser(db, cacheStore)
	api := controller.NewUserController(users)

	app := risego.New(risego.WithDB(db))
	app.Routes(func(r *risego.Router) {
		r.Group("/api/v1", func(g *risego.Group) {
			g.Get("/users", api.Index)
			g.Get("/users/{id}", api.Show)
		})
	})
	return app, nil
}
```

`WithDB` 只用于 `/readyz` 健康检查与自动等待 `OnCommit` 回调；`App` **不负责** `Close` DB/Redis，资源关闭由 bootstrap 注册 `StageClose` 钩子显式完成。业务代码从 bootstrap 注入获取自己的引用，不得经 `ctx.App()` 取用。

### Service 层契约

Service 第一个参数必须是标准库 `context.Context`（`*Context` 满足该接口，可直接传入），不得声明 `*risego.Context`，也不读 HTTP 请求、不写响应：

```text
type UserService struct {
	db    *database.DB
	cache cache.Store
}

func NewUser(db *database.DB, c cache.Store) *UserService {
	return &UserService{db: db, cache: c}
}

func (s *UserService) Paginate(ctx context.Context, page, perPage int) (*paginate.Result[model.User], error) {
	// 事务边界与查询上限在 Service 层显式处理
	return s.repo.Paginate(ctx, page, perPage)
}
```

事务闭包必须显式使用 `tx` 重建执行器，禁止在闭包内用外层 `db`（框架提供 `WithTxGuard` 检测）：

```text
err := db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
	repo := orm.New[model.Invoice](tx)
	if err := repo.Create(ctx, &model.Invoice{Title: "A"}); err != nil {
		return err
	}
	return nil
})
```

### 请求生命周期与缓冲响应

```text
Accept
 → 全局中间件（Recover / RequestID / AccessLog / SecurityHeaders / CORS）
 → 分组中间件 → Router 匹配 → 每请求新建 *Context（不池化）
 → Handler（Bind → Service → 响应方法记录意图）
 → 返回 error？丢弃缓冲响应，ErrorHandler 映射写出
 → 缓冲响应写出 → 后置中间件（压缩/缓存头/指标）→ 请求结束丢弃 Context
```

除 `Stream` / `SSE` 等直写接口外，响应方法只记录意图；同一 handler 多次设置响应，最后一次生效；Handler 返回非 nil error 时缓冲被丢弃。详见第 7 章与 `docs/03-API设计规范.md` §5。

### TP5.1 Hook 的替代位置

RiseGo 不新增通用 Hook/Behavior/标签总线。10 个 TP5.1 Hook 的固定替代位置见 `docs/02-总体架构设计规范.md` §7.1，常用映射如下：

| TP5.1 Hook | RiseGo 替代位置 |
| --- | --- |
| `app_init` | `bootstrap.New` 中的显式初始化 |
| `app_begin` | 全局中间件（`RequestID` / `AccessLog` / 鉴权 / 限流） |
| `action_begin` | 路由/分组中间件或 Handler 内前置调用 |
| `view_filter` | 响应中间件改写缓冲响应、模板函数配置 |
| `app_end` | 中间件 `next` 之后的收尾逻辑 |

领域事件用 `event.Bus`，写入/删除事件用 `orm.Hooks`，资源收尾用 `App.OnShutdown`。

### 优雅停机

停机顺序固定，见 `docs/02-总体架构设计规范.md` §5：

```text
SIGTERM
 → 停止接受新连接 → 等待在途请求（默认 15s）
 → StageScheduler hook → StageQueue hook
 → 自动排空 OnCommit → 刷新日志/trace
 → StageClose hook（关闭 DB/Redis）→ 退出
```

```text
app.OnShutdown(risego.StageClose, "database", func(ctx context.Context) error {
	return db.Close()
})
```

`App.Shutdown` 只执行 HTTP 排空与已注册阶段 hook；进程内使用的 Queue/Scheduler 组件，其 `WithShutdownTimeout` 必须严格小于对应 App 阶段预算，否则应改用独立 `queue:work` / `schedule:run` 进程。

## 与 TP5.1 的关键差异

!!! warning "迁移注意"

    架构层面的三个“不要”：

    1. 不要在 Controller 或 Service 里 `ctx.App()` 取 DB，也不要期待 `ctx.DB()` / `ctx.Cache()` 存在；应用级依赖一律经 bootstrap 注入。
    2. 不要把 `*risego.Context` 传给后台 goroutine；异步任务用 `context.WithoutCancel(ctx)` 派生标准库 context。
    3. 不要用 `Hook::listen` 的思路找全局事件总线；拦截用中间件，领域事件用 `event.Bus`，写事件用 `orm.Hooks`。

    ```text
    TP5.1：$this->request 长期持有    →  RiseGo：*Context 仅单请求，返回后不持有
    TP5.1：Db::transaction 隐式闭包  →  RiseGo：db.Transaction(ctx, func(ctx, tx) error {...})
    TP5.1：Hook::listen('app_end')   →  RiseGo：中间件收尾 / OnShutdown(StageClose, ...)
    ```

## 常见错误与排查

- **在事务闭包里仍用外层 `db`**：会出现事务外写入；改为 `orm.New[T](tx)` 或在闭包内重建执行器。
- **把 `*Context` 存到结构体字段或 goroutine**：请求结束后该对象被丢弃；改为传值或 `context.WithoutCancel(ctx)`。
- **DB 提前被关闭**：`App` 不会替你 `Close`；检查 bootstrap 是否注册了 `StageClose` 钩子，且顺序在排空之后。
- **停超时报错**：核对组件 `WithShutdownTimeout` 与 App 阶段预算；默认值不能直接组合，详见 `docs/02-总体架构设计规范.md` §5。
- **架构测试失败**：检查是否从框架包 import 了 `app/...`，或 core 模板引入了 optional/professional 包。
- **想继续看请求细节**：读第 4 章路由与第 6 章请求；分层清单见 `docs/architecture-boundaries.md`。

## 相关章节

- [第 1 章 序言](index.md)
- [第 2 章 基础](01-basics.md)
- [第 4 章 路由](03-routing.md)
- [第 5 章 控制器](04-controller.md)
- [第 6 章 请求](05-request.md)
- [第 7 章 响应](06-response.md)
