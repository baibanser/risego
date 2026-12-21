# 第 6 章 请求

RiseGo 的请求读取以 `ctx.Bind(&dto)` 为主路径：按 `Content-Type` 选择单一来源解码，绑定成功后自动验证；路径参数、查询参数与 body 字段另有强类型读取器。`Input/All/Only/Except` 是 TP 迁移兼容层，返回 `any`，新代码应避免使用。本章依据 `context.go`、`form.go`、`docs/03-API设计规范.md` §8/§9 与 `docs/migration/tp51-to-risego.md` §4。

## 本章解决什么

- 用 DTO + `validate` 标签完成绑定与验证，理解“单一来源、不做多来源合并”。
- 用 `ParamInt64E` / `ParamUUID` / `QueryInt` / `PostInt64E` 等强类型读取器替代松散的 `any` 取值。
- 迁移期用 `tp` 标签或 `validate.FromRulesE` 承接 TP5.1 规则串，理解场景与消息的组合方式。
- 处理上传、超限与解析错误，知道 413 与 422 分别对应什么。
- 通过 `ctx.Session()` / `ctx.Cookie()` / `ctx.SetCookie` 读写会话与 Cookie，理解安全默认。

## TP5.1 对照速览

| 能力 | TP5.1 | RiseGo | 差异提示 |
| --- | --- | --- | --- |
| 参数获取 | `request()->param()` 多来源合并 | `ctx.Bind` 单一来源 | 不做 route/post/get 合并 |
| 路径参数 | `param('id/d')` | `ParamInt64E` / `ParamUUID` | 严格读取器返回 422 |
| 查询参数 | `input('get.page', 1)` | `QueryInt("page", 1)` | 默认值显式传入 |
| 验证器 | `Validate` 类 + 场景 | `validate` 标签 / `tp` 标签 / `FromRulesE` | 统一产出 `*validate.Errors` |
| 验证错误 | `getError()` 字符串 | `data.fields` 字段明细 | 映射为 422 包络 |
| 上传 | `request()->file('f')` | `ctx.File("f")` + 白名单 | 默认 8MB，超限 413 |
| Cookie | `Cookie::get/set` 门面 | `ctx.Cookie` / `ctx.SetCookie` | 默认 `HttpOnly`/`Secure`/`Lax` |
| Session | `Session::get/set` 门面 | `ctx.Session()` | 无全局 Facade |
| 输入裁剪 | `only()` / `except()` | `ctx.Only` / `ctx.Except` | 仅用于日志/审计，不用于业务 |

TP5.1 侧常用 `param()` 一把梭并手工调验证器：

```php
<?php
// TP5.1：param 合并取参 + 验证器
$param = request()->param();
$validate = validate('Invoice');
if (!$validate->check($param)) {
    return json(['code' => 0, 'msg' => $validate->getError()]);
}
$title = $param['title'] ?? '';
```

RiseGo 侧用 DTO 标签一次完成绑定与验证：

```text
type CreateInvoiceRequest struct {
	Title string `json:"title" form:"title" validate:"required,min=2,max=64"`
	Email string `json:"email" form:"email" validate:"required,email"`
}

func CreateInvoice(c *risego.Context) error {
	var req CreateInvoiceRequest
	if err := c.Bind(&req); err != nil {
		return err // *validate.Errors → 422，字段明细在 data.fields
	}
	return c.Created("创建成功", map[string]any{"title": req.Title})
}
```

## RiseGo 用法

### Bind 与单一来源

`Bind` 按 `Content-Type` 决定来源：`application/json` → body；`application/x-www-form-urlencoded` / `multipart/form-data` → 表单；GET/DELETE 及未声明类型 → query。绑定目标必须是指针；绑定成功后自动执行验证：

```text
// application/json：从 body 解码
var in CreateInvoiceRequest
if err := c.Bind(&in); err != nil {
	return err
}

// GET 查询：从 query 解码（form 标签优先，其次 json 标签，再字段名小写）
type ListQuery struct {
	Page    int    `form:"page"`
	PerPage int    `form:"per_page"`
	Keyword string `form:"keyword"`
}
var q ListQuery
if err := c.Bind(&q); err != nil {
	return err
}
```

表单/query 的类型矩阵支持标量、`time.Time`、嵌套 struct、切片（重复键 `?ids=1&ids=2`）与定长数组；map/func/chan/接口不支持，返回 422。解析失败返回 `invalid_argument`（422），请求体超限返回 `payload_too_large`（413）。

### 强类型读取器

读取器分为宽松与严格两档；新代码优先严格档：

```text
id, err := c.ParamInt64E("id")   // 缺失/非整数/越界 → invalid_argument 422
uid, err := c.ParamUUID("id")    // 非 UUID → 422
page := c.QueryInt("page", 1)    // 缺失/非法 → 默认值
n, err := c.PostInt64E("amount") // JSON 数字须为范围内整数，字符串按十进制解析
raw := c.Param("id")             // 原始字符串
xff := c.Header("X-Forwarded-For")
ck := c.Cookie("prefs")
```

`ParamInt64` / `PostInt64` / `QueryInt64` 是宽松兼容接口，缺失或非法返回 0 或默认值，与合法 0 不可区分；需要区分时用 `...E` 版本。读取/解码阶段的错误可用 `c.BodyError()` 统一检查。

### 验证：标签与场景

新代码优先 `validate:"..."` 标签（逗号分隔参数，使用 go-playground 规则）：

```text
type UpdateUserRequest struct {
	Username string `json:"username" validate:"required,min=3,max=30"`
	Email    string `json:"email" validate:"required,email"`
}
```

迁移期可用 `tp:"..."` 标签或字符串规则 map；`FromRulesE` 对未知规则明确报错，`FromRules` 仅兼容旧代码：

```text
import "github.com/baibanser/risego/v2/validate"

func BuildRules() (*validate.RuleSet, error) {
	rules, err := validate.FromRulesE(map[string]string{
		"title": "require|max:64",
		"email": "require|email",
	})
	if err != nil {
		return nil, err
	}
	return rules.Scene("edit").Messages(map[string]string{
		"title.require": "标题不能为空",
	}), nil
}
```

`RuleSet` 的 `Scene` / `Only` / `Append` / `Remove` / `Messages` 都是不可变操作，原对象可并发复用；同一字段同时有 `validate` 与 `tp` 标签时 `validate` 优先。`unique` / `requireCallback` 这类需要 DB 的规则由应用层通过 `Validator.WithRule` 注入闭包；需要让 `Bind` 使用实例规则时用 `risego.WithValidator(v)` 装配。

### 兼容层：Input / Only / Except

`Input` 按固定顺序 body > form > query > path 查找，与 TP 的 route > post > get 不同；返回 `any`，仅供迁移过渡：

```text
v := c.Input("keyword", "")          // 顺序：body > form > query > path
safe := c.Only("title", "price")     // 白名单裁剪，防批量赋值
audit := c.Except("password")        // 黑名单裁剪
all := c.All()                       // 合并集合，仅用于日志/审计
```

不要把这些 `map[string]any` 直接当业务对象使用；业务路径请用 DTO 与强类型读取器。

### 上传与请求体上限

上传文件大小由 `WithMaxUpload`（默认 8MB）经 `http.MaxBytesReader` 统一施加，超限映射 413：

```text
app := risego.New(risego.WithMaxUpload(16 << 20))
```

```text
f, err := c.File("avatar")
if err != nil {
	return err
}
// 校验扩展名白名单、内容嗅探（http.DetectContentType）、随机重命名后保留扩展名
if err := f.Save("./storage/avatar/" + newName); err != nil {
	return err
}
```

临时文件由框架在请求结束时清理；`ctx.File` 打开的文件句柄随请求统一关闭。

### Session 与 Cookie

会话由中间件装配，未启用时 `c.Session()` 返回 nil；Cookie 写入走缓冲 Header：

```text
s := c.Session()
if s != nil {
	_ = s.Set("flash", "saved")
}

c.SetCookie("prefs", "dark",
	risego.WithMaxAge(time.Hour),
	risego.WithSameSite(http.SameSiteLaxMode),
)
c.ClearCookie("legacy_prefs")
```

默认 `HttpOnly=true`、`Secure=true`、`SameSite=Lax`、`Path=/`；本地 HTTP 开发需显式 `risego.WithInsecure()` 或 `WithSecure(false)`。`__Host-` / `__Secure-` / `SameSite=None` 规则不降级，非法名称/值/属性在写入前 panic。浏览器请求示例：

```http
POST /api/v1/invoices HTTP/1.1
Host: 127.0.0.1:8080
Content-Type: application/json
X-Csrf-Token: <token>

{"title":"A4 纸","email":"a@example.com"}
```

## 与 TP5.1 的关键差异

!!! warning "迁移注意"

    请求层迁移时最常见的是“取值顺序”和“验证错误结构”两处误判：

    1. `Bind` 不合并多来源；`Content-Type` 决定唯一来源。不要指望 query 与 body 同名字段自动二选一。
    2. 兼容层 `Input` 的顺序是 body > form > query > path，与 TP 的 route > post > get 不同；迁移时逐处核对。
    3. 验证失败返回 `*validate.Errors`，HTTP 422，字段明细在 `data.fields`；不要再拼 `getError()` 字符串当业务错误码。
    4. `FromRules` 对未知规则仍 panic；迁移期统一用 `FromRulesE`，并用 `WithValidator` 承接实例规则。

    ```text
    TP5.1：request()->param()            →  RiseGo：ctx.Bind(&dto) / 强类型读取器
    TP5.1：$validate->getError()          →  RiseGo：return err → 422，data.fields 含字段明细
    TP5.1：Validate 场景 + 消息           →  RiseGo：RuleSet.Scene(...).Messages(...)
    TP5.1：Cookie::set / Session::set     →  RiseGo：ctx.SetCookie / ctx.Session()
    ```

## 常见错误与排查

- **Bind 返回 422 且提示“查询参数解析失败”**：GET/DELETE 默认从 query 解码；检查 `form` / `json` 标签与字段类型。
- **路径参数取到 0**：`ParamInt64` 宽松读取掩盖了非法值；改用 `ParamInt64E` 获得 422。
- **`FromRules` panic**：出现未知/未支持规则；改用 `FromRulesE` 获取明确错误。
- **验证消息未生效**：检查是否用了实例规则却未通过 `risego.WithValidator` 装配；默认实例对未注入的 `tp` 规则会 fail-fast。
- **上传返回 413**：请求体超过 `WithMaxUpload` 上限；调大上限或前端分片。
- **Cookie 本地写不进去**：HTTP 环境需显式 `WithInsecure()`；生产不得降级 `Secure`。
- **想知道更多字段类型细节**：见 `docs/03-API设计规范.md` §8.1 类型矩阵与 `form.go`。

## 相关章节

- [第 1 章 序言](index.md)
- [第 2 章 基础](01-basics.md)
- [第 3 章 架构](02-architecture.md)
- [第 4 章 路由](03-routing.md)
- [第 5 章 控制器](04-controller.md)
- [第 7 章 响应](06-response.md)
