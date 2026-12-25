# 请求绑定与输入（应用开发）

适用版本：v2.1.1+（risego）

## 模块用途
新代码输入入口：写请求体用 DTO + `ctx.Bind`（JSON/form 绑定并执行 `validate` 标签校验，白名单外字段不进入 DTO）；URL 查询参数用 `ctx.Query`/`ctx.QueryInt`；路径参数用 `ctx.Param`/`ctx.ParamInt64E`/`ctx.ParamUUID`。

## 正确 API

```go
package demo

import (
	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/errs"
)

type UpdatePostInput struct {
	Title string `json:"title" validate:"required,max=120"`
	Tag   string `form:"tag"`
}

func UpdatePost(ctx *risego.Context) error {
	id, err := ctx.ParamInt64E("id")
	if err != nil {
		return errs.Wrap(err, "invalid_argument", "id 必须为正整数")
	}
	page := ctx.QueryInt("page", 1) // 非数字或缺失时回退默认值 1
	var in UpdatePostInput
	if err := ctx.Bind(&in); err != nil {
		return err
	}
	return ctx.JSON(map[string]any{"id": id, "page": page, "title": in.Title, "tag": in.Tag})
}
```

TP5.1 对照：TP 的 `$this->request->param('name')` 在 RiseGo 新代码里按来源拆分——JSON body 用 `Bind`、query 用 `Query`、路由参数用 `Param`。旧的 `ctx.Input` 返回 `any` 系列仅旧 TP 迁移兼容（`仅用于旧 TP 迁移`），新代码不要使用。

## 常见反例
- 把 query 参数塞进 JSON struct 标签却期望 `Bind` 从 query 取值（`json` 标签对应请求体，`form` 标签对应表单/query 解析见包文档，按来源显式读取最稳）。
- 忽略 `ParamInt64E`/`Bind` 的 error 继续执行。
- 在 `validate` 标签里用竖线分隔规则（Go 标签用逗号：`validate:"required,min=3"`；竖线规则属于 `tp` 标签或 `validate.FromRulesE`）。

## 参考
- https://pkg.go.dev/github.com/baibanser/risego/v2#Context.Bind
