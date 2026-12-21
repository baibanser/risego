# 第 12 章 错误和日志

RiseGo 用 `*errs.Error` 作为全框架的一等错误类型：业务码稳定，HTTP 状态由映射决定，底层原因只进入日志。所有错误通过 `errors.Is`/`errors.As` 判定，禁止比较错误字符串。默认错误处理器统一写出 JSON 包络，并为每个错误生成结构化日志；开发期可临时查看带定位信息的错误页，但生产环境不能泄漏 SQL、堆栈或内部路径。

## 本章解决什么

- 把 TP5.1 的数字 code、异常和手工 `Log::error` 收敛到统一错误模型。
- 构造业务错误、设置状态码、包装底层原因，并用哨兵判定错误。
- 理解验证错误、未认证、未命中、超时、请求体过大与未知错误的默认映射。
- 记录 `error_code`、`message`、`cause`、`request_id` 等日志字段，并做脱敏。
- 在开发排障与生产安全之间做出正确配置。

## TP5.1 对照速览

| 能力 | TP5.1 | RiseGo | 差异提示 |
| --- | --- | --- | --- |
| 错误载体 | 异常、数组返回或 `Result` 对象 | `*errs.Error` | 组件层与业务层共用同一类型 |
| 错误判定 | 比较 code 字符串或异常类 | `errors.Is` / `errors.As` | 不比较 `Error()` 文本 |
| 业务码 | 项目自定义数字或字符串 | 小写点分隔稳定码 | 动态值放 `Meta`，不拼进码 |
| HTTP 状态 | 手动设置 response | `Error.Status` 与默认映射 | 业务码与状态码解耦 |
| 底层原因 | 异常消息直接展示 | `errs.Wrap` 保存 cause | cause 只进日志，不进生产响应 |
| 字段校验 | `validate` 返回消息数组 | `*validate.Errors` → 422 | 字段明细在响应 `data` 中 |
| 日志 | `Log::error()` 门面 | `slog` + `ctx.Logger()` | 请求日志自动携带 request_id |
| 调试页 | 调试模式异常页面 | `DevErrorHandler{}` | 生产必须使用默认处理器 |

TP5.1 常见写法是“记录一条日志，再手工组织响应”，容易出现日志与响应字段不一致：

```php
<?php
try {
    $user = User::find($id);
    if (!$user) {
        throw new \Exception('not found', 1001);
    }
} catch (\Exception $e) {
    Log::error('load user failed', ['id' => $id, 'msg' => $e->getMessage()]);
    return json(['code' => 1001, 'msg' => '用户不存在'], 404);
}
```

## RiseGo 用法

### 统一错误类型与哨兵

`errs.Error` 包含 `Code`、`Status`、`Message`、`Meta` 和私有 cause。`Code` 必须小写点分隔；非法码在 `NewError` 时 panic，因为这属于程序员错误。状态码合法范围是 100..599，越界的 `WithStatus` 会被忽略。

```go
package errordemo

import (
	"context"
	"errors"

	"github.com/baibanser/risego/v2/errs"
)

func LoadUser(ctx context.Context, find func(context.Context) (*string, error)) (*string, error) {
	user, err := find(ctx)
	if err == nil {
		return user, nil
	}
	if errors.Is(err, errs.ErrNotFound) {
		return nil, errs.NewError("user.not_found", "用户不存在").WithCause(err)
	}
	return nil, errs.Wrap(err, "user.load_failed", "读取用户失败")
}

func IsMissing(err error) bool {
	return errors.Is(err, errs.ErrNotFound)
}
```

框架通用哨兵包括 `ErrInvalid`、`ErrNotFound`、`ErrUnauthorized`、`ErrForbidden`、`ErrConflict`、`ErrRateLimited`、`ErrTimeout`、`ErrInternal`。根包 `risego` 会 re-export 这些通用哨兵；组件层哨兵仍从 `errs` 包引用。

| 哨兵 | 业务码 | 默认 HTTP |
| --- | --- | --- |
| `errs.ErrInvalid` | `invalid_argument` | 422 |
| `errs.ErrNotFound` | `not_found` | 404 |
| `errs.ErrUnauthorized` / `errs.ErrForbidden` | `unauthorized` / `forbidden` | 401 / 403 |
| `errs.ErrConflict` / `errs.ErrRateLimited` | `conflict` / `rate_limited` | 409 / 429 |
| `errs.ErrDeadlock` | `db.deadlock` | 409 |
| `errs.ErrUniqueViolation` | `db.unique_violation` | 409 |
| `errs.ErrPayloadTooLarge` | `payload_too_large` | 413 |
| `errs.ErrMiss` | `cache.miss` | 404 |

业务码使用 `<module>.<reason>`，例如 `order.already_paid`。码保持稳定，废弃码不要复用；用户 ID、表名、SQL 片段等动态内容放在 `Meta`，不要拼进码。默认编码器会把 `Meta` 写入响应 `data`，因此只能放可公开的数据，绝不能放内部路径、cause 或凭据。

### Handler 返回错误与默认映射

Handler 的签名固定为 `func(ctx *risego.Context) error`。返回错误即可，不要在 Handler 内手工写错误 JSON；框架通过可替换的 `ErrorHandler` 完成映射和写出。

```go
package errorhttp

import (
	"log/slog"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/errs"
)

func BuildApp() *risego.App {
	app := risego.New(
		risego.WithLogger(slog.Default()),
	)
	app.Routes(func(r *risego.Router) {
		r.Get("/users/{id}", func(ctx *risego.Context) error {
			ctx.Logger().Info("load user", "step", "begin")
			return errs.NewError("user.not_found", "用户不存在", errs.WithStatus(404))
		})
	})
	return app
}
```

默认映射规则如下：

| 错误来源 | 业务码 | HTTP | 说明 |
| --- | --- | --- | --- |
| `*validate.Errors` | `invalid_argument` | 422 | `data` 携带字段、规则、消息明细 |
| `*errs.Error` | 其 `Code` | 其 `Status` | 使用错误自带状态码 |
| `context.Canceled` | `client_closed` | 499 | 空响应，不写 body，仍记录 Info 日志 |
| `context.DeadlineExceeded` | `timeout` | 504 | 通用文案，原始错误仅日志可见 |
| `*http.MaxBytesError` | `payload_too_large` | 413 | 请求体或上传超限 |
| panic（Recover 捕获） | `internal_error` | 500 | 堆栈进日志，错误仍进入观测链 |
| 未识别 error | `internal_error` | 500 | 通用文案，不泄漏原始文本 |

错误响应使用统一包络，成功响应使用同一个 `code`/`message`/`data` 结构：

```json
{"code": "user.not_found", "message": "用户不存在", "data": null}
```

需要覆盖错误处理时可装配自定义 `risego.ErrorHandler`，但必须保留生产安全约束：不输出 cause、SQL、堆栈、DSN 或内部路径。

### 日志字段与级别

默认错误处理器对每条错误调用 `ctx.Logger()`。该 logger 惰性构造并自动附带 `request_id`，存在 trace 时附带 `trace_id`。错误日志字段包括 `error_code`、`message`，存在 cause 时展开完整错误链写入 `cause`。4xx 使用 Info，5xx 使用 Error，`client_closed` 使用 Info。

```text
level=ERROR msg="request error" request_id=7f3c... trace_id=... error_code=internal_error message="服务内部错误" cause="..."
```

`cause` 来自 `errs.Wrap` 或 `WithCause`，通过 `errors.Unwrap` 展开，支持 `errors.Join`；深度有上限以防止异常链循环。非 HTTP 场景（队列消费者、定时任务的 CLI 进程）没有框架自动注入的 request_id，调用方需要自行补上关联 ID 后再记录。

日志脱敏是硬性要求：`password`、`token`、`secret`、`authorization` 一类字段显示为 `***`；SQL 日志参数同样脱敏。默认不记录请求体，除非显式开启且已完成脱敏。`AccessLog` 会把 `*errs.Error` 的 `error_code` 写入访问日志，便于按业务码聚合。

### 开发与生产分流

开发期可以装配 `DevErrorHandler{}`：`view.*` 错误显示转义 HTML 页面，包含文件、行列、源码片段、include 调用链与 cause；非视图错误仍在 JSON 顶层附加 `debug`。该处理器仅用于本地或开发环境，生产必须使用默认处理器。

```go
package errordev

import "github.com/baibanser/risego/v2"

func DevApp() *risego.App {
	return risego.New(
		risego.WithErrorHandler(risego.DevErrorHandler{}),
	)
}
```

模板错误的文件定位只进 cause，不进 `Meta`；因为 `Meta` 会进入响应 `data`。这一约束同样适用于业务错误：任何只给排障人员看的信息都应通过日志输出。

## 与 TP5.1 的关键差异

!!! warning "迁移注意"

    - 不要用字符串比较错误文本：RiseGo 一律用 `errors.Is`/`errors.As`，按业务码或类型判定。
    - TP5.1 中把异常消息直接返回给客户端的做法在 RiseGo 生产环境不可用；原始文本只进日志。
    - 业务码不是 HTTP 状态码：`WithStatus` 只改变建议状态码，码本身必须稳定且不含动态内容。
    - `Meta` 会被默认编码器序列化进响应 `data`，不要把 SQL、路径、堆栈或敏感值写进去。
    - `DevErrorHandler` 仅用于开发；上线前必须移除，避免 cause 与模板路径泄漏。
    - 非 HTTP 场景不会自动获得 request_id；队列消费者和CLI任务要在入口生成并透传关联 ID。

## 常见错误与排查

| 现象 | 可能原因 | 处理 |
| --- | --- | --- |
| `errors.Is` 判定失败 | 用了裸 `errors.New` 或字符串比较 | 使用哨兵或 `errs.Wrap`/`errs.NewError` |
| `NewError` panic | 业务码含大写、空格或格式不合法 | 改成小写点分隔码 |
| 状态码没有变化 | `WithStatus` 传入越界值 | 使用 100..599 范围内的状态码 |
| 500 响应缺少细节 | 生产模式的预期行为 | 用 request_id 查结构化日志中的 cause |
| 日志中没有 request_id | 非 HTTP 场景或 logger 未正确传递 | 在任务入口生成关联 ID 并写入 logger |
| 响应里出现内部路径 | 误把定位信息写入 `Meta` 或装配了开发处理器 | 移除相关字段与 `DevErrorHandler` |
| 校验错误不是 422 | 返回的不是 `*validate.Errors` | 检查 Handler 是否把验证结果直接返回 |
| 499 响应有 body | 自定义错误处理器覆盖了客户端关闭语义 | 保留 `context.Canceled` 的空响应分支 |

## 相关章节

[第 10 章 视图](09-view.md) · [第 11 章 模板](10-template.md) · [第 13 章 验证](13-validation.md) · [第 18 章 附录](18-appendix.md)
