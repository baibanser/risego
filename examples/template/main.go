// examples/template 官方模板系统示例：展示布局继承、include、变量/条件/循环、
// 过滤器、Globals 与自定义模板函数的最小可运行应用。
package main

import (
	"log/slog"
	"os"

	"github.com/baibanser/risego/v2/examples/template/bootstrap"
)

func main() {
	if err := bootstrap.Execute(); err != nil {
		slog.Error("startup failed", "msg", err.Error())
		os.Exit(1)
	}
}
