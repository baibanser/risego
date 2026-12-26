# 插件与扩展边界（应用开发）

适用版本：v2.0.0+（risego）

## 模块用途
RiseGo 插件是普通 Go module + 编译期链接 + 显式 `plugin.Register`（无 `init()` 全局注册表）。**`plugin` 包为实验性契约**（`api-surface.json` 中 `status: "experimental"`）：v2.x 内同样受 SemVer 兼容门禁冻结，`experimental` 仅表示其接口设计仍可能在下一 major 调整。大多数业务扩展优先写应用内模块（`app/<module>`）或普通中间件/仓储接口，不必做成 `plugin`。

## 正确 API

```go
package demo

import (
	"log/slog"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/plugin"
)

func RegisterPlugins(app *risego.App) error {
	hello := plugin.Func("hello", "v0.1.0", func(a *risego.App, deps plugin.Deps) error {
		deps.Logger.Info("plugin registered", "name", "hello")
		a.Routes(func(r *risego.Router) {
			r.Get("/hello-plugin", func(ctx *risego.Context) error {
				return ctx.JSON(map[string]string{"plugin": "hello"})
			})
		})
		return nil
	})
	return plugin.Register(app, plugin.Deps{Logger: slog.Default()}, hello)
}
```

## 常见反例
- 在插件里依赖框架 `internal/...` 包（外部 module 无法 import 且违反边界）。
- 用 `init()` 偷偷把插件塞进全局 map（破坏显式装配与可测试性）。
- 把核心生产稳定性完全押在实验性插件生命周期上而不做接口隔离。

## 参考
- https://pkg.go.dev/github.com/baibanser/risego/v2/plugin
