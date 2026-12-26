# 定时任务与调度（应用开发）

适用版本：v2.0.0+（risego）

## 模块用途
`schedule.Runner` 支持 Cron 表达式（5 段）、固定间隔与每日定点任务，支持基于 `cache.LockStore` 的多实例互斥（生产多副本部署时必须开启锁或外部单实例保证，避免任务重复执行）。

## 正确 API

```go
package demo

import (
	"context"
	"time"

	"github.com/baibanser/risego/v2/schedule"
)

func StartScheduler(ctx context.Context) error {
	r := schedule.New().WithTickInterval(time.Second)
	if err := r.Cron("nightly-cleanup", "0 2 * * *", func(ctx context.Context) error {
		// 清理逻辑：应自行设置合理超时并响应 ctx.Done()
		return nil
	}); err != nil {
		return err
	}
	if err := r.EveryMinute("heartbeat", func(ctx context.Context) error {
		return nil
	}); err != nil {
		return err
	}
	return r.Run(ctx) // ctx 取消时进入优雅停机排空
}
```

生产独立进程推荐用 CLI `schedule:run`（支持 `--once` 单次触发，便于 cron/k8s CronJob 调度）而非在每个 Web 实例内同时跑调度循环。

## 停机与错误汇总
- `Runner.Run` 在 `WithShutdownTimeout` 宽限期满后取消任务 ctx 并做同长度硬等待，任务仍不退出会返回 `timeout` 错误（未退出 goroutine 仍在后台运行，业务应确保任务响应 ctx）。
- 进程内挂 `App.OnShutdown(StageScheduler)` 时，hook 应取消 Run 的 ctx 并返回 `runner.Run(ctx)` 的 error，使其纳入 App shutdown 错误汇总；`WithShutdownTimeout` 必须严格小于 App `StageScheduler` 预算。
- `Runner.RunOnce(ctx)` 的任务 ctx 继承调用方取消，适合 `--once`/脚本限时巡检。

## 常见反例
- 多实例 Web 内嵌调度却不开互斥锁（导致任务被并发执行 N 次）。
- 把秒级 6 段 Cron 当 5 段 Cron 传入（使用标准 5 段 `分 时 日 月 周`）。
- 停机时不取消 ctx 而强杀进程（应依赖 `Run(ctx)` 的优雅停机）。

## 参考
- https://pkg.go.dev/github.com/baibanser/risego/v2/schedule
