# 项目结构与装配（应用开发）

适用版本：v2.0.0+（risego）

## 模块用途
在 RiseGo 应用内组织模块、路由与显式装配。`bootstrap/app.go` 是唯一装配点；无全局容器、无 `init()` 自动注册。默认数据库时间戳列为 `created_at`/`updated_at`/`deleted_at`（TP5.1 迁移项目才显式选 `create_time` 预设或 `--timestamps=tp51`）。

## 正确 API
在模块内显式注册路由并挂到应用；接口返回 `error` 表示失败，交由框架统一错误处理。

```go
package demo

import (
	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/errs"
)

func BuildApp() *risego.App {
	app := risego.New()
	app.Routes(func(r *risego.Router) {
		r.Get("/healthz", func(ctx *risego.Context) error {
			return ctx.JSON(map[string]string{"status": "ok"})
		})
		r.Get("/users/{id}", showUser)
	})
	return app
}

func showUser(ctx *risego.Context) error {
	id, err := ctx.ParamInt64E("id")
	if err != nil {
		return errs.Wrap(err, "invalid_argument", "非法的用户 ID")
	}
	return ctx.JSON(map[string]any{"id": id})
}
```

常用生成命令（在应用根目录执行）：
```bash
rise make:module blog
rise make:resource post --dir blog --field title:string:120 --auth=required
go run . route:list --json
```
说明：`make:resource` 默认 `--auth=required` 并生成 `routes.RequireAuth` 包装；`minimal` 模板未装配认证中间件，未显式传 `--auth` 时会在写入前拒绝（避免静默生成全 401 路由）——本地原型显式传 `--auth=none`（带 `//rise:auth=none` 标记，`rise doctor --security` 会告警），生产改用 `--template api` 或显式 `--auth=required` 并装配认证中间件。默认输出 Laravel 列名，TP5.1 表用 `--timestamps=tp51`。

## 常见反例
- 在 `init()` 里修改全局变量或用全局容器查找 DB；把配置/DB 藏进 `ctx` 任意键。
- 新建业务代码默认加 `--timestamps=tp51` 或开启 TP 列名兼容（仅旧 TP 库迁移场景使用）。
- 修改路由后不运行 `go run . route:list` 核对实际注册的方法与路径。

## 参考
- 本地文档定位：`rise docs --topic quickstart`、`rise docs --topic guides`
- 包文档：https://pkg.go.dev/github.com/baibanser/risego/v2
