package middleware_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/middleware"
)

// S-01：SecurityHeaders 默认下发 HSTS/Permissions-Policy/CSP，且可覆盖/禁用。
func TestSecurityHeadersDefaultsAndOverrides(t *testing.T) {
	app := risego.New()
	app.Use(middleware.SecurityHeaders())
	app.Routes(func(r *risego.Router) {
		r.Get("/x", func(c *risego.Context) error { return c.NoContent() })
	})
	res := run(t, app, httptest.NewRequest(http.MethodGet, "/x", nil))
	for k, want := range map[string]string{
		"X-Content-Type-Options":    "nosniff",
		"X-Frame-Options":           "DENY",
		"Referrer-Policy":           "strict-origin-when-cross-origin",
		"Content-Security-Policy":   "default-src 'self'",
		"Strict-Transport-Security": "max-age=31536000; includeSubDomains",
		"Permissions-Policy":        "camera=(), microphone=(), geolocation=()",
	} {
		if res.Header.Get(k) != want {
			t.Fatalf("默认安全头 %s = %q，期望 %q", k, res.Header.Get(k), want)
		}
	}

	app2 := risego.New()
	app2.Use(middleware.SecurityHeaders(middleware.SecurityHeadersOptions{
		FrameOptions:      "SAMEORIGIN",
		HSTS:              "-",
		PermissionsPolicy: "camera=()",
	}))
	app2.Routes(func(r *risego.Router) {
		r.Get("/x", func(c *risego.Context) error { return c.NoContent() })
	})
	res2 := run(t, app2, httptest.NewRequest(http.MethodGet, "/x", nil))
	if res2.Header.Get("X-Frame-Options") != "SAMEORIGIN" {
		t.Fatalf("FrameOptions 覆盖失败: %q", res2.Header.Get("X-Frame-Options"))
	}
	if res2.Header.Get("Strict-Transport-Security") != "" {
		t.Fatalf("HSTS '-' 应禁用: %q", res2.Header.Get("Strict-Transport-Security"))
	}
	if res2.Header.Get("Permissions-Policy") != "camera=()" {
		t.Fatalf("PermissionsPolicy 覆盖失败: %q", res2.Header.Get("Permissions-Policy"))
	}
	if res2.Header.Get("Content-Security-Policy") != "default-src 'self'" {
		t.Fatalf("未覆盖的 CSP 应保持默认: %q", res2.Header.Get("Content-Security-Policy"))
	}
}

// S-01：CORS AllowHeaders 白名单过滤 + ExposeHeaders。
func TestCORSAllowHeadersFilterAndExpose(t *testing.T) {
	app := risego.New()
	app.Use(middleware.CORS(middleware.CORSOptions{
		AllowOrigins:  []string{"https://app.example.com"},
		AllowHeaders:  []string{"X-Custom", "Content-Type"},
		ExposeHeaders: []string{"X-Total", "X-Request-Id"},
	}))
	app.Routes(func(r *risego.Router) {
		r.Get("/api/x", func(c *risego.Context) error { return c.NoContent() })
	})

	pre := httptest.NewRequest(http.MethodOptions, "/api/x", nil)
	pre.Header.Set("Origin", "https://app.example.com")
	pre.Header.Set("Access-Control-Request-Method", "GET")
	pre.Header.Set("Access-Control-Request-Headers", "X-Custom, X-Forbidden, content-type")
	res := run(t, app, pre)
	if res.StatusCode != http.StatusNoContent {
		t.Fatalf("预检应 204: %d", res.StatusCode)
	}
	got := res.Header.Get("Access-Control-Allow-Headers")
	if !strings.Contains(got, "X-Custom") || !strings.Contains(strings.ToLower(got), "content-type") {
		t.Fatalf("白名单头应被放行: %q", got)
	}
	if strings.Contains(got, "X-Forbidden") {
		t.Fatalf("非白名单头不应回显: %q", got)
	}

	actual := httptest.NewRequest(http.MethodGet, "/api/x", nil)
	actual.Header.Set("Origin", "https://app.example.com")
	res2 := run(t, app, actual)
	if res2.Header.Get("Access-Control-Expose-Headers") != "X-Total, X-Request-Id" {
		t.Fatalf("Expose-Headers 不符: %q", res2.Header.Get("Access-Control-Expose-Headers"))
	}
}
