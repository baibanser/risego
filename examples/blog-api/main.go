// examples/blog-api 官方完整示例：展示 route → controller → bind/validate →
// service → orm → 响应/错误包络端到端，外加 RBAC（ADR-013）、Migration、
// Seed 与 Queue 异步任务（post.summarize）全流程。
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
