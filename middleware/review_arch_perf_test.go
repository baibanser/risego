package middleware_test

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/middleware"
)

// RateLimit 拒绝时 Retry-After 按令牌缺口计算（与 RedisRateLimit 同一口径，ADR-102）。
func TestReviewRateLimitRetryAfterMatchesTokenDeficit(t *testing.T) {
	app := risego.New()
	app.Use(middleware.RateLimit(60, 60*time.Second))
	app.Routes(func(r *risego.Router) {
		r.Get("/ping", func(c *risego.Context) error { return c.Success("ok", nil) })
	})
	var res *http.Response
	for i := 0; i <= 60; i++ {
		res = run(t, app, httptest.NewRequest(http.MethodGet, "/ping", nil))
	}
	if res.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("第 61 个请求应 429，实际 %d", res.StatusCode)
	}
	if got := res.Header.Get("Retry-After"); got != "1" {
		t.Fatalf("RateLimit(60,60s) 首次拒绝 Retry-After 应约 1s（令牌缺口口径），实际 %q", got)
	}
}
