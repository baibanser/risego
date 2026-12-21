# 第 4 章 路由

RiseGo 没有 TP5.1 的 `/模块/控制器/方法` 自动调度：所有路由都在 `App.Routes` 中显式注册，底层复用 Go 1.22+ 的 `net/http` ServeMux。本章覆盖基础方法、分组、参数约束、路由级选项、命名路由、资源路由与 Fallback，并说明注册期就会暴露的错误。接口签名与契约以 `docs/03-API设计规范.md` §7、`router.go`、`route_options.go` 为准。

## 本章解决什么

- 用 `Get/Post/Put/Patch/Delete/Head/Options` 注册路由，理解路径必须以 `/` 开头、禁止 `//`。
- 用 `Group` 做前缀与中间件复用，掌握嵌套分组的执行顺序。
- 用 `{id}` 表达路径参数，用 `Where` 做完整正则约束，并理解它不改变 ServeMux 匹配优先级。
- 用 `Use` / `RouteName` / `Named` / `URL` 实现路由级中间件与反向 URL 生成。
- 用 `Resource` 一次注册 RESTful 动作，用 `Fallback` 接管未匹配路径。
- 知道路由只在 `App.Routes` 阶段可写，冲突与拼写错误会在注册期 panic。

## TP5.1 对照速览

| 能力 | TP5.1 | RiseGo | 差异提示 |
| --- | --- | --- | --- |
| 调度方式 | 入口自动映射控制器/方法 | `App.Routes` 显式注册 | 无目录扫描、无注解路由 |
| 参数语法 | `:id` + `Route::pattern` | `{id}` + `Where("id", 正则)` | `:id` 会被归一化，但文档只教 `{id}` |
| 路由分组 | `Route::group('api', ...)` | `r.Group("/api/v1", func(g *Group){...})` | 前缀须 `/` 开头，禁止 `//` |
| 变量规则 | 全局 `pattern` 配置 | 逐路由 `Where` 选项 | 参数名拼错在注册期 panic |
| 中间件 | 控制器 `middleware` 属性 | `Use` 全局/分组/路由级 | 执行顺序固定，无 `ctx.Next()` |
| 资源路由 | `Route::resource` | `r.Resource("/users", ctrl)` | 按实现的方法集注册 |
| 命名路由 | `Route::name('...')` | `RouteName` / `Named` + `URL` | 重复名称注册期 panic |
| 未匹配路由 | 默认 404 页面 | 404 包络 + `Fallback` | 405 仍走 405，不走 Fallback |
| 静态资源 | `public/` 自动映射 | `r.Static("/assets", "./public")` | 拒绝路径穿越与符号链接 |

TP5.1 侧通常是路由文件加全局 pattern：

```php
<?php
// TP5.1：route/route.php
Route::pattern('id', '\d+');
Route::get('user/:id', 'user/read');
Route::group('api/v1', function () {
    Route::resource('post', 'post');
});
```

RiseGo 侧全部在 `bootstrap/app.go` 的 `app.Routes` 回调里声明：

```text
app.Routes(func(r *risego.Router) {
	r.Get("/user/{id}", users.Show, risego.Where("id", `[0-9]+`))
	r.Group("/api/v1", func(g *risego.Group) {
		g.Resource("/posts", posts)
	})
})
```

## RiseGo 用法

### 注册基础路由

方法签名统一为 `func(pattern string, h Handler, opts ...RouteOption)`；`Handler` 是 `func(ctx *Context) error`，nil handler 在注册期 panic：

```text
app.Routes(func(r *risego.Router) {
	r.Get("/api/v1/healthz", healthHandler)
	r.Post("/api/v1/invoice", createInvoice)
	r.Put("/api/v1/invoice/{id}", updateInvoice)
	r.Patch("/api/v1/invoice/{id}", patchInvoice)
	r.Delete("/api/v1/invoice/{id}", deleteInvoice)
	r.Head("/api/v1/ping", pingHandler)
	r.Options("/api/v1/ping", pingHandler)
})
```

路径规则：必须以 `/` 开头，不得包含 `//`；尾部斜杠默认严格匹配（`/a` 与 `/a/` 是两条路由）。`HEAD` 自动由 `GET` 路由承接并丢弃 body，`OPTIONS` 在启用 CORS 中间件时自动响应。路由冲突由 ServeMux 在注册期 panic。

### 分组与前缀

`Group` 继承父分组前缀与中间件快照，执行顺序为全局 → 父分组 → 子分组 → 路由 → Handler：

```text
app.Routes(func(r *risego.Router) {
	r.Group("/api/v1", func(g *risego.Group) {
		g.Use(middleware.Recover(), middleware.RequestID())
		g.Get("/users", users.Index)

		g.Group("/admin", func(sub *risego.Group) {
			sub.Use(middleware.RequirePermission("user.manage"))
			sub.Get("/users", admin.Index) // /api/v1/admin/users
		}, risego.Name("admin"))
	})
})
```

分组前缀会去掉尾部斜杠；`Prefix` 与 `Name` 是可选项，`Name` 只用于 `route:list` 展示。

### 路径参数与 Where 约束

参数用 `{id}`；`Where` 要求完整匹配（框架自动包裹 `^(?:...)$`），不匹配返回 `not_found` 404 包络且不进入 Handler：

```text
r.Get("/api/v1/orders/{id}", orders.Show,
	risego.Where("id", `[0-9]{1,12}`),
)
```

`Where` 的参数名必须存在于归一化后的 pattern，否则注册期 panic；非法正则同样注册期 panic。它不改变 ServeMux 的匹配优先级，只是在命中后、Handler 前多一道校验；全局/分组/路由中间件仍会执行到校验点。读取参数用 `c.Param("id")`、`c.ParamInt64E("id")` 或 `c.ParamUUID("id")`。

### 路由级选项

`Use` 为单条路由追加中间件；`RouteName` 登记名称供反向生成；`Named` 是链式命名注册器：

```text
r.Get("/api/v1/invoices/{id}", invoices.Show,
	risego.Use(middleware.RateLimit(60, time.Minute)),
	risego.RouteName("invoice.show"),
)

r.Named("invoice.pdf").Get("/api/v1/invoices/{id}/pdf", invoices.PDF)
```

反向生成使用 `App.RouteURL` 或 `Router.URL`，参数值按路径段转义，缺失或多余参数返回 `invalid_argument`：

```text
u, err := app.RouteURL("invoice.show", map[string]string{"id": "42"})
// u == "/api/v1/invoices/42"
```

`{path...}` 多段通配按段保留 `/` 并逐段转义，拒绝空段与 `.`/`..`。

### 资源路由

`Resource` 按控制器实现的方法集注册；核心五方法为 `Index/Store/Show/Update/Destroy`：

```text
type InvoiceController struct{ /* svc 注入 */ }

func (c *InvoiceController) Index(ctx *risego.Context) error   { return ctx.Success("ok", nil) }
func (c *InvoiceController) Store(ctx *risego.Context) error   { return ctx.Created("ok", nil) }
func (c *InvoiceController) Show(ctx *risego.Context) error    { return ctx.Success("ok", nil) }
func (c *InvoiceController) Update(ctx *risego.Context) error  { return ctx.Success("ok", nil) }
func (c *InvoiceController) Destroy(ctx *risego.Context) error { return ctx.NoContent() }

r.Resource("/api/v1/invoices", &InvoiceController{})
```

方法映射：`GET prefix` → Index，`POST prefix` → Store，`GET prefix/{id}` → Show，`PUT prefix/{id}` → Update，`PATCH prefix/{id}` → Update（实现 `Patch` 则走 Patch），`DELETE prefix/{id}` → Destroy。可选 `Create`（`GET prefix/create`）与 `Edit`（`GET prefix/{id}/edit`）按实现注册。未实现的方法不注册，命中时落入 405 包络；零动作注册期 panic。

`Resource` 接受 `opts ...RouteOption`，但 `RouteName` 不适用（注册期 panic）；`Where` 只作用于含该参数的 item 路由。

### Fallback 与静态资源

`Fallback` 接管未匹配路径，全局中间件仍生效，可额外 `Use`；405 不走 Fallback；`RouteName` 与 `Where` 不适用：

```text
r.Fallback(func(c *risego.Context) error {
	return risego.ErrNotFound
}, risego.Use(middleware.AccessLog(slog.Default())))

r.Static("/assets", "./public")
```

`Static` 内部使用 `http.FileServer`，带路径规范化与符号链接拒绝；分组下的 `Group.Static` 会挂载父前缀与中间件。

### 路由清单

```bash
go run . route:list
```

输出包含方法、pattern、分组名、路由名与中间件数量，可用于核对接线是否生效。

## 与 TP5.1 的关键差异

!!! warning "迁移注意"

    路由迁移时最容易错在“以为框架会兜底”：

    1. 没有 `Route::pattern` 全局规则；`Where` 是逐路由选项，且参数名拼错会在注册期 panic。
    2. 没有 `ctx.Next()`；中间件必须 `return next(ctx)` 严格单链，后置逻辑写在 `next` 返回之后。
    3. 路由只能在 `App.Routes` 阶段注册；构建完成后再注册或修改会 panic，不要在运行期动态加路由。
    4. 资源路由按“实现的方法集”注册，不是按接口全量注册；漏实现 `Destroy` 时 `DELETE` 会落到 405。

    ```text
    TP5.1：Route::get('user/:id', ...)          →  RiseGo：r.Get("/users/{id}", ...)
    TP5.1：Route::pattern('id', '\d+')          →  RiseGo：risego.Where("id", `[0-9]+`)
    TP5.1：Route::resource('post', 'post')      →  RiseGo：r.Resource("/posts", ctrl)
    TP5.1：控制器 middleware 属性              →  RiseGo：g.Use(...) / risego.Use(...)
    ```

## 常见错误与排查

- **注册期 panic “路由冲突（重复注册）”**：同一 method + pattern 被注册两次；检查分组拼接后的完整路径。
- **panic “Where 参数不存在于路由 pattern”**：参数名写错或该资源路由没有 `{id}`；核对归一化后的 pattern。
- **panic “路由只能在 App.Routes 注册阶段注册/修改”**：把注册代码移进 `app.Routes(func(r *Router){...})`。
- **期望 404 却得到 405**：路径命中了某个 pattern 但方法不符；这是设计行为，405 不走 Fallback。
- **`/a/` 访问不到 `/a`**：尾部斜杠默认严格匹配；如确需重定向，配置 `risego.WithTrailingSlashRedirect()` 并注意 301 可能改变 POST 方法。
- **命名路由 URL 生成报错**：检查名称是否注册、`params` 是否覆盖全部占位符且没有多余键。
- **更多契约细节**：见 `docs/03-API设计规范.md` §7.2 与 `docs/migration/tp51-to-risego.md` §2。

## 相关章节

- [第 1 章 序言](index.md)
- [第 2 章 基础](01-basics.md)
- [第 3 章 架构](02-architecture.md)
- [第 5 章 控制器](04-controller.md)
- [第 6 章 请求](05-request.md)
- [第 7 章 响应](06-response.md)
