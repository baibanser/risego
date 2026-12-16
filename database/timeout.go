package database

import (
	"context"
	"sync"
	"time"
)

// withTimeoutCtx 为显式查询超时派生 ctx；timeout<=0 或父 ctx 已有更短 deadline 时不额外派生。
func withTimeoutCtx(ctx context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	if timeout <= 0 {
		return ctx, func() {}
	}
	if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) <= timeout {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, timeout)
}

// timeoutRows 在 Close 时释放查询派生 ctx，避免超时计时器泄漏。
type timeoutRows struct {
	Rows
	cancel func()
	once   sync.Once
}

func (r *timeoutRows) Close() {
	r.Rows.Close()
	r.once.Do(r.cancel)
}

func queryWithTimeout(ctx context.Context, timeout time.Duration, q querier, sql string, args ...any) (Rows, error) {
	qctx, cancel := withTimeoutCtx(ctx, timeout)
	r, err := q.Query(qctx, sql, args...)
	if err != nil {
		cancel()
		return nil, err
	}
	if r == nil || timeout <= 0 {
		cancel()
		return r, nil
	}
	return &timeoutRows{Rows: r, cancel: cancel}, nil
}

func execWithTimeout(ctx context.Context, timeout time.Duration, q querier, sql string, args ...any) (Result, error) {
	qctx, cancel := withTimeoutCtx(ctx, timeout)
	r, err := q.Exec(qctx, sql, args...)
	cancel()
	return r, err
}
