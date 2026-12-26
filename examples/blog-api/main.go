// examples/blog-api 官方完整示例：展示 route → controller → bind/validate →
// service → orm → 响应/错误包络端到端，外加 RBAC、Migration、Seed、
// Transactional Outbox 异步任务与 Web MVC 页面。
package main

import (
	"log/slog"
	"os"

	"github.com/baibanser/risego/v2/examples/blog-api/bootstrap"
)

func main() {
	if err := bootstrap.Execute(); err != nil {
		slog.Error("startup failed", "msg", err.Error())
		os.Exit(1)
	}
}
