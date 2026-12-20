package middleware_test

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/middleware"
	goredis "github.com/redis/go-redis/v9"
)

// newRedisLimiterApp miniredis + RedisRateLimit 应用（复用 cache/redis 测试模式）。
func newRedisLimiterApp(t *testing.T, n int, window time.Duration) (*miniredis.Miniredis, *goredis.Client, *risego.App) {
	t.Helper()
	mr := miniredis.RunT(t)
	client := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	app := risego.New()
	app.Use(middleware.RedisRateLimit(client, n, window))
	app.Routes(func(r *risego.Router) {
		r.Get("/x", func(c *risego.Context) error { return c.NoContent() })
	})
	return mr, client, app
}

// TestRedisRateLimitBurst 突发上限：n 次通过，超限 429 + Retry-After。
func TestRedisRateLimitBurst(t *testing.T) {
	_, _, app := newRedisLimiterApp(t, 2, time.Minute)
	for i := 0; i < 2; i++ {
		if res := run(t, app, httptest.NewRequest("GET", "/x", nil)); res.StatusCode != 204 {
			t.Fatalf("前 %d 个请求应通过: %d", i+1, res.StatusCode)
		}
	}
	res := run(t, app, httptest.NewRequest("GET", "/x", nil))
	if res.StatusCode != 429 || res.Header.Get("Retry-After") == "" {
		t.Fatalf("应 429 + Retry-After: %d %v", res.StatusCode, res.Header)
	}
}

// TestRedisRateLimitWindowSlides 窗口滑出后恢复：清空窗口条目后重新放行。
// score 由 Go 侧 time.Now 产生，miniredis FastForward 不影响，故直接删键模拟。
func TestRedisRateLimitWindowSlides(t *testing.T) {
	_, client, app := newRedisLimiterApp(t, 1, time.Minute)
	if res := run(t, app, httptest.NewRequest("GET", "/x", nil)); res.StatusCode != 204 {
		t.Fatalf("首请求应通过: %d", res.StatusCode)
	}
	if res := run(t, app, httptest.NewRequest("GET", "/x", nil)); res.StatusCode != 429 {
		t.Fatalf("窗口内第二请求应 429: %d", res.StatusCode)
	}
	if err := client.Del(context.Background(), "rise:rl:192.0.2.1").Err(); err != nil {
		t.Fatalf("Del: %v", err)
	}
	if res := run(t, app, httptest.NewRequest("GET", "/x", nil)); res.StatusCode != 204 {
		t.Fatalf("窗口滑出后应恢复: %d", res.StatusCode)
	}
}

// TestRedisRateLimitKeyIsolation 不同 ClientIP 独立计数。
func TestRedisRateLimitKeyIsolation(t *testing.T) {
	_, _, app := newRedisLimiterApp(t, 1, time.Minute)
	if res := run(t, app, httptest.NewRequest("GET", "/x", nil)); res.StatusCode != 204 {
		t.Fatalf("首请求: %d", res.StatusCode)
	}
	req := httptest.NewRequest("GET", "/x", nil)
	req.RemoteAddr = "10.0.0.99:1234"
	if res := run(t, app, req); res.StatusCode != 204 {
		t.Fatalf("其他 IP 不应受影响: %d", res.StatusCode)
	}
}

// TestRedisRateLimitFailureNotSilent Redis 故障必须报错而非放行。
func TestRedisRateLimitFailureNotSilent(t *testing.T) {
	mr, _, app := newRedisLimiterApp(t, 10, time.Minute)
	mr.Close()
	if res := run(t, app, httptest.NewRequest("GET", "/x", nil)); res.StatusCode == 204 {
		t.Fatal("Redis 故障不得静默放行")
	}
}

// v1.7.4 P-04：Redis 限流状态为单 hash（O(1) 内存），不再随窗口请求数线性增长。
func TestRedisRateLimitSingleHashState(t *testing.T) {
	_, client, app := newRedisLimiterApp(t, 3, time.Minute)
	for i := 0; i < 3; i++ {
		if res := run(t, app, httptest.NewRequest("GET", "/x", nil)); res.StatusCode != 204 {
			t.Fatalf("前 3 次应通过: %d", res.StatusCode)
		}
	}
	typ, err := client.Type(context.Background(), "rise:rl:192.0.2.1").Result()
	if err != nil || typ != "hash" {
		t.Fatalf("限流键应为单 hash: type=%q err=%v", typ, err)
	}
	res := run(t, app, httptest.NewRequest("GET", "/x", nil))
	if res.StatusCode != 429 || res.Header.Get("Retry-After") == "" {
		t.Fatalf("超限应 429 且带 Retry-After: %d %v", res.StatusCode, res.Header)
	}
}
