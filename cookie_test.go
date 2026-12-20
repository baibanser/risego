package risego_test

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/errs"
)

func cookieTestResponse(handler risego.Handler) *httptest.ResponseRecorder {
	app := risego.New()
	app.Routes(func(r *risego.Router) {
		r.Get("/cookie", handler)
	})
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/cookie", nil))
	return rec
}

func cookiePanicMessage(t *testing.T, fn func(c *risego.Context)) (msg string) {
	t.Helper()
	app := risego.New()
	app.Routes(func(r *risego.Router) {
		r.Get("/cookie", func(c *risego.Context) error {
			fn(c)
			return c.Success("ok", nil)
		})
	})
	rec := httptest.NewRecorder()
	defer func() {
		if r := recover(); r != nil {
			if err, ok := r.(error); ok {
				msg = err.Error()
			} else {
				msg = fmt.Sprint(r)
			}
			if got := rec.Header().Get("Set-Cookie"); got != "" {
				t.Fatalf("非法 Cookie 不应写出 Set-Cookie: %q", got)
			}
		}
	}()
	app.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/cookie", nil))
	return msg
}

func cookieHeaders(t *testing.T, rec *httptest.ResponseRecorder) []string {
	t.Helper()
	vals := rec.Header().Values("Set-Cookie")
	if len(vals) == 0 {
		t.Fatalf("缺少 Set-Cookie 头: status=%d body=%s", rec.Code, rec.Body.String())
	}
	return vals
}

// RG20-045：默认安全属性、显式选项、多 Cookie 与清除。
func TestSetCookieDefaultsOptionsAndClear(t *testing.T) {
	// 默认属性：HttpOnly、SameSite=Lax、Path=/、Secure；无 Domain/Max-Age。
	rec := cookieTestResponse(func(c *risego.Context) error {
		c.SetCookie("sid", "abc")
		return c.Success("ok", nil)
	})
	sc := cookieHeaders(t, rec)[0]
	for _, want := range []string{"sid=abc", "Path=/", "HttpOnly", "Secure", "SameSite=Lax"} {
		if !strings.Contains(sc, want) {
			t.Fatalf("默认 Set-Cookie 缺少 %q: %q", want, sc)
		}
	}
	for _, notWant := range []string{"Domain=", "Max-Age=", "Expires="} {
		if strings.Contains(sc, notWant) {
			t.Fatalf("默认 Set-Cookie 不应包含 %q: %q", notWant, sc)
		}
	}

	// 显式属性 + 多 Cookie（Header.Add，不覆盖）+ 值转义。
	rec = cookieTestResponse(func(c *risego.Context) error {
		c.SetCookie("sid", "abc",
			risego.WithMaxAge(2*time.Hour),
			risego.WithPath("/app"),
			risego.WithDomain("example.com"),
			risego.WithSameSite(http.SameSiteStrictMode),
		)
		c.SetCookie("pref", "a b", risego.WithHttpOnly(false), risego.WithSecure(false))
		return c.Success("ok", nil)
	})
	vals := cookieHeaders(t, rec)
	if len(vals) != 2 {
		t.Fatalf("多 Cookie 应写出 2 条 Set-Cookie: %v", vals)
	}
	first, second := vals[0], vals[1]
	for _, want := range []string{
		"sid=abc", "Max-Age=7200", "Path=/app", "Domain=example.com",
		"HttpOnly", "Secure", "SameSite=Strict",
	} {
		if !strings.Contains(first, want) {
			t.Fatalf("显式属性 Set-Cookie 缺少 %q: %q", want, first)
		}
	}
	for _, want := range []string{"pref=\"a b\"", "Path=/", "SameSite=Lax"} {
		if !strings.Contains(second, want) {
			t.Fatalf("转义/显式关闭安全属性 Set-Cookie 缺少 %q: %q", want, second)
		}
	}
	for _, notWant := range []string{"HttpOnly", "Secure"} {
		if strings.Contains(second, notWant) {
			t.Fatalf("显式 WithHttpOnly(false)/WithSecure(false) 不应包含 %q: %q", notWant, second)
		}
	}

	// WithInsecure / WithSecure(false) 本地逃生口：HttpOnly/SameSite/Path 仍保留。
	rec = cookieTestResponse(func(c *risego.Context) error {
		c.SetCookie("local", "1", risego.WithInsecure())
		c.SetCookie("local2", "2", risego.WithSecure(false))
		return c.Success("ok", nil)
	})
	for i, sc := range cookieHeaders(t, rec) {
		if strings.Contains(sc, "Secure") || !strings.Contains(sc, "HttpOnly") ||
			!strings.Contains(sc, "SameSite=Lax") || !strings.Contains(sc, "Path=/") {
			t.Fatalf("本地逃生 Cookie[%d] 属性不符: %q", i, sc)
		}
	}

	// ClearCookie：Max-Age=0 + 过期头，并沿用同次选项属性。
	rec = cookieTestResponse(func(c *risego.Context) error {
		c.ClearCookie("sid",
			risego.WithPath("/app"),
			risego.WithDomain("example.com"),
			risego.WithSameSite(http.SameSiteNoneMode),
		)
		return c.Success("ok", nil)
	})
	sc = cookieHeaders(t, rec)[0]
	for _, want := range []string{
		"sid=", "Path=/app", "Domain=example.com", "Max-Age=0",
		"Expires=Thu, 01 Jan 1970 00:00:00 GMT", "HttpOnly", "Secure", "SameSite=None",
	} {
		if !strings.Contains(sc, want) {
			t.Fatalf("ClearCookie 缺少 %q: %q", want, sc)
		}
	}

	// WithMaxAge <= 0 生成过期 Cookie；正数不足 1s 向上取整。
	rec = cookieTestResponse(func(c *risego.Context) error {
		c.SetCookie("zero", "v", risego.WithMaxAge(0))
		c.SetCookie("tiny", "v", risego.WithMaxAge(100*time.Millisecond))
		return c.Success("ok", nil)
	})
	vals = cookieHeaders(t, rec)
	if !strings.Contains(vals[0], "Max-Age=0") || !strings.Contains(vals[1], "Max-Age=1") {
		t.Fatalf("WithMaxAge 边界不符: %v", vals)
	}
}

// RG20-043/045：__Host-/__Secure- 前缀与安全属性规则。
func TestSetCookiePrefixSecurity(t *testing.T) {
	rec := cookieTestResponse(func(c *risego.Context) error {
		c.SetCookie("__Host-sid", "v")
		c.SetCookie("__Secure-sid", "v")
		return c.Success("ok", nil)
	})
	vals := cookieHeaders(t, rec)
	if len(vals) != 2 {
		t.Fatalf("前缀 Cookie 应有 2 条: %v", vals)
	}
	for _, sc := range vals {
		for _, want := range []string{"Path=/", "HttpOnly", "Secure", "SameSite=Lax"} {
			if !strings.Contains(sc, want) {
				t.Fatalf("前缀 Cookie 缺少 %q: %q", want, sc)
			}
		}
		if strings.Contains(sc, "Domain=") {
			t.Fatalf("前缀 Cookie 不应含 Domain: %q", sc)
		}
	}
}

// RG20-043/045：非法 Cookie 名称/值/属性/前缀在写入前明确报错（panic）且不写头。
func TestSetCookieRejectsInvalidInput(t *testing.T) {
	cases := []struct {
		name string
		fn   func(c *risego.Context)
		want string
	}{
		{"empty name", func(c *risego.Context) { c.SetCookie("", "v") }, "Cookie.Name"},
		{"name CRLF", func(c *risego.Context) { c.SetCookie("bad\r\nX-Injected: 1", "v") }, "Cookie.Name"},
		{"name space", func(c *risego.Context) { c.SetCookie("bad name", "v") }, "Cookie.Name"},
		{"value CRLF", func(c *risego.Context) { c.SetCookie("sid", "v\r\nX-Injected: 1") }, "Cookie.Value"},
		{"value semicolon", func(c *risego.Context) { c.SetCookie("sid", "bad;value") }, "Cookie.Value"},
		{"relative path", func(c *risego.Context) { c.SetCookie("sid", "v", risego.WithPath("relative")) }, "Path"},
		{"empty path", func(c *risego.Context) { c.SetCookie("sid", "v", risego.WithPath("")) }, "Path"},
		{"path semicolon", func(c *risego.Context) { c.SetCookie("sid", "v", risego.WithPath("/bad;path")) }, "Cookie.Path"},
		{"path CRLF", func(c *risego.Context) { c.SetCookie("sid", "v", risego.WithPath("/bad\r\n")) }, "Cookie.Path"},
		{"domain invalid", func(c *risego.Context) { c.SetCookie("sid", "v", risego.WithDomain("bad domain")) }, "Cookie.Domain"},
		{"domain CRLF", func(c *risego.Context) { c.SetCookie("sid", "v", risego.WithDomain("example.com\r\n")) }, "Cookie.Domain"},
		{"same site invalid", func(c *risego.Context) { c.SetCookie("sid", "v", risego.WithSameSite(http.SameSite(99))) }, "SameSite"},
		{"same site default", func(c *risego.Context) { c.SetCookie("sid", "v", risego.WithSameSite(http.SameSiteDefaultMode)) }, "SameSite"},
		{"host insecure", func(c *risego.Context) { c.SetCookie("__Host-sid", "v", risego.WithInsecure()) }, "__Host-"},
		{"host secure false", func(c *risego.Context) { c.SetCookie("__Host-sid", "v", risego.WithSecure(false)) }, "__Host-"},
		{"host path", func(c *risego.Context) { c.SetCookie("__Host-sid", "v", risego.WithPath("/app")) }, "__Host-"},
		{"host domain", func(c *risego.Context) { c.SetCookie("__Host-sid", "v", risego.WithDomain("example.com")) }, "__Host-"},
		{"secure prefix insecure", func(c *risego.Context) { c.SetCookie("__Secure-sid", "v", risego.WithInsecure()) }, "__Secure-"},
		{"same site none insecure", func(c *risego.Context) {
			c.SetCookie("sid", "v", risego.WithSameSite(http.SameSiteNoneMode), risego.WithInsecure())
		}, "SameSite=None"},
		{"nil option", func(c *risego.Context) { c.SetCookie("sid", "v", nil) }, "CookieOption"},
		{"clear invalid name", func(c *risego.Context) { c.ClearCookie("bad\r\nX") }, "Cookie.Name"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			msg := cookiePanicMessage(t, tc.fn)
			if msg == "" {
				t.Fatal("非法 Cookie 输入应 panic（明确错误）")
			}
			if !strings.Contains(msg, tc.want) {
				t.Fatalf("错误信息应包含 %q: %q", tc.want, msg)
			}
		})
	}
}

// RG20-043/045： Cookie 通过缓冲响应头写出：
// 错误响应保留已写入 Cookie；中间件可覆盖；流式 commit 后不能再写 Cookie。
func TestCookieBufferedResponseSemantics(t *testing.T) {
	// 错误响应：SetCookie 写入缓冲 Header，错误映射 Abandon 保留 Header。
	rec := cookieTestResponse(func(c *risego.Context) error {
		c.SetCookie("sid", "keep")
		return errs.ErrInvalid
	})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("错误响应状态码不符: %d", rec.Code)
	}
	if sc := rec.Header().Get("Set-Cookie"); !strings.Contains(sc, "sid=keep") {
		t.Fatalf("错误响应应保留已设置的 Set-Cookie: %q", sc)
	}
	if !strings.Contains(rec.Body.String(), "invalid_argument") {
		t.Fatalf("错误响应包络不符: %s", rec.Body.String())
	}

	// 中间件可在 next 返回后覆盖/删除缓冲 Set-Cookie。
	app := risego.New()
	app.Use(func(next risego.Handler) risego.Handler {
		return func(c *risego.Context) error {
			err := next(c)
			c.Response().Header().Del("Set-Cookie")
			return err
		}
	})
	app.Routes(func(r *risego.Router) {
		r.Get("/cookie", func(c *risego.Context) error {
			c.SetCookie("sid", "override")
			return c.Success("ok", nil)
		})
	})
	rec = httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/cookie", nil))
	if got := rec.Header().Values("Set-Cookie"); len(got) != 0 {
		t.Fatalf("中间件应可删除缓冲 Set-Cookie: %v", got)
	}

	// 流式 commit 后 SetCookie 为 no-op（提交前设置的头已随流式写出）。
	rec = cookieTestResponse(func(c *risego.Context) error {
		c.SetCookie("before", "1")
		return c.Stream("text/plain", func(w io.Writer) error {
			c.SetCookie("after", "2")
			_, err := io.WriteString(w, "streamed")
			return err
		})
	})
	if rec.Code != http.StatusOK || rec.Body.String() != "streamed" {
		t.Fatalf("流式响应异常: status=%d body=%q", rec.Code, rec.Body.String())
	}
	sc := rec.Header().Get("Set-Cookie")
	if !strings.Contains(sc, "before=1") {
		t.Fatalf("流式提交前 SetCookie 应写出: %q", sc)
	}
	if strings.Contains(sc, "after=2") {
		t.Fatalf("流式 commit 后 SetCookie 不应写出: %q", sc)
	}
}
