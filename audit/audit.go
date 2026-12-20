// Package audit 提供结构化审计日志中间件（v1.7.7 阶段2）：
// 记录 request_id/trace_id/主体/动作/资源/路由/状态/来源 IP/耗时等元数据，
// 不记录请求体、响应体或敏感字段；写入失败只记错误日志，不覆盖业务响应。
package audit

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/auth"
	"github.com/baibanser/risego/v2/errs"
)

// Event 单条审计事件（结构化字段，不含请求/响应正文）。
type Event struct {
	Time       time.Time      `json:"time"`
	RequestID  string         `json:"request_id,omitempty"`
	TraceID    string         `json:"trace_id,omitempty"`
	UserID     string         `json:"user_id,omitempty"`
	Action     string         `json:"action,omitempty"`
	Resource   string         `json:"resource,omitempty"`
	Method     string         `json:"method,omitempty"`
	Path       string         `json:"path,omitempty"`
	Route      string         `json:"route,omitempty"`
	Status     int            `json:"status"`
	DurationMS int64          `json:"duration_ms"`
	IP         string         `json:"ip,omitempty"`
	ErrorCode  string         `json:"error_code,omitempty"`
	Metadata   map[string]any `json:"metadata,omitempty"`
}

// Sink 审计事件写入端（slog/数据库/消息队列等由调用方实现）。
type Sink interface {
	Write(ctx context.Context, e Event) error
}

// SlogSink 基于 slog 的标准输出实现。
type SlogSink struct {
	Logger *slog.Logger
}

// Write 输出结构化审计日志（只输出白名单字段，不含请求体）。
func (s SlogSink) Write(ctx context.Context, e Event) error {
	l := s.Logger
	if l == nil {
		l = slog.Default()
	}
	if ctx == nil {
		ctx = context.Background()
	}
	l.LogAttrs(ctx, slog.LevelInfo, "audit",
		slog.Time("time", e.Time),
		slog.String("request_id", e.RequestID),
		slog.String("trace_id", e.TraceID),
		slog.String("user_id", e.UserID),
		slog.String("action", e.Action),
		slog.String("resource", e.Resource),
		slog.String("method", e.Method),
		slog.String("path", e.Path),
		slog.String("route", e.Route),
		slog.Int("status", e.Status),
		slog.Int64("duration_ms", e.DurationMS),
		slog.String("ip", e.IP),
		slog.String("error_code", e.ErrorCode),
	)
	return nil
}

type config struct {
	action      func(*risego.Context) string
	resource    func(*risego.Context) string
	path        func(*risego.Context) string
	skip        func(*risego.Context) bool
	asyncBuffer int
	observer    func(result string)
	app         *risego.App
}

// Option 审计中间件配置项。
type Option func(*config)

// WithAction 自定义动作提取（如 "user.create"）；默认取路由模板。
func WithAction(fn func(c *risego.Context) string) Option {
	return func(o *config) { o.action = fn }
}

// WithResource 自定义资源提取（如 "user:42"）。
func WithResource(fn func(c *risego.Context) string) Option {
	return func(o *config) { o.resource = fn }
}

// WithPath 自定义审计路径提取（默认原始 URL.Path）；用于剥离路径参数/敏感段以脱敏。
func WithPath(fn func(c *risego.Context) string) Option {
	return func(o *config) { o.path = fn }
}

// WithSkip 跳过指定请求（如静态资源/健康检查）。
func WithSkip(fn func(c *risego.Context) bool) Option {
	return func(o *config) { o.skip = fn }
}

// WithAsyncBuffer 启用有界异步审计队列（容量 n>0）：worker 串行写 sink，队列满丢弃
// 并记日志，不阻塞业务；默认 0 保持同步写。异步 worker 在首次请求时绑定当前 App 的
// Shutdown StageFlush 自动排空；sink panic 被隔离为 error，不终止进程。
func WithAsyncBuffer(n int) Option {
	return func(o *config) {
		if n > 0 {
			o.asyncBuffer = n
		}
	}
}

// WithApp 在构造期将异步审计队列的排空显式绑定到指定 App 的 Shutdown StageFlush：
// 避免首个请求才惰性绑定（Shutdown 早于首请求会漏排空、同实例复用到多 App 会误绑）。
// 未提供时保留既有首请求惰性绑定行为（单 App 兼容）；每个异步队列实例只应绑定一个 App。
func WithApp(app *risego.App) Option {
	return func(o *config) { o.app = app }
}

// WithObserver 注册写入结果回调（ok / error / dropped），供业务接入指标。
func WithObserver(fn func(result string)) Option {
	return func(o *config) { o.observer = fn }
}

func writeAudit(sink Sink, ctx context.Context, logger *slog.Logger, ev Event, observer func(string), dropped bool) {
	if dropped {
		if logger != nil {
			logger.Error("audit queue full, event dropped")
		}
		notifyObserver(observer, "dropped")
		return
	}
	if err := safeSinkWrite(sink, ctx, ev); err != nil {
		if logger != nil {
			logger.Error("audit write failed", "msg", err.Error())
		}
		notifyObserver(observer, "error")
		return
	}
	notifyObserver(observer, "ok")
}

// safeSinkWrite 隔离自定义 Sink panic，转换为写入错误交由 observer/日志处理。
func safeSinkWrite(sink Sink, ctx context.Context, ev Event) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = errs.NewError("internal_error", fmt.Sprintf("audit: sink panic: %v", r))
		}
	}()
	return sink.Write(ctx, ev)
}

func notifyObserver(fn func(string), result string) {
	if fn == nil {
		return
	}
	defer func() { _ = recover() }()
	fn(result)
}

// dispatcher 异步审计调度器：有界队列、单 worker 串行写 sink、可关闭排空。
type dispatcher struct {
	sink       Sink
	observer   func(string)
	queue      chan Event
	workerDone chan struct{}

	mu        sync.RWMutex
	closed    bool
	closeOnce sync.Once
}

func newDispatcher(sink Sink, size int, observer func(string)) *dispatcher {
	d := &dispatcher{
		sink:       sink,
		observer:   observer,
		queue:      make(chan Event, size),
		workerDone: make(chan struct{}),
	}
	go d.worker()
	return d
}

func (d *dispatcher) worker() {
	defer close(d.workerDone)
	for ev := range d.queue {
		writeAudit(d.sink, context.Background(), slog.Default(), ev, d.observer, false)
	}
}

func (d *dispatcher) enqueue(ctx context.Context, logger *slog.Logger, ev Event) {
	d.mu.RLock()
	if d.closed {
		d.mu.RUnlock()
		if logger != nil {
			logger.Error("audit dispatcher closed, event dropped")
		}
		notifyObserver(d.observer, "dropped")
		return
	}
	select {
	case d.queue <- ev:
		d.mu.RUnlock()
	default:
		d.mu.RUnlock()
		writeAudit(d.sink, ctx, logger, ev, d.observer, true)
	}
}

// close 停止接收新事件并排空队列；ctx 超时返回错误（worker 仍会完成剩余事件写入）。
func (d *dispatcher) close(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	d.closeOnce.Do(func() {
		d.mu.Lock()
		d.closed = true
		close(d.queue)
		d.mu.Unlock()
	})
	select {
	case <-d.workerDone:
		return nil
	case <-ctx.Done():
		return errs.Wrap(ctx.Err(), "timeout", "audit: 等待异步审计队列排空超时")
	}
}

// Middleware 构造审计中间件；sink 为 nil 时使用 SlogSink。
// 使用 WithAsyncBuffer 时：推荐配合 WithApp 在构造期绑定 App Shutdown；未指定 WithApp 时
// 仍兼容首个非跳过请求惰性绑定到当前 App 的 Shutdown StageFlush（仅单 App 场景）；
// observer 可能被请求 goroutine 与后台 worker 并发调用，实现须并发安全。
func Middleware(sink Sink, opts ...Option) risego.Middleware {
	var cfg config
	for _, f := range opts {
		f(&cfg)
	}
	if sink == nil {
		sink = SlogSink{}
	}
	var d *dispatcher
	if cfg.asyncBuffer > 0 {
		d = newDispatcher(sink, cfg.asyncBuffer, cfg.observer)
	}
	explicitApp := cfg.app
	if d != nil && explicitApp != nil {
		explicitApp.OnShutdown(risego.StageFlush, "audit.async", d.close)
	}
	var regMu sync.Mutex
	var registeredApp *risego.App
	ensureRegistered := func(c *risego.Context) {
		if d == nil || explicitApp != nil {
			return
		}
		app := c.App()
		if app == nil {
			return
		}
		regMu.Lock()
		defer regMu.Unlock()
		if registeredApp == app {
			return
		}
		registeredApp = app
		app.OnShutdown(risego.StageFlush, "audit.async", d.close)
	}
	return func(next risego.Handler) risego.Handler {
		return func(c *risego.Context) error {
			start := time.Now()
			err := next(c)
			if cfg.skip != nil && cfg.skip(c) {
				return err
			}
			req := c.Request()
			path := req.URL.Path
			if cfg.path != nil {
				path = cfg.path(c)
			}
			ev := Event{
				Time:       time.Now().UTC(),
				RequestID:  c.RequestID(),
				TraceID:    c.TraceID(),
				UserID:     userID(c.User()),
				Method:     req.Method,
				Path:       path,
				Route:      c.RoutePattern(),
				Status:     c.Response().Status(),
				DurationMS: time.Since(start).Milliseconds(),
				IP:         c.ClientIP(),
			}
			if cfg.action != nil {
				ev.Action = cfg.action(c)
			} else {
				ev.Action = c.RoutePattern()
			}
			if cfg.resource != nil {
				ev.Resource = cfg.resource(c)
			}
			if err != nil {
				var ee *errs.Error
				if errors.As(err, &ee) {
					ev.ErrorCode = ee.Code
				} else {
					ev.ErrorCode = "internal_error"
				}
			}
			if d != nil {
				ensureRegistered(c)
				d.enqueue(c.Context, c.Logger(), ev)
				return err
			}
			writeAudit(sink, c.Context, c.Logger(), ev, cfg.observer, false)
			return err
		}
	}
}

func userID(u any) string {
	switch p := u.(type) {
	case *auth.Principal:
		if p == nil {
			return ""
		}
		if p.ID != 0 {
			return fmt.Sprint(p.ID)
		}
		return p.Username
	case interface{ GetID() int64 }:
		return fmt.Sprint(p.GetID())
	default:
		return ""
	}
}
