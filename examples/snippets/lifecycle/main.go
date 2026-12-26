// Package lifecycle 是可编译的 README/Skills 示例：进程内停机预算与组件超时标准。
package lifecycle

import (
	"context"
	"time"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/queue"
	"github.com/baibanser/risego/v2/schedule"
)

// ShutdownConfig 返回进程内同用 Queue/Scheduler 时的显式预算。
func ShutdownConfig() risego.Option {
	return risego.WithShutdownConfig(risego.ShutdownConfig{
		TotalTimeout: 60 * time.Second,
		StageTimeout: map[risego.ShutdownStage]time.Duration{
			risego.StageScheduler: 15 * time.Second,
			risego.StageQueue:     30 * time.Second,
		},
	})
}

// InProcessScheduler 返回满足 StageScheduler=15s 的 Runner（10s < 15s）。
func InProcessScheduler() *schedule.Runner {
	return schedule.New().WithShutdownTimeout(10 * time.Second)
}

// InProcessWorker 返回满足 StageQueue=30s 的 Worker（20s < 30s）。
func InProcessWorker(backend queue.Backend, handlers queue.HandlerRegistry) *queue.Worker {
	return queue.NewWorker(backend, handlers, queue.WithShutdownTimeout(20*time.Second))
}

// AttachScheduler 将 Runner 的停机接入 App.OnShutdown(StageScheduler)：
// App.Shutdown 取消 scheduler ctx 后等待 Run 返回，并把其错误（含任务忽略取消时的
// timeout 错误）作为 hook 错误纳入 App shutdownErr 汇总（ADR-103）。
func AttachScheduler(app *risego.App, r *schedule.Runner) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- r.Run(ctx) }()
	app.OnShutdown(risego.StageScheduler, "scheduler", func(hctx context.Context) error {
		cancel()
		select {
		case err := <-done:
			return err
		case <-hctx.Done():
			return hctx.Err()
		}
	})
}
