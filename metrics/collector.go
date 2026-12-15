package metrics

import (
	"context"
	"log/slog"
	"time"
)

// CollectorConfig 周期采集器配置（v1.7.5，ADR-030）。
type CollectorConfig struct {
	// Interval 采集周期（默认 15s）。
	Interval time.Duration
	// DBStats 返回连接池 used/idle/max（可直接传 (*database.DB).PoolStats）。
	DBStats func() (used, idle, max int)
	// QueueLag 队列名 → Backend.Lag 查询函数（按队列名写入 queue_lag 指标）。
	QueueLag map[string]func(ctx context.Context) (float64, error)
	// Logger 采集失败日志（可选）。
	Logger *slog.Logger
}

// Collector 可选周期采集器：显式启动/随 ctx 停止，不使用全局 goroutine/状态。
type Collector struct {
	m   *Metrics
	cfg CollectorConfig
}

// NewCollector 构造周期采集器。
func NewCollector(m *Metrics, cfg CollectorConfig) *Collector {
	if cfg.Interval <= 0 {
		cfg.Interval = 15 * time.Second
	}
	return &Collector{m: m, cfg: cfg}
}

// Run 阻塞运行周期采集直至 ctx 取消（由调用方在 bootstrap/测试中显式启动）。
func (c *Collector) Run(ctx context.Context) {
	ticker := time.NewTicker(c.cfg.Interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			c.CollectOnce(ctx)
		}
	}
}

// CollectOnce 执行一次采集（测试/自定义调度复用）。
func (c *Collector) CollectOnce(ctx context.Context) {
	if c == nil || c.m == nil {
		return
	}
	if c.cfg.DBStats != nil {
		used, idle, max := c.cfg.DBStats()
		if used < 0 {
			used = 0
		}
		if idle < 0 {
			idle = 0
		}
		if max < 0 {
			max = 0
		}
		c.m.SetDBPoolConns(uint32(idle), uint32(used), uint32(max))
	}
	for name, fn := range c.cfg.QueueLag {
		if fn == nil {
			continue
		}
		lag, err := fn(ctx)
		if err != nil {
			if c.cfg.Logger != nil {
				c.cfg.Logger.Warn("metrics collector queue lag failed", "queue", name, "error", err.Error())
			}
			continue
		}
		c.m.SetQueueLag(name, lag)
	}
}
