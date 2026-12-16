// Package audit 提供结构化审计日志中间件（v1.7.7 阶段2）：
// 记录 request_id/trace_id/主体/动作/资源/路由/状态/来源 IP/耗时等元数据，
// 不记录请求体、响应体或敏感字段；写入失败只记错误日志，不覆盖业务响应。
package audit

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/baibanser/risego"
	"github.com/baibanser/risego/auth"
	"github.com/baibanser/risego/errs"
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
	action   func(*risego.Context) string
	resource func(*risego.Context) string
	skip     func(*risego.Context) bool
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

// WithSkip 跳过指定请求（如静态资源/健康检查）。
func WithSkip(fn func(c *risego.Context) bool) Option {
	return func(o *config) { o.skip = fn }
}

// Middleware 构造审计中间件；sink 为 nil 时使用 SlogSink。
func Middleware(sink Sink, opts ...Option) risego.Middleware {
	var cfg config
	for _, f := range opts {
		f(&cfg)
	}
	if sink == nil {
		sink = SlogSink{}
	}
	return func(next risego.Handler) risego.Handler {
		return func(c *risego.Context) error {
			start := time.Now()
			err := next(c)
			if cfg.skip != nil && cfg.skip(c) {
				return err
			}
			req := c.Request()
			ev := Event{
				Time:       time.Now().UTC(),
				RequestID:  c.RequestID(),
				TraceID:    c.TraceID(),
				UserID:     userID(c.User()),
				Method:     req.Method,
				Path:       req.URL.Path,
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
			if werr := sink.Write(c.Context, ev); werr != nil {
				c.Logger().Error("audit write failed", "msg", werr.Error())
			}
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
