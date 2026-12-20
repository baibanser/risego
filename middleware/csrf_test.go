package middleware_test

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/auth"
	"github.com/baibanser/risego/v2/middleware"
	"github.com/baibanser/risego/v2/session"
	"github.com/baibanser/risego/v2/session/memory"
)

// csrfApp 组装 Session + CSRF 的写接口（供跨站用例使用）。
func csrfApp(t *testing.T) (*risego.App, func() string) {
	t.Helper()
	var token string
	app := risego.New()
	app.Use(middleware.Session(memory.New(), session.Config{CookieName: "sid", AllowInsecure: true}))
	app.Use(middleware.CSRF())
	app.Routes(func(r *risego.Router) {
		r.Get("/token", func(c *risego.Context) error {
			token = c.Session().CSRFToken() // 捕获令牌（真实项目经模板输出）
			return c.Success("ok", nil)
		})
		r.Post("/transfer", func(c *risego.Context) error {
			return c.Success("转账成功", nil)
		})
	})
	return app, func() string {
		tk := token
		token = ""
		return tk
	}
}

func postForm(app *risego.App, path, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", path, strings.NewReader("_csrf="+token))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", "https://evil.example.net") // 模拟跨站表单提交
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)
	return rec
}

// S03：跨站表单写请求必须被拒绝。
func TestCSRFCrossSiteFormRejected(t *testing.T) {
	app, _ := csrfApp(t)
	res := postForm(app, "/transfer", "wrong-token-from-evil-site")
	if res.Code != 403 {
		t.Fatalf("S03: 无令牌/错令牌的跨站写请求应 403，实际 %d", res.Code)
	}
	// 完全无令牌
	res2 := postForm(app, "/transfer", "")
	if res2.Code != 403 {
		t.Fatalf("S03: 无令牌应 403，实际 %d", res2.Code)
	}
}

// S03：携带合法令牌（同站）放行。
func TestCSRFLegitFormPasses(t *testing.T) {
	var issuedToken string
	app := risego.New()
	app.Use(middleware.Session(memory.New(), session.Config{CookieName: "sid", AllowInsecure: true}))
	app.Use(middleware.CSRF())
	app.Routes(func(r *risego.Router) {
		r.Get("/token", func(c *risego.Context) error {
			issuedToken = c.Session().CSRFToken()
			return c.Success("ok", nil)
		})
		r.Post("/transfer", func(c *risego.Context) error {
			return c.Success("转账成功", nil)
		})
	})
	// 取令牌（同站请求，获得会话 Cookie）
	req := httptest.NewRequest("GET", "/token", nil)
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)
	sid := extractCookieValue(rec.Header().Get("Set-Cookie"), "sid")
	if issuedToken == "" || sid == "" {
		t.Fatalf("应取得令牌与会话 Cookie: token=%q cookie=%q", issuedToken, rec.Header().Get("Set-Cookie"))
	}
	// 带会话 Cookie + 令牌的写请求（模拟同站表单）
	req2 := httptest.NewRequest("POST", "/transfer", strings.NewReader("_csrf="+issuedToken))
	req2.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req2.AddCookie(&http.Cookie{Name: "sid", Value: sid})
	rec2 := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec2, req2)
	if rec2.Code != 200 {
		t.Fatalf("S03: 同站合法令牌应放行，实际 %d %s", rec2.Code, rec2.Body.String())
	}
}

// S03：仅已验证的 Bearer Token 认证跳过 CSRF（v1.7.3：不再凭 Authorization 前缀盲跳）。
func TestCSRFBearerSkipped(t *testing.T) {
	issuer, err := auth.NewHS256([]byte(strings.Repeat("k", 32)), "api")
	if err != nil {
		t.Fatal(err)
	}
	tok, err := issuer.Issue("1", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	// 经 TokenAuth 验证通过后跳过 CSRF
	app := risego.New()
	app.Use(middleware.TokenAuth(issuer), middleware.CSRF())
	app.Routes(func(r *risego.Router) {
		r.Post("/api", func(c *risego.Context) error { return c.Success("ok", nil) })
		r.Get("/api", func(c *risego.Context) error { return c.Success("ok", nil) })
	})
	req := httptest.NewRequest("POST", "/api", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("已验证 Bearer 请求应跳过 CSRF，实际 %d %s", rec.Code, rec.Body.String())
	}
	// GET 始终跳过（含未认证/无会话安全方法）
	app2 := risego.New()
	app2.Use(middleware.Session(memory.New(), session.Config{CookieName: "sid", AllowInsecure: true}), middleware.CSRF())
	app2.Routes(func(r *risego.Router) {
		r.Post("/api", func(c *risego.Context) error { return c.Success("ok", nil) })
		r.Get("/api", func(c *risego.Context) error { return c.Success("ok", nil) })
	})
	req2 := httptest.NewRequest("GET", "/api", nil)
	rec2 := httptest.NewRecorder()
	app2.Handler().ServeHTTP(rec2, req2)
	if rec2.Code != 200 {
		t.Fatalf("安全方法应跳过: %d", rec2.Code)
	}

	// 仅伪造 Authorization 前缀（未经 TokenAuth 验证）不得跳过
	req3 := httptest.NewRequest("POST", "/api", nil)
	req3.Header.Set("Authorization", "Bearer some-token")
	rec3 := httptest.NewRecorder()
	app2.Handler().ServeHTTP(rec3, req3)
	if rec3.Code != http.StatusForbidden {
		t.Fatalf("未验证 Bearer 前缀不得跳过 CSRF: %d", rec3.Code)
	}
}

// v1.7.7 P1-05：业务/会话中间件调用 SetUser 不得跳过 CSRF（仅 TokenAuth 验证标记跳过）。
func TestCSRFNotSkippedBySetUser(t *testing.T) {
	app := risego.New()
	app.Use(
		middleware.Session(memory.New(), session.Config{CookieName: "sid", AllowInsecure: true}),
		func(next risego.Handler) risego.Handler {
			return func(c *risego.Context) error {
				c.SetUser(&auth.Principal{ID: 1, Username: "session-user"})
				return next(c)
			}
		},
		middleware.CSRF(),
	)
	app.Routes(func(r *risego.Router) {
		r.Post("/transfer", func(c *risego.Context) error { return c.Success("ok", nil) })
	})
	req := httptest.NewRequest(http.MethodPost, "/transfer", strings.NewReader("_csrf=wrong"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("SetUser 后写请求仍应被 CSRF 拒绝 403，实际 %d %s", rec.Code, rec.Body.String())
	}
}

// S-03：JSON 请求只接受 X-Csrf-Token 头；body 中的 _csrf 不被接受且 body 不被消费。
func TestCSRFJSONOnlyHeaderAndBodyPreserved(t *testing.T) {
	var token string
	app := risego.New()
	app.Use(middleware.Session(memory.New(), session.Config{CookieName: "sid", AllowInsecure: true}))
	app.Use(middleware.CSRF())
	type payload struct {
		Name string `json:"name"`
	}
	app.Routes(func(r *risego.Router) {
		r.Get("/token", func(c *risego.Context) error {
			token = c.Session().CSRFToken()
			return c.Success("ok", nil)
		})
		r.Post("/json", func(c *risego.Context) error {
			var in payload
			if err := c.Bind(&in); err != nil {
				return err
			}
			return c.Success("ok", map[string]any{"name": in.Name})
		})
	})
	req := httptest.NewRequest("GET", "/token", nil)
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)
	sid := extractCookieValue(rec.Header().Get("Set-Cookie"), "sid")
	if sid == "" || token == "" {
		t.Fatalf("应取得会话与令牌: sid=%q token=%q", sid, token)
	}

	// body 携带 _csrf 不生效（JSON 只认头）
	body, _ := json.Marshal(map[string]string{"name": "tom", "_csrf": token})
	req2 := httptest.NewRequest("POST", "/json", strings.NewReader(string(body)))
	req2.Header.Set("Content-Type", "application/json")
	req2.AddCookie(&http.Cookie{Name: "sid", Value: sid})
	rec2 := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusForbidden {
		t.Fatalf("JSON body _csrf 不应被接受: %d %s", rec2.Code, rec2.Body.String())
	}

	// 正确头 + JSON body：CSRF 不消费 body，handler Bind 正常
	req3 := httptest.NewRequest("POST", "/json", strings.NewReader(string(body)))
	req3.Header.Set("Content-Type", "application/json")
	req3.Header.Set("X-Csrf-Token", token)
	req3.AddCookie(&http.Cookie{Name: "sid", Value: sid})
	rec3 := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec3, req3)
	if rec3.Code != http.StatusOK || !strings.Contains(rec3.Body.String(), `"tom"`) {
		t.Fatalf("JSON + 头令牌应放行且 body 可读: %d %s", rec3.Code, rec3.Body.String())
	}
}

// v1.7.7 P3-3：multipart/form-data 表单的 _csrf 字段可用于 CSRF 双提交校验。
func TestCSRFMultipartFormToken(t *testing.T) {
	var issuedToken string
	app := risego.New()
	app.Use(middleware.Session(memory.New(), session.Config{CookieName: "sid", AllowInsecure: true}))
	app.Use(middleware.CSRF())
	app.Routes(func(r *risego.Router) {
		r.Get("/token", func(c *risego.Context) error {
			issuedToken = c.Session().CSRFToken()
			return c.Success("ok", nil)
		})
		r.Post("/upload", func(c *risego.Context) error { return c.Success("ok", nil) })
	})
	req := httptest.NewRequest(http.MethodGet, "/token", nil)
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)
	sid := extractCookieValue(rec.Header().Get("Set-Cookie"), "sid")
	if issuedToken == "" || sid == "" {
		t.Fatalf("应取得令牌与会话: token=%q sid=%q", issuedToken, sid)
	}
	buildReq := func(token string) *http.Request {
		var b bytes.Buffer
		w := multipart.NewWriter(&b)
		_ = w.WriteField("_csrf", token)
		_ = w.WriteField("name", "file-field")
		_ = w.Close()
		r := httptest.NewRequest(http.MethodPost, "/upload", &b)
		r.Header.Set("Content-Type", w.FormDataContentType())
		r.AddCookie(&http.Cookie{Name: "sid", Value: sid})
		return r
	}
	rec2 := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec2, buildReq(issuedToken))
	if rec2.Code != http.StatusOK {
		t.Fatalf("multipart 合法 _csrf 应放行: %d %s", rec2.Code, rec2.Body.String())
	}
	rec3 := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec3, buildReq("wrong"))
	if rec3.Code != http.StatusForbidden {
		t.Fatalf("multipart 错误 _csrf 应 403: %d", rec3.Code)
	}
}
