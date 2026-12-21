# 第 7 章 响应

RiseGo 的响应分两层：Handler 通过 `ctx.Success` / `Created` / `Error` 等方法“记录意图”，框架在 Handler 返回后统一写出；错误经 `DefaultErrorHandler` 映射为与成功响应同构的 `code/message/data` 包络。只有 `Stream` / `SSE` / `Download` / `ServeHTTP` 等直写接口会立即 commit。本章依据 `response.go`、`methods.go`、`errors.go`、`docs/03-API设计规范.md` §5/§6 与 `docs/06-错误模型与错误码规范.md`。

## 本章解决什么

- 区分 `JSON`（裸 JSON）与 `Success`（统一包络），按场景选用正确方法。
- 掌握成功响应与错误响应的包络结构，知道字段明细放在哪里。
- 理解缓冲模型：多次设置以最后一次为准，返回错误时缓冲被丢弃。
- 用 `*errs.Error` 与哨兵错误表达业务失败，用 `errors.Is` 判定，而不是字符串比较。
- 需要自定义包络时用 `WithEncoder`，需要开发调试页时仅开发环境装配 `DevErrorHandler`。
- 了解重定向、文件下载、流式与 SSE 的约束。

## TP5.1 对照速览

| 能力 | TP5.1 | RiseGo | 差异提示 |
| --- | --- | --- | --- |
| 成功响应 | `return json($data)` | `ctx.Success("操作成功", $data)` | 默认包 `code/message/data` |
| 创建响应 | `return json(..., 201)` | `ctx.Created("创建成功", $data)` | 固定 201，常配 `Location` |
| 空响应 | `return json([])` | `ctx.NoContent()` | 204，无 body |
| 裸 JSON | 同样 `json()` | `ctx.JSON($v)` | 不加包络，谨慎使用 |
| 错误响应 | 抛异常 + 异常处理器 | `return err`（`*errs.Error`） | 统一包络，生产不泄漏内部信息 |
| 校验错误 | 自定义 code/msg | `*validate.Errors` → 422 | `data.fields` 带字段明细 |
| 重定向 | `redirect($url)` | `ctx.Redirect($path, 302)` | 仅相对路径/白名单域 |
| 流式输出 | `response()->stream` | `ctx.Stream` / `ctx.SSE` | 立即 commit，不可再改状态码 |
| 包络定制 | 自己拼数组 | `WithEncoder(Encoder)` | 也可自定义 `ErrorHandler` |

TP5.1 侧直接返回数组并自己拼状态码：

```php
<?php
// TP5.1：直接返回响应，无统一包络
return json(['code' => 1, 'msg' => 'ok', 'data' => $list]);
return json(['code' => 0, 'msg' => '参数错误'], 422);
```

RiseGo 侧由框架产出统一包络：

```text
func (c *InvoiceController) Index(ctx *risego.Context) error {
	items, err := c.svc.List(ctx)
	if err != nil {
		return err
	}
	return ctx.Success("操作成功", items)
}
```

```json
{
  "code": "ok",
  "message": "操作成功",
  "data": [
    {"id": 1, "title": "A4 纸"}
  ]
}
```

## RiseGo 用法

### 响应方法一览

所有响应方法返回 `error` 以便 `return` 链式写法：

| 方法 | 语义 | 默认状态码 |
| --- | --- | --- |
| `JSON(v any)` | 裸 JSON，不加包络 | 200 |
| `Success(msg, data)` | 包络成功响应 | 200 |
| `Created(msg, data)` | 包络 + 201 | 201 |
| `NoContent()` | 空响应 | 204 |
| `Error(err)` | 用错误映射写出，返回 nil | 由错误决定 |
| `Redirect(url, code...)` | 重定向，目标须相对路径 | 302 |
| `View(name, data)` | 模板渲染 | 200 |
| `Download(path, filename)` | 文件下载，支持 Range/ETag | 200 |
| `Stream(contentType, fn)` | 流式输出，立即 commit | 200 |
| `SSE(fn)` | Server-Sent Events，立即 commit | 200 |
| `ServeHTTP(h)` | 标准库 handler 直写 | 由 h 决定 |

```text
_ = ctx.Success("操作成功", map[string]any{"id": 1})
_ = ctx.Created("创建成功", map[string]any{"id": 2})
_ = ctx.NoContent()
_ = ctx.JSON(map[string]any{"raw": true}) // 无包络
```

### 统一响应包络

默认编码器 `DefaultEncoder` 产出固定结构体，成功与错误同构：

```json
{
  "code": "not_found",
  "message": "资源不存在",
  "data": null
}
```

校验失败时 `data` 携带字段明细：

```json
{
  "code": "invalid_argument",
  "message": "参数错误",
  "data": {
    "fields": [
      {"field": "title", "rule": "required", "message": "标题不能为空"}
    ]
  }
}
```

`DefaultEncoder` 只序列化 `code` / `message` / `data`，字段顺序稳定；编码失败降级为 500 纯文本。

### 错误映射

业务错误用 `*errs.Error` 或根包 re-export 的哨兵，判定用 `errors.Is`：

```text
import (
	"errors"
	"github.com/baibanser/risego/v2"
)

func (c *InvoiceController) Show(ctx *risego.Context) error {
	m, err := c.svc.Find(ctx, ctx.ParamInt64("id"))
	if err != nil {
		if errors.Is(err, risego.ErrNotFound) {
			return risego.ErrNotFound.WithMessage("发票不存在")
		}
		return err
	}
	return ctx.Success("操作成功", toInvoiceResponse(m))
}
```

常用哨兵与状态码：`invalid_argument`（422）、`not_found`（404）、`unauthorized`（401）、`forbidden`（403）、`conflict`（409）、`rate_limited`（429）、`timeout`（504）、`internal_error`（500）、`payload_too_large`（413）。未识别错误统一映射为 `internal_error` 500，原始错误只写日志；`context.Canceled` 映射为 499 空响应。

### 缓冲模型

```text
Handler 调用 ctx.Success/Created/...  →  仅记录状态与 body 到缓冲
Handler 返回 nil                       →  框架统一写出缓冲
Handler 返回非 nil error               →  缓冲被丢弃，ErrorHandler 映射写出
Stream/SSE 已 commit                   →  后续 error 只能记日志，不再改状态码
```

中间件可在 `next(ctx)` 返回后改写 `ctx.Response()` 的 Header 与 Body，这正是压缩、安全头等后置处理的实现基础。流式/直写接口会先复制缓冲 Header 并标记 committed，因此安全头仍然生效。

### 自定义包络与错误处理器

```text
app := risego.New(
	risego.WithEncoder(myEncoder),
	risego.WithErrorHandler(myErrorHandler),
)
```

`Encoder` 接口：

```text
type Encoder interface {
	EncodeSuccess(code, message string, data any) ([]byte, error)
	EncodeError(e *errs.Error) ([]byte, error)
}
```

开发期可显式装配 `DevErrorHandler` 查看带 `request_id`、路由与 cause 链的调试页；生产环境必须使用默认处理器，避免泄漏 SQL/堆栈/内部路径。

### 重定向与直写

`Redirect` 只接受相对路径或白名单域，拒绝绝对地址、`//host`、反斜杠与控制字符，防开放重定向：

```text
return ctx.Redirect("/api/v1/invoices", 302)
```

标准库处理器（如 `/metrics`、pprof）可在 Handler 内直写：

```text
r.Get("/metrics", func(c *risego.Context) error {
	c.ServeHTTP(metricsHandler())
	return nil
})
```

`ServeHTTP` 会先复制缓冲 Header、标记 committed 并同步首写状态码，供日志/指标读取。

### 流式与 SSE

```text
func (c *StreamController) CSV(ctx *risego.Context) error {
	return ctx.Stream("text/csv", func(w io.Writer) error {
		_, err := io.WriteString(w, "id,title\n1,A4 纸\n")
		return err
	})
}
```

```text
func (c *StreamController) Events(ctx *risego.Context) error {
	return ctx.SSE(func(ev *risego.SSEWriter) error {
		return ev.Event("update", `{"id":1}`)
	})
}
```

一旦开始写入即 `ctx.ResponseCommitted() == true`，后续不得再改状态码。

## 与 TP5.1 的关键差异

!!! warning "迁移注意"

    响应层迁移时最容易误用三处：

    1. `JSON` 不带包络，`Success` 才带。业务接口应统一用 `Success` / `Created`；`JSON` 只在对接外部约定时使用。
    2. Handler 返回非 nil error 时，之前缓冲的成功响应会被丢弃。不要先 `Success` 再 `return err` 期待两者都生效。
    3. 生产默认处理器不泄漏内部错误文本；`DevErrorHandler` 仅限开发环境显式装配。

    ```text
    TP5.1：return json(['code'=>0,'msg'=>...])  →  RiseGo：return risego.ErrInvalid.WithMessage("参数错误")
    TP5.1：return json($data, 201)              →  RiseGo：return ctx.Created("创建成功", toDTO(m))
    TP5.1：抛出任意 Exception                   →  RiseGo：return err，由 ErrorHandler 映射为 500 安全包络
    TP5.1：response()->stream(...)              →  RiseGo：return ctx.Stream("text/csv", fn)
    ```

## 常见错误与排查

- **前端期待裸数组却拿到包络**：说明用了 `Success`；如协议要求裸 JSON，改用 `ctx.JSON`，但要在接口文档中标注例外。
- **状态码与预期不符**：`Created` 固定 201、`NoContent` 固定 204；需要其他状态时用 `ctx.Response().Header()` 配合，或自定义 ErrorHandler。
- **设置了 Header 但响应里没有**：在调用 `Success` / `Created` 之前设置 Header；或检查是否因返回 error 导致缓冲被丢弃。
- **校验错误 `data.fields` 为空**：确认返回的是 `*validate.Errors`；若被包装成普通 error，会落入 500。
- **重定向被拒绝**：目标必须是相对路径；绝对 URL 与 `//host` 会被判为开放重定向并返回 422。
- **流式后再写状态码无效**：`Stream` / `SSE` 已 commit，`ResponseCommitted()` 为 true，只能记录日志。
- **开发环境想看详细错误**：装配 `risego.WithErrorHandler(risego.DevErrorHandler{})`，但严禁带到生产。
- **完整错误码表与映射**：见 `docs/06-错误模型与错误码规范.md` 与 `docs/03-API设计规范.md` §5/§6。

## 相关章节

- [第 1 章 序言](index.md)
- [第 2 章 基础](01-basics.md)
- [第 3 章 架构](02-architecture.md)
- [第 4 章 路由](03-routing.md)
- [第 5 章 控制器](04-controller.md)
- [第 6 章 请求](05-request.md)
