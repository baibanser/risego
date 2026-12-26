package database

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"go.opentelemetry.io/otel/trace"
)

// queryObservation 统一管理一次查询/执行的 span、指标与慢日志，并保证只收尾一次。
// 查询路径在 Rows 迭代结束/Close 时收尾；Exec 路径在返回时收尾。
type queryObservation struct {
	span      trace.Span
	start     time.Time
	metrics   MetricsHook
	logger    *slog.Logger
	threshold time.Duration
	table     string
	sqlStr    string
	once      sync.Once
	finalErr  error
}

func startQueryObservation(ctx context.Context, op, table, sqlStr string,
	metrics MetricsHook, logger *slog.Logger, threshold time.Duration) (context.Context, *queryObservation) {
	ctx, span := startDBSpan(ctx, op, table, sqlStr)
	return ctx, &queryObservation{
		span: span, start: time.Now(), metrics: metrics, logger: logger,
		threshold: threshold, table: table, sqlStr: sqlStr,
	}
}

func (o *queryObservation) finish(err error) error {
	o.once.Do(func() {
		o.finalErr = wrapDB(err)
		observeDB(o.metrics, o.logger, o.threshold, o.table, o.sqlStr, time.Since(o.start))
		endDBSpan(o.span, o.finalErr)
	})
	return o.finalErr
}

// observedRows 将行集迭代阶段的错误与耗时纳入观测，并在 EOF/Close 时幂等收尾。
type observedRows struct {
	Rows
	obs       *queryObservation
	once      sync.Once
	finalErr  error
	methodErr error
}

func wrapObservedRows(r Rows, obs *queryObservation) Rows {
	if r == nil {
		_ = obs.finish(nil)
		return nil
	}
	return &observedRows{Rows: r, obs: obs}
}

func (r *observedRows) Next() bool {
	if r.Rows.Next() {
		return true
	}
	r.finish(true)
	return false
}

func (r *observedRows) Scan(dest ...any) error {
	err := r.Rows.Scan(dest...)
	if err != nil && r.methodErr == nil {
		r.methodErr = err
	}
	return err
}

func (r *observedRows) Values() ([]any, error) {
	vals, err := r.Rows.Values()
	if err != nil && r.methodErr == nil {
		r.methodErr = err
	}
	return vals, err
}

func (r *observedRows) Err() error {
	if r.finalErr != nil {
		return r.finalErr
	}
	if err := r.Rows.Err(); err != nil {
		return wrapDB(err)
	}
	if r.methodErr != nil {
		return wrapDB(r.methodErr)
	}
	return nil
}

func (r *observedRows) Close() {
	r.finish(false)
}

func (r *observedRows) finish(fromNext bool) {
	r.once.Do(func() {
		iterErr := r.Rows.Err()
		r.Rows.Close()
		if !fromNext && iterErr == nil {
			iterErr = r.Rows.Err()
		}
		recorded := iterErr
		if recorded == nil {
			recorded = r.methodErr
		}
		wrapped := r.obs.finish(recorded)
		if recorded != nil {
			r.finalErr = wrapped
		}
	})
}

// queryRowsWithObservation 在 ctx 上启动查询观测并返回包装后的 Rows。
func queryRowsWithObservation(ctx context.Context, q querier, timeout time.Duration, table, sqlStr string, args []any,
	metrics MetricsHook, logger *slog.Logger, threshold time.Duration) (Rows, error) {
	ctx, obs := startQueryObservation(ctx, "query", table, sqlStr, metrics, logger, threshold)
	r, err := queryWithTimeout(ctx, timeout, q, sqlStr, args...)
	if err != nil {
		return nil, obs.finish(err)
	}
	return wrapObservedRows(r, obs), nil
}

// execWithObservation 执行非查询语句并在返回时统一收尾观测。
func execWithObservation(ctx context.Context, q querier, timeout time.Duration, table, sqlStr string, args []any,
	metrics MetricsHook, logger *slog.Logger, threshold time.Duration) (Result, error) {
	ctx, obs := startQueryObservation(ctx, "exec", table, sqlStr, metrics, logger, threshold)
	tag, err := execWithTimeout(ctx, timeout, q, sqlStr, args...)
	if err != nil {
		return nil, obs.finish(err)
	}
	_ = obs.finish(nil)
	return tag, nil
}
