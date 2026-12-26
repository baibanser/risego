package database

import (
	"context"
	"errors"
	"testing"
	"time"
)

const testDSN = "postgres://user:pass@localhost:5432/db?sslmode=disable"

func TestBuildPoolConfigDefaultsAndOverrides(t *testing.T) {
	cfg, err := buildPoolConfig(testDSN, Options{})
	if err != nil {
		t.Fatalf("buildPoolConfig: %v", err)
	}
	if cfg.MaxConns != 20 || cfg.MinConns != 2 || cfg.MaxConnLifetime != 30*time.Minute {
		t.Fatalf("默认池参数=%d/%d/%v，期望 20/2/30m", cfg.MaxConns, cfg.MinConns, cfg.MaxConnLifetime)
	}

	cfg, err = buildPoolConfig(testDSN, Options{MaxConns: 8, MinConns: 3, ConnMaxLifetime: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MaxConns != 8 || cfg.MinConns != 3 || cfg.MaxConnLifetime != time.Minute {
		t.Fatalf("显式覆盖失败: %d/%d/%v", cfg.MaxConns, cfg.MinConns, cfg.MaxConnLifetime)
	}

	// 显式 MaxConns 小于默认 MinConns 时，默认下限收敛到 MaxConns。
	cfg, err = buildPoolConfig(testDSN, Options{MaxConns: 1})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MaxConns != 1 || cfg.MinConns != 1 {
		t.Fatalf("MinConns 默认收敛失败: max=%d min=%d", cfg.MaxConns, cfg.MinConns)
	}

	// 显式 MinConns > MaxConns 是配置错误。
	if _, err := buildPoolConfig(testDSN, Options{MaxConns: 2, MinConns: 3}); err == nil {
		t.Fatal("显式 MinConns>MaxConns 应报错")
	}
	if _, err := buildPoolConfig("", Options{}); err == nil {
		t.Fatal("空 DSN 应报错")
	}

	// DSN 显式连接池参数在 Options 零值时应被尊重（URL 与 keyword/value 两种形式）。
	dsnWithPool := "postgres://user:pass@localhost:5432/db?sslmode=disable&pool_max_conns=7&pool_min_conns=3&pool_max_conn_lifetime=2m"
	cfg, err = buildPoolConfig(dsnWithPool, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MaxConns != 7 || cfg.MinConns != 3 || cfg.MaxConnLifetime != 2*time.Minute {
		t.Fatalf("DSN 池参数被覆盖: %d/%d/%v", cfg.MaxConns, cfg.MinConns, cfg.MaxConnLifetime)
	}
	// 显式 Options 仍覆盖 DSN。
	cfg, err = buildPoolConfig(dsnWithPool, Options{MaxConns: 9, MinConns: 4, ConnMaxLifetime: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MaxConns != 9 || cfg.MinConns != 4 || cfg.MaxConnLifetime != time.Minute {
		t.Fatalf("Options 覆盖 DSN 失败: %d/%d/%v", cfg.MaxConns, cfg.MinConns, cfg.MaxConnLifetime)
	}
	// DSN 仅设置 max：未设置的 min/lifetime 继续使用框架默认（min 收敛到 max）。
	cfg, err = buildPoolConfig("postgres://user:pass@localhost:5432/db?sslmode=disable&pool_max_conns=1", Options{})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MaxConns != 1 || cfg.MinConns != 1 || cfg.MaxConnLifetime != 30*time.Minute {
		t.Fatalf("DSN 部分池参数回退默认失败: %d/%d/%v", cfg.MaxConns, cfg.MinConns, cfg.MaxConnLifetime)
	}
	// keyword/value 形式。
	cfg, err = buildPoolConfig("host=localhost user=u password=p dbname=d sslmode=disable pool_max_conns=5 pool_max_conn_lifetime=1m", Options{})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MaxConns != 5 || cfg.MaxConnLifetime != time.Minute {
		t.Fatalf("keyword/value DSN 池参数被覆盖: %d/%v", cfg.MaxConns, cfg.MaxConnLifetime)
	}
}

func TestRetryWithBackoff(t *testing.T) {
	ctx := context.Background()
	calls := 0
	err := retryWithBackoff(ctx, 2, time.Millisecond, func() error {
		calls++
		if calls < 3 {
			return errors.New("not ready")
		}
		return nil
	})
	if err != nil || calls != 3 {
		t.Fatalf("重试应成功于第 3 次: calls=%d err=%v", calls, err)
	}

	// 超过重试次数返回最后一次错误。
	calls = 0
	want := errors.New("still down")
	err = retryWithBackoff(ctx, 1, time.Millisecond, func() error {
		calls++
		return want
	})
	if !errors.Is(err, want) || calls != 2 {
		t.Fatalf("重试次数/错误不符: calls=%d err=%v", calls, err)
	}

	// 等待期间 ctx 取消应立即返回 ctx 错误。
	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	calls = 0
	err = retryWithBackoff(cctx, 5, time.Hour, func() error {
		calls++
		return errors.New("down")
	})
	if !errors.Is(err, context.Canceled) || calls != 1 {
		t.Fatalf("ctx 取消应停止重试: calls=%d err=%v", calls, err)
	}
}

type timeoutFakeQ struct{}

func (timeoutFakeQ) Exec(ctx context.Context, sql string, args ...any) (Result, error) {
	// 显式短超时场景：直接等待派生 ctx 到期，避免 5ms 定时器与 30ms 成功分支
	// 在调度延迟下同时就绪导致 select 随机选择成功分支（测试确定性）。
	if dl, ok := ctx.Deadline(); ok && time.Until(dl) <= 30*time.Millisecond {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(30 * time.Millisecond):
		return commandTagResult{affected: 1}, nil
	}
}

func (timeoutFakeQ) Query(ctx context.Context, sql string, args ...any) (Rows, error) {
	if dl, ok := ctx.Deadline(); ok && time.Until(dl) <= 30*time.Millisecond {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(30 * time.Millisecond):
		return nil, nil
	}
}

func TestWithQueryTimeoutExplicitOnly(t *testing.T) {
	// 默认不强制超时：30ms 操作在无显式 timeout 时应成功。
	if _, err := queryWithTimeout(context.Background(), 0, timeoutFakeQ{}, "SELECT 1"); err != nil {
		t.Fatalf("默认不应强制查询超时: %v", err)
	}
	// 显式设置短超时：同一操作应因派生 ctx 到期返回 DeadlineExceeded。
	start := time.Now()
	_, err := execWithTimeout(context.Background(), 5*time.Millisecond, timeoutFakeQ{}, "UPDATE t SET x=1")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("显式查询超时应返回 DeadlineExceeded，实际: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Fatalf("查询超时耗时过长: %v", elapsed)
	}
	// WithQueryTimeout 仅设置字段，不改变默认语义。
	db := &DB{}
	WithQueryTimeout(5 * time.Millisecond)(db)
	if db.queryTimeout != 5*time.Millisecond {
		t.Fatalf("WithQueryTimeout 未生效: %v", db.queryTimeout)
	}
}
