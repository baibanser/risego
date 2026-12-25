# Controller 与响应（应用开发）

适用版本：v2.1.1+（risego）

## 模块用途
控制器签名为 `func(ctx *risego.Context) error`（即 `risego.Handler`）。框架采用缓冲响应模型（D09）：正常返回 `ctx.JSON/Success/Created/View` 等写入缓冲，返回 `nil` 后统一提交；返回非 nil `error` 时丢弃缓冲内容并进入统一错误处理。

## 正确 API

```go
package demo

import (
	"io"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/errs"
)

type CreateUserInput struct {
	Name string `json:"name" validate:"required,min=3,max=32"`
}

func CreateUser(ctx *risego.Context) error {
	var in CreateUserInput
	if err := ctx.Bind(&in); err != nil {
		return err // *validate.Errors 由统一错误处理映射为 422
	}
	if in.Name == "root" {
		return errs.NewError("forbidden", "禁止使用保留用户名")
	}
	return ctx.Created("/api/users/1", map[string]any{"id": 1, "name": in.Name})
}

func DownloadFile(ctx *risego.Context) error {
	// 大文件流式写出：一旦开始 commit 不可回退为 JSON 错误。
	return ctx.Stream("text/plain; charset=utf-8", func(w io.Writer) error {
		_, err := w.Write([]byte("hello"))
		return err
	})
}
```

## 常见反例
- 既调用 `ctx.Response().Write(...)` 或直接向底层 writer 写数据，又返回 `ctx.JSON(...)`（响应重复/状态码错乱）。
- 把业务失败 `panic` 当成正常控制流；或在 `err != nil` 时返回 `nil` 吞掉错误。
- 向底层原始 writer（`ctx.Writer()`）直接写响应体——它只用于 `http.MaxBytesReader` 等适配包装参数。

## 参考
- https://pkg.go.dev/github.com/baibanser/risego/v2#Context
