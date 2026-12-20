// killworker 是 kill -9 崩溃恢复集成测试的辅助程序（-tags integration 下构建）：
// 构造 Worker 消费 "kill9" 任务；被测试进程 kill -9 模拟真实崩溃。
// v1.2.0：queue.Backend 重构后同步为 Backend 形态（ADR-008）。
package main

import (
	"context"
	"encoding/json"
	"os"
	"time"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/queue"
)

type killJob struct {
	db     *database.DB
	Sleep  time.Duration `json:"sleep"`
	Marker string        `json:"marker"`
}

func (j *killJob) Name() string { return "kill9" }

func (j *killJob) Handle(ctx context.Context) error {
	// 固定执行时长，保证测试窗口内可观察 running 状态
	select {
	case <-time.After(j.Sleep):
	case <-ctx.Done():
		return ctx.Err()
	}
	_, err := j.db.Raw(ctx, `INSERT INTO kill9_marker (marker) VALUES ($1)`, j.Marker)
	return err
}

func main() {
	dsn := os.Getenv("RISEGO_TEST_PG_DSN")
	if dsn == "" {
		os.Exit(2)
	}
	ctx := context.Background()
	pool, err := database.Open(ctx, database.Options{DSN: dsn})
	if err != nil {
		os.Exit(3)
	}
	defer pool.Close()
	db := database.New(pool)

	handlers := queue.HandlerRegistry{
		"kill9": func(payload []byte) (queue.Job, error) {
			j := &killJob{db: db}
			if err := json.Unmarshal(payload, j); err != nil {
				return nil, err
			}
			return j, nil
		},
	}
	lease := 2 * time.Second
	if l := os.Getenv("KILL9_LEASE"); l != "" {
		if d, err := time.ParseDuration(l); err == nil {
			lease = d
		}
	}
	worker := queue.NewWorker(
		queue.NewPostgresBackend(db),
		handlers,
		queue.WithPollInterval(100*time.Millisecond),
		queue.WithLease(lease),
	)
	_ = worker.Run(context.Background())
}
