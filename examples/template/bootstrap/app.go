// Package bootstrap 是示例应用的唯一装配点（显式装配，无全局容器）。
package bootstrap

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/cli"
	"github.com/baibanser/risego/v2/examples/template/app/controller"
	"github.com/baibanser/risego/v2/middleware"
	"github.com/baibanser/risego/v2/view"
)

// New 构造应用：启用模板系统（Globals + 自定义函数 + 布局/片段目录）。
// 可追加 risego.Option（例如开发环境 risego.WithErrorHandler(risego.DevErrorHandler{})）。
func New(opts ...risego.Option) *risego.App {
	base := []risego.Option{
		risego.WithAddr(envOr("RISEGO_APP_ADDR", envOr("APP_ADDR", ":8080"))),
		risego.WithViewConfig(view.Config{
			Directory: templateDir(),
			Globals: map[string]any{
				"site_name": "RiseGo 模板示例",
				"year":      2026,
			},
		}),
		// 自定义模板函数可在 Go 原生动作中调用
		risego.WithViewFuncs(map[string]any{"shout": func(s string) string { return strings.ToUpper(s) + "!" }}),
	}
	app := risego.New(append(base, opts...)...)
	app.UseInfrastructure(
		middleware.RequestID(),
		middleware.AccessLog(slog.Default()),
		middleware.Recover(),
		middleware.SecurityHeaders(),
	)
	home := controller.HomeController{}
	app.Routes(func(r *risego.Router) {
		r.Get("/", home.Index)
	})
	return app
}

// Execute 进入内置子命令（serve / view:check / view:list / route:list 等）。
func Execute() error {
	return cli.Execute(cli.Options{App: New()})
}

// templateDir 兼容从仓库根运行示例与在示例目录内运行；TEMPLATE_DIR 可显式覆盖。
func templateDir() string {
	if d := os.Getenv("TEMPLATE_DIR"); d != "" {
		return d
	}
	for _, d := range []string{"view", "examples/template/view", "../view"} {
		// 以示例模板文件为标记，避免从仓库根运行时误命中框架的 view/ 源码包目录。
		if _, err := os.Stat(filepath.Join(d, "index", "index.html")); err == nil {
			return d
		}
	}
	return "view"
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}
