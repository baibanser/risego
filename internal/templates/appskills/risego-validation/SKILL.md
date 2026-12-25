# 验证（应用开发）

适用版本：v2.1.0+（risego）

## 模块用途
DTO 结构体优先使用 `validate` 标签 + `ctx.Bind`；需要 TP 风格规则字符串或动态场景时用 `validate.FromRulesE`（显式返回未知规则错误，优于旧 `validate.FromRules` panic 版本）。校验失败返回 `*validate.Errors`（框架映射为 HTTP 422）。

## 正确 API

```go
package demo

import (
	"context"
	"errors"

	"github.com/baibanser/risego/v2/validate"
)

type SignupRequest struct {
	Email string `json:"email" validate:"required,email"`
	Age   int    `json:"age" validate:"gte=18,lte=120"`
}

func Check(ctx context.Context, in SignupRequest, data map[string]any) error {
	if err := validate.Struct(in); err != nil {
		return err
	}
	rs, err := validate.FromRulesE(map[string]string{"nickname": "require|min:2"})
	if err != nil {
		return err // 未知规则名在此暴露，不静默忽略
	}
	rs = rs.Scene("edit").Only("nickname")
	if err := rs.ValidateMap(data); err != nil {
		var verrs *validate.Errors
		if errors.As(err, &verrs) {
			return verrs
		}
		return err
	}
	return nil
}
```

自定义规则可用 `validate.RuleFunc`（签名 `func(ctx context.Context, value any, param string, data map[string]any) error`）配合 `validate.New` 的选项注册。

## 常见反例
- 使用旧 `FromRules` 并假定拼错规则名会自动跳过（它会 panic）。
- 在 struct 标签 `validate:"..."` 里写 `required|min:3`（pipe 分隔仅属于 TP 规则字符串/`tp` 标签）。
- 捕获 `*validate.Errors` 后只返回 `err.Error()` 字符串而丢失字段级错误结构。

## 参考
- https://pkg.go.dev/github.com/baibanser/risego/v2/validate
