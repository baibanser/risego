// 插件装配示例（ADR-021/ADR-102）：插件注册、依赖声明与路由组合全部显式完成，
// 无全局注册表；插件 Register 内只做装配（中间件/钩子），不调用 app.Routes。
package main

import (
	"log/slog"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/plugin"
)

// helloPlugin 基础插件：注册响应头中间件并记录已注册顺序。
type helloPlugin struct {
	order *[]string
}

func (p helloPlugin) Name() string    { return "hello" }
func (p helloPlugin) Version() string { return "v0.1.0" }

func (p helloPlugin) Register(app *risego.App, deps plugin.Deps) error {
	*p.order = append(*p.order, p.Name())
	deps.Logger.Info("plugin registered", "name", p.Name())
	app.Use(func(next risego.Handler) risego.Handler {
		return func(c *risego.Context) error {
			c.Response().Header().Set("X-Plugin", "hello")
			return next(c)
		}
	})
	return nil
}

// auditPlugin 依赖 hello 的插件：声明 Dependent 后由 plugin.Register 拓扑排序保证先注册 hello。
type auditPlugin struct {
	order *[]string
}

func (p auditPlugin) Name() string           { return "audit" }
func (p auditPlugin) Version() string        { return "v0.2.0" }
func (p auditPlugin) Dependencies() []string { return []string{"hello"} }

func (p auditPlugin) Register(app *risego.App, _ plugin.Deps) error {
	*p.order = append(*p.order, p.Name())
	app.Use(func(next risego.Handler) risego.Handler {
		return func(c *risego.Context) error {
			c.Response().Header().Set("X-Plugin-Audit", "1")
			return next(c)
		}
	})
	return nil
}

// newApp 构造演示应用（供 main 与测试使用）。
func newApp() (*risego.App, error) {
	app, _, err := newAppWithOrder()
	return app, err
}

// newAppWithOrder 构造应用并返回插件实际注册顺序（验证依赖排序）。
func newAppWithOrder() (*risego.App, []string, error) {
	app := risego.New()
	order := make([]string, 0, 2)
	deps := plugin.Deps{Logger: slog.Default()}

	// 故意逆序声明：audit 依赖 hello，plugin.Register 会稳定拓扑排序为先 hello 后 audit。
	plugins := []plugin.Plugin{
		auditPlugin{order: &order},
		helloPlugin{order: &order},
	}
	if err := plugin.Register(app, deps, plugins...); err != nil {
		return nil, nil, err
	}

	// 路由由插件导出的参数化路由函数在应用唯一一次 app.Routes 中显式组合（ADR-102）。
	app.Routes(func(r *risego.Router) {
		registerHelloRoutes(r)
	})
	return app, order, nil
}

// registerHelloRoutes 插件路由扩展点：接收 *risego.Router，由 bootstrap 显式组合调用。
func registerHelloRoutes(r *risego.Router) {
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
