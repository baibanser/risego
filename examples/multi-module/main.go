// examples/multi-module 演示两个业务模块（catalog、orders）与 app/common 的目录边界、
// 显式 bootstrap 装配以及 routes.RequireAuth 认证包装注入。
package main

import (
	"log/slog"
	"os"

	"github.com/baibanser/risego/v2/examples/multi-module/bootstrap"
)

func main() {
	app := bootstrap.New()
	if err := app.Run(); err != nil {
		slog.Error("multi-module 示例启动失败", "msg", err.Error())
		os.Exit(1)
	}
}
