package middleware_test

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/middleware"
)

func run(t *testing.T, app *risego.App, req *http.Request) *http.Response {
	t.Helper()
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)
	return rec.Result()
}

func TestSecurityHeaders(t *testing.T) {
	app := risego.New()
	app.Use(middleware.SecurityHeaders(middleware.SecurityHeadersOptions{CSP: "default-src 'self'"}))
	app.Routes(func(r *risego.Router) {
		r.Get("/x", func(c *risego.Context) error { return c.NoContent() })
	})
	res := run(t, app, httptest.NewRequest("GET", "/x", nil))
	for k, want := range map[string]string{
		"X-Content-Type-Options":  "nosniff",
		"X-Frame-Options":         "DENY",
		"Referrer-Policy":         "strict-origin-when-cross-origin",
		"Content-Security-Policy": "default-src 'self'",
	} {
		if res.Header.Get(k) != want {
			t.Fatalf("%s = %q, want %q", k, res.Header.Get(k), want)
		}
	}
}

func TestCORSPreflightAndActual(t *testing.T) {
	app := risego.New()
	app.Use(middleware.CORS(middleware.CORSOptions{
		AllowOrigins: []string{"https://app.example.com"},
	}))
	app.Routes(func(r *risego.Router) {
		r.Post("/api/x", func(c *risego.Context) error { return c.NoContent() })
	})
	// 预检：自动 204 + 放行头
	req := httptest.NewRequest("OPTIONS", "/api/x", nil)
	req.Header.Set("Origin", "https://app.example.com")
	req.Header.Set("Access-Control-Request-Method", "POST")
	res := run(t, app, req)
	if res.StatusCode != 204 || res.Header.Get("Access-Control-Allow-Origin") != "https://app.example.com" {
		t.Fatalf("预检应 204 且放行: status=%d headers=%v", res.StatusCode, res.Header)
	}
	if res.Header.Get("Access-Control-Allow-Methods") == "" || res.Header.Get("Access-Control-Max-Age") == "" {
		t.Fatalf("预检缺 Allow-Methods/Max-Age: %v", res.Header)
	}
	// 实际请求
	req2 := httptest.NewRequest("POST", "/api/x", nil)
	req2.Header.Set("Origin", "https://app.example.com")
	res2 := run(t, app, req2)
	if res2.Header.Get("Access-Control-Allow-Origin") == "" {
		t.Fatal("实际请求缺 Allow-Origin")
	}
	// 未列入白名单的 Origin：无放行头
	req3 := httptest.NewRequest("POST", "/api/x", nil)
	req3.Header.Set("Origin", "https://evil.example.net")
	res3 := run(t, app, req3)
	if res3.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("非白名单 Origin 不得放行")
	}
	// 凭证模式禁止通配
	app2 := risego.New()
	app2.Use(middleware.CORS(middleware.CORSOptions{AllowOrigins: []string{"*"}, AllowCredentials: true}))
	app2.Routes(func(r *risego.Router) {
		r.Get("/y", func(c *risego.Context) error { return c.NoContent() })
	})
	req4 := httptest.NewRequest("GET", "/y", nil)
	req4.Header.Set("Origin", "https://any.example.com")
	res4 := run(t, app2, req4)
	if res4.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("凭证模式下通配 * 不得放行（S03/S04）")
	}
}

func TestRateLimit(t *testing.T) {
	app := risego.New()
	app.Use(middleware.RateLimit(3, time.Minute))
	app.Routes(func(r *risego.Router) {
		r.Get("/x", func(c *risego.Context) error { return c.NoContent() })
	})
	var last *http.Response
	for i := 0; i < 3; i++ {
		last = run(t, app, httptest.NewRequest("GET", "/x", nil))
		if last.StatusCode != 204 {
			t.Fatalf("前 3 个请求应通过，第 %d 个 status=%d", i+1, last.StatusCode)
		}
	}
	last = run(t, app, httptest.NewRequest("GET", "/x", nil))
	if last.StatusCode != 429 || last.Header.Get("Retry-After") == "" {
		t.Fatalf("第 4 个请求应 429 + Retry-After: %d %v", last.StatusCode, last.Header)
	}
	// 不同 IP 不受影响
	req := httptest.NewRequest("GET", "/x", nil)
	req.RemoteAddr = "10.0.0.99:1234"
	if res := run(t, app, req); res.StatusCode != 204 {
		t.Fatalf("其他 IP 应不受影响: %d", res.StatusCode)
	}
}

// TestRateLimitSameIPDifferentPorts Q2a 回归：同一 IP 换 TCP 连接（端口变化）
// 必须命中同一限流桶——修复前默认键含端口，可换连接绕过。
func TestRateLimitSameIPDifferentPorts(t *testing.T) {
	app := risego.New()
	app.Use(middleware.RateLimit(2, time.Minute))
	app.Routes(func(r *risego.Router) {
		r.Get("/x", func(c *risego.Context) error { return c.NoContent() })
	})
	for i, port := range []string{"1111", "2222", "3333"} {
		req := httptest.NewRequest("GET", "/x", nil)
		req.RemoteAddr = "1.2.3.4:" + port
		res := run(t, app, req)
		want := 204
		if i >= 2 {
			want = 429
		}
		if res.StatusCode != want {
			t.Fatalf("端口 %s 请求 %d: status=%d, want %d（同 IP 跨端口应共享桶）", port, i+1, res.StatusCode, want)
		}
	}
}

func TestRequestTimeout(t *testing.T) {
	app := risego.New()
	app.Use(middleware.RequestTimeout(50 * time.Millisecond))
	app.Routes(func(r *risego.Router) {
		r.Get("/slow", func(c *risego.Context) error {
			select {
			case <-time.After(500 * time.Millisecond):
				return c.NoContent()
			case <-c.Done():
				return c.Err()
			}
		})
	})
	res := run(t, app, httptest.NewRequest("GET", "/slow", nil))
	if res.StatusCode != 504 {
		t.Fatalf("超时应映射 504，实际 %d", res.StatusCode)
	}
}

func TestBodyLimit413(t *testing.T) {
	app := risego.New()
	app.Use(middleware.BodyLimit(16))
	app.Routes(func(r *risego.Router) {
		r.Post("/x", func(c *risego.Context) error {
			_, err := io.ReadAll(c.Request().Body)
			if err != nil {
				return err // *http.MaxBytesError → 413
			}
			return c.NoContent()
		})
	})
	res := run(t, app, httptest.NewRequest("POST", "/x", strings.NewReader(strings.Repeat("a", 128))))
	if res.StatusCode != 413 {
		t.Fatalf("超限应 413，实际 %d", res.StatusCode)
	}
}

func TestCompress(t *testing.T) {
	app := risego.New()
	app.Use(middleware.Compress())
	app.Routes(func(r *risego.Router) {
		r.Get("/json", func(c *risego.Context) error {
			c.Response().Header().Set("Content-Type", "application/json")
			return c.JSON(map[string]any{"big": strings.Repeat("payload", 500)})
		})
	})
	req := httptest.NewRequest("GET", "/json", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	res := run(t, app, req)
	if res.Header.Get("Content-Encoding") != "gzip" {
		t.Fatalf("应 gzip 压缩: %v", res.Header)
	}
	zr, err := gzip.NewReader(res.Body)
	if err != nil {
		t.Fatalf("响应体应为 gzip: %v", err)
	}
	defer func() { _ = zr.Close() }()
	body, _ := io.ReadAll(zr)
	if !bytes.Contains(body, []byte("payload")) {
		t.Fatal("解压后应还原原文")
	}
	// 不接受 gzip 的客户端拿到原文
	res2 := run(t, app, httptest.NewRequest("GET", "/json", nil))
	if res2.Header.Get("Content-Encoding") != "" {
		t.Fatal("无 Accept-Encoding 不得压缩")
	}
}
