# 第 5 章 控制器

RiseGo 的控制器是普通 Go 结构体，方法签名与框架唯一合法的 Handler 形态 `func(ctx *risego.Context) error` 一致，可直接注册到路由。它只做三件事：解析输入、调用注入的 Service、组织响应；不写 SQL、不读 `http.Request`、不持有 `*Context`。本章依据 `docs/03-API设计规范.md` §3/§11、`internal/templates/crud/controller.go.tmpl` 与 `examples/blog-api/app/api/controller/post.go`。

## 本章解决什么

- 理解 Handler 唯一形态与 Controller 方法形态为什么要一致。
- 用构造函数注入 Service，避免全局容器与服务定位器。
- 按“DTO 入 → Service → DTO 出”组织动作，不直接编码 Model。
- 掌握列表、详情、创建、更新、删除五类动作的典型写法与错误透传方式。
- 知道 `rise make:resource` 生成的控制器长什么样，以及 `ResourceHandler` 接口如何约束资源路由。

## TP5.1 对照速览

| 能力 | TP5.1 | RiseGo | 差异提示 |
| --- | --- | --- | --- |
| 基类 | 继承 `think\Controller` | 普通结构体，无需继承 | 无 `$this->request`、无 `$this->validate` |
| 动作形态 | public 方法自动映射 | 方法签名即 Handler | 需显式注册到路由 |
| 请求获取 | `$this->request->param()` | `ctx.Bind` / `ParamInt64E` / `QueryInt` | 强类型读取器优先 |
| 业务位置 | 控制器调用模型 | 控制器调用 Service | Service 第一参数是 `context.Context` |
| 输出 | `return json(...)` / `view(...)` | `ctx.Success` / `Created` / `NoContent` | 统一包络 |
| 错误 | `throw new ValidateException` | `return err`（`*errs.Error` / `*validate.Errors`） | 由 ErrorHandler 映射 |
| 验证 | 控制器内 `$this->validate` | `ctx.Bind(&dto)` 自动验证 | 校验器可注入 |
| 资源动作 | 手工约定 CRUD 方法 | `ResourceHandler` 五方法接口 | 按实现的方法集注册 |
| 认证 | 控制器 `beforeAction` | 路由包装 `RequireAuth` / 分组中间件 | 生成 CRUD 默认 `required` |

TP5.1 侧常见的是控制器继承基类并直接取请求：

```php
<?php
// TP5.1：控制器继承基类，动作即方法
namespace app\index\controller;

class User extends Controller
{
    public function read()
    {
        $id = $this->request->param('id/d', 0);
        $user = UserModel::get($id);
        return json($user ? $user->toArray() : []);
    }
}
```

RiseGo 侧控制器通过构造函数拿到 Service，动作只解析输入并组织响应：

```text
type UserController struct {
	svc *service.UserService
}

func NewUserController(svc *service.UserService) *UserController {
	return &UserController{svc: svc}
}

func (c *UserController) Show(ctx *risego.Context) error {
	id, err := ctx.ParamInt64E("id")
	if err != nil {
		return err
	}
	u, err := c.svc.Find(ctx, id)
	if err != nil {
		return err
	}
	return ctx.Success("操作成功", toUserResponse(u))
}
```

## RiseGo 用法

### Handler 唯一形态与控制器方法

框架只接受 `func(ctx *risego.Context) error` 作为 Handler（根包定义为 `type Handler func(ctx *Context) error`），nil handler 在注册期 panic。Controller 方法只要签名一致就能直接注册：

```text
app.Routes(func(r *risego.Router) {
	r.Get("/api/v1/users/{id}", userCtrl.Show) // 方法值直接作为 Handler
})
```

### 构造函数注入

依赖在 bootstrap 构造一次，经构造函数传给 Controller；Controller 不调用 `ctx.App()` 取依赖：

```text
// bootstrap/app.go（节选）
db := database.New(pool)
userRepo := orm.New[model.User](db)
cacheStore := memory.New()
userSvc := service.NewUserService(db, userRepo, cacheStore)
userCtrl := controller.NewUserController(userSvc)
```

```text
// app/api/controller/user.go
type UserController struct {
	svc *service.UserService
}

func NewUserController(svc *service.UserService) *UserController {
	return &UserController{svc: svc}
}
```

### 列表与详情

列表负责解析分页参数与 include 白名单，详情负责严格读取路径参数；错误统一 `return err` 交给框架映射：

```text
func (h *PostController) Index(c *risego.Context) error {
	include, err := parsePostInclude(c.Query("include"))
	if err != nil {
		return err
	}
	page, err := h.svc.PaginateWithRelations(c, c.QueryInt("page", 1), c.QueryInt("per_page", 15), include)
	if err != nil {
		return err
	}
	items := make([]PostResponse, 0, len(page.Items))
	for i := range page.Items {
		items = append(items, toPostResponseWithInclude(&page.Items[i], include))
	}
	return c.Success("操作成功", paginateOf(page, items))
}
```

```text
func (h *PostController) Show(c *risego.Context) error {
	p, err := h.svc.Find(c, c.ParamInt64("id"))
	if err != nil {
		return err // errs.ErrNotFound → 404 包络
	}
	return c.Success("操作成功", toPostResponse(p))
}
```

`ParamInt64` 宽松读取（缺失/非法返回 0），需要严格校验时用 `ParamInt64E`（返回 `invalid_argument` 422）。

### 创建、更新与删除

创建用 `Bind` 绑定 DTO 并自动验证；成功后设置 `Location` 头并返回 201；删除成功返回 204：

```text
func (c *InvoiceController) Store(ctx *risego.Context) error {
	var req validate.CreateInvoiceRequest
	if err := ctx.Bind(&req); err != nil {
		return err // *validate.Errors → 422
	}
	m, err := c.svc.Create(ctx, service.CreateInvoiceInput{Title: req.Title})
	if err != nil {
		return err
	}
	ctx.Response().Header().Set("Location", "/api/v1/invoices/"+strconv.FormatInt(m.ID, 10))
	return ctx.Created("创建成功", toInvoiceResponse(m))
}
```

```text
func (c *InvoiceController) Destroy(ctx *risego.Context) error {
	id, err := ctx.ParamInt64E("id")
	if err != nil {
		return err
	}
	if err := c.svc.Delete(ctx, id); err != nil {
		return err
	}
	return ctx.NoContent()
}
```

PUT 是完整更新（未提交字段按零值写入），PATCH 用 `orm.Optional[T]` 三态语义（缺键不改、显式 `null` 仅 `:nullable` 允许、空补丁 422），两者都在 Service 层的事务内完成更新与回查。

### DTO 投影

Controller 不得把带秘密列的 Model 直接编码为响应；定义响应 DTO 并显式映射：

```text
type InvoiceResponse struct {
	ID    int64  `json:"id"`
	Title string `json:"title"`
}

func toInvoiceResponse(m *model.Invoice) InvoiceResponse {
	return InvoiceResponse{ID: m.ID, Title: m.Title}
}
```

分页结果按同一元数据重载-items 类型即可，见 `examples/blog-api/app/api/controller/post.go` 的 `paginateOf`。

### 资源控制器接口

`r.Resource` 按控制器实现的方法集注册动作，核心接口为：

```text
type ResourceHandler interface {
	Index(ctx *Context) error
	Store(ctx *Context) error
	Show(ctx *Context) error
	Update(ctx *Context) error
	Destroy(ctx *Context) error
}
```

可选接口 `Create` / `Edit` / `Patch` 按实现注册；实现 `Patch` 时 `PATCH prefix/{id}` 走 `Patch`，否则回落 `Update`。生成器产出的控制器已实现上述全部动作，路由文件通过显式参数接收认证包装：

```text
func RegisterInvoiceRoutes(g *risego.Group, ctrl *controller.InvoiceController, auth func(risego.Handler) risego.Handler) {
	if auth == nil {
		panic("routes.RegisterInvoiceRoutes: 认证包装 auth 不能为空")
	}
	g.Get("/invoices", auth(ctrl.Index))
	g.Get("/invoices/{id}", auth(ctrl.Show))
	g.Post("/invoices", auth(ctrl.Store))
	g.Put("/invoices/{id}", auth(ctrl.Update))
	g.Patch("/invoices/{id}", auth(ctrl.Patch))
	g.Delete("/invoices/{id}", auth(ctrl.Destroy))
}
```

`auth` 由 starter 的 `routes.RequireAuth` 提供：要求 `c.User() != nil`，否则返回 `ErrUnauthorized`。

## 与 TP5.1 的关键差异

!!! warning "迁移注意"

    控制器迁移时请放弃“基类替我做一切”的预期：

    1. 没有 `Controller` 基类、`$this->request`、`$this->validate`；这些内容分别是 `ctx` 读取器、`Bind` 与注入的验证器。
    2. Controller 不写 SQL、不读原始请求、不写响应底层；事务边界在 Service，响应由 `ctx` 方法记录意图。
    3. Service 第一参数必须是标准库 `context.Context`，不能声明 `*risego.Context`；Controller 直接把 `ctx` 传进去即可。
    4. 不要把 Model 直接放进 `Success`；先映射成 DTO，避免秘密列泄漏与字段漂移。

    ```text
    TP5.1：$this->request->param()  →  RiseGo：ctx.Bind(&dto) / ctx.ParamInt64E("id")
    TP5.1：$this->validate(...)     →  RiseGo：Bind 自动验证，返回 *validate.Errors → 422
    TP5.1：return json($model)      →  RiseGo：return ctx.Success("操作成功", toDTO(m))
    TP5.1：beforeAction 鉴权        →  RiseGo：路由包装 RequireAuth / 分组中间件
    ```

## 常见错误与排查

- **Controller 里调用 `ctx.App()` 取 DB**：违反分层约定；改为 bootstrap 注入 Service 再注入 Controller。
- **把 `*Context` 存到 Controller 字段**：请求结束后失效；Controller 结构体只放长期依赖（如 `svc`）。
- **直接 `return ctx.Success(...)` 后又改 Header**：响应方法只是记录意图，但应在调用 `Success` 前设置 Header，代码更清晰。
- **创建后忘记 `Location` 头**：生成器约定 201 响应带新资源地址；用 `ctx.Response().Header().Set` 在 `Created` 前设置。
- **PATCH 空补丁未报错**：使用 `orm.Optional[T]` + `PatchOf` + `Validate()` 投影校验；空补丁应为 422。
- **资源路由部分方法 405**：`Resource` 只注册已实现的方法；补齐方法或改用显式路由。
- **想看生成模板**：见 `internal/templates/crud/controller.go.tmpl` 与 `docs/quickstart.md` §1.1。

## 相关章节

- [第 1 章 序言](index.md)
- [第 2 章 基础](01-basics.md)
- [第 3 章 架构](02-architecture.md)
- [第 4 章 路由](03-routing.md)
- [第 6 章 请求](05-request.md)
- [第 7 章 响应](06-response.md)
