# 队列（应用开发）

适用版本：v2.1.1+（risego）

## 模块用途
默认 PostgreSQL 队列（PG `SKIP LOCKED`）。投递路径（R5）：关键持久业务事件 MUST 在业务写同一 `database.Tx` 内用 `queue.DispatchTx`（Transactional Outbox，随事务提交才入队）；普通提交后尽力任务用 `queue.DispatchDB`。Worker 实现 `queue.Job` 接口（`Name() string` + `Handle(ctx) error`），优雅停机由 ctx 取消驱动。

## 正确 API

```go
package demo

import (
	"context"
	"encoding/json"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/queue"
)

type SendEmail struct {
	UserID int64 `json:"user_id"`
}

func (j *SendEmail) Name() string { return "send_email" }

func (j *SendEmail) Handle(ctx context.Context) error {
	// 从 ctx/依赖读取所需客户端执行发送；避免不可取消的阻塞。
	return nil
}

func EnqueueOrderEvent(ctx context.Context, db *database.DB, job *SendEmail) error {
	return db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		// 1. 同事务业务写入：_, err := tx.Table("orders").Insert(ctx, ...)
		// 2. 同事务可靠投递：
		return queue.DispatchTx(ctx, tx, job, queue.Unique("send_email:user:100"))
	})
}

// Worker 端注册与消费（HandlerRegistry 按 Job Name 反序列化构造实例）。
func BuildRegistry() queue.HandlerRegistry {
	return queue.HandlerRegistry{
		"send_email": func(payload []byte) (queue.Job, error) {
			var j SendEmail
			if err := json.Unmarshal(payload, &j); err != nil {
				return nil, err
			}
			return &j, nil
		},
	}
}
```

Worker 进程用 `queue.NewWorker(backend, registry)` 后调用 `Run(ctx)`（CLI `queue:work` 已内置信号处理）；禁止自定义手动调用已废弃的 `Backend.Complete`/`Fail` 绕过 Worker 租约管理。

## 常见反例
- 先 `DispatchDB` 再提交业务事务（队列已消费但 DB 回滚产生脏任务）；关键业务事件应改用 `DispatchTx`。
- `Handle` 内无限制重试死循环或吞掉错误返回 `nil`（失败重试与最大次数由框架/Worker 选项管理）。
- 依赖全局变量传递任务参数（任务应经 JSON payload 序列化）。

## 参考
- 契约细则：运行 `rise docs` 定位模块缓存文档目录后查阅 `docs/queue-contract.md`
- https://pkg.go.dev/github.com/baibanser/risego/v2/queue
