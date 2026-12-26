// 插件装配示例（ADR-021）：全流程在 main 内显式完成，无全局注册表。
// 编译门禁由根模块 go build ./... 覆盖（examples/ 参与）。
package main

import (
	"log/slog"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/plugin"
)

func newApp() (*risego.App, error) {
	app := risego.New()
	deps := plugin.Deps{Logger: slog.Default()}

	hello := plugin.Func("hello", "v0.1.0", func(app *risego.App, deps plugin.Deps) error {
		deps.Logger.Info("plugin registered", "name", "hello")
		app.Use(func(next risego.Handler) risego.Handler {
			return func(c *risego.Context) error {
				c.Response().Header().Set("X-Plugin", "hello")
				return next(c)
			}
		})
		return nil
	})

	if err := plugin.Register(app, deps, hello); err != nil {
		return nil, err
	}

	// 路由由插件导出的参数化路由函数暴露，在应用唯一一次 app.Routes 中组合调用（ADR-102）。
	app.Routes(func(r *risego.Router) {
		helloRoutes(r)
	})
	return app, nil
}

// helloRoutes 插件路由扩展点：接收 *risego.Router，由 bootstrap 显式组合调用。
func helloRoutes(r *risego.Router) {
	r.Get("/plugin/hello", func(c *risego.Context) error {
		return c.JSON(map[string]string{"plugin": "hello"})
	})
}

func main() {
	app, err := newApp()
	if err != nil {
		panic(err)
	}
	if err := app.Run(); err != nil {
		panic(err)
	}
}
