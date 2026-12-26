# 部署与优雅停机（应用开发）

适用版本：v2.0.0+（risego）

## 模块用途
应用二进制内置 `serve`、`migrate`、`config:check`、`queue:work`、`schedule:run` 等子命令（由 Starter `bootstrap` 注册）；`config:check` 默认扫描 `config/*.yaml` 实际存在文件并执行模板注册的类型化配置校验（支持 `--json`），应用启动最早阶段自动加载 `.env`（OS 环境变量优先）。生产部署先执行配置检查与迁移，再启动服务；停机预算满足：组件自身 `WithShutdownTimeout` < App 阶段超时（默认 `StageScheduler=15s`、`StageQueue=30s`）< 进程总停机超时（默认 30s），遵循**严格小于**原则。

## 正确 API

```go
package demo

import (
	"context"
	"errors"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/errs"
)

// CheckAppError 展示 errs 错误码判断而非字符串比较。
func CheckAppError(err error) bool {
	var e *errs.Error
	return errors.Is(err, errs.ErrInvalid) || (errors.As(err, &e) && e.Code == "invalid_argument")
}

func RunApp(ctx context.Context, app *risego.App) error {
	app.OnShutdown(risego.StageAfterRequests, "close-custom-clients", func(ctx context.Context) error {
		// 释放自有客户端/连接：必须响应 ctx 超时，不能无限阻塞。
		return nil
	})
	// 生产推荐 RunContext(ctx) 或 Run()（Starter bootstrap 已接信号上下文与优雅停机配置）。
	return app.RunContext(ctx)
}
```

部署命令序列：
```bash
rise doctor --config --security
go run . config:check
go run . migrate up
go run . serve
```

## 常见反例
- 组件 `WithShutdownTimeout` 大于或等于 App 外层停机阶段预算（外层超时先触发取消，组件来不及完成清理）；即组件超时必须**严格小于**外层阶段预算。
- 队列消费者/Web 同进程混部时用 `worker.Stop`/`scheduler.Stop` 强杀（这两个方法已废弃；用 ctx 取消与框架停机阶段 `StageScheduler`/`StageQueue`）。
- 未跑 `config:check`/`migrate` 就直接滚动重启新版本。

## 参考
- https://pkg.go.dev/github.com/baibanser/risego/v2#App.OnShutdown
