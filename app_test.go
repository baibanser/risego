package risego_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/middleware"
)

type createUserReq struct {
	Username string `json:"username" validate:"required,min=3,max=30"`
	Email    string `json:"email"    validate:"required,email"`
}

func newE2EApp(t *testing.T) *risego.App {
	t.Helper()
	app := risego.New(risego.WithAddr(":0"))
	app.Use(middleware.Recover(), middleware.RequestID())
	app.Routes(func(r *risego.Router) {
		r.Group("/api/v1", func(g *risego.Group) {
			g.Get("/users", func(c *risego.Context) error {
				return c.Success("操作成功", map[string]any{"page": c.QueryInt("page", 1)})
			})
			g.Get("/users/{id}", func(c *risego.Context) error {
				if c.ParamInt64("id") == 999 {
					return errs.ErrNotFound
				}
				return c.Success("操作成功", map[string]any{"id": c.ParamInt64("id")})
			})
			g.Post("/users", func(c *risego.Context) error {
				var req createUserReq
				if err := c.Bind(&req); err != nil {
					return err
				}
				return c.Created("创建成功", map[string]any{"username": req.Username})
			})
			g.Get("/old/:sid", func(c *risego.Context) error { // :id 归一化兼容
				return c.Success("ok", map[string]any{"sid": c.Param("sid")})
			})
			g.Get("/panic", func(c *risego.Context) error { panic("boom") })
		})
	})
	return app
}

type envelope struct {
	Code    string         `json:"code"`
	Message string         `json:"message"`
	Data    map[string]any `json:"data"`
}

func doReq(t *testing.T, app *risego.App, method, target, body string) (*http.Response, envelope) {
	t.Helper()
	var rd *strings.Reader
	if body != "" {
		rd = strings.NewReader(body)
	} else {
		rd = strings.NewReader("")
	}
	req := httptest.NewRequest(method, target, rd)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)
	res := rec.Result()
	var env envelope
	if res.StatusCode != http.StatusNoContent && res.ContentLength != 0 {
		_ = json.NewDecoder(res.Body).Decode(&env)
	}
	return res, env
}

func TestEnvelopeSuccess(t *testing.T) {
	app := newE2EApp(t)
	res, env := doReq(t, app, "GET", "/api/v1/users?page=3", "")
	if res.StatusCode != 200 || env.Code != "ok" || env.Data["page"].(float64) != 3 {
		t.Fatalf("status=%d env=%+v", res.StatusCode, env)
	}
	if res.Header.Get("X-Request-Id") == "" {
		t.Fatal("X-Request-Id 缺失")
	}
}

func TestRouteParamAndColonNormalize(t *testing.T) {
	app := newE2EApp(t)
	res, env := doReq(t, app, "GET", "/api/v1/users/42", "")
	if res.StatusCode != 200 || env.Data["id"].(float64) != 42 {
		t.Fatalf("status=%d env=%+v", res.StatusCode, env)
	}
	_, env2 := doReq(t, app, "GET", "/api/v1/old/77", "")
	if env2.Data["sid"] != "77" {
		t.Fatalf(":id 归一化失败: %+v", env2)
	}
}

func TestErrNotFoundMapping(t *testing.T) {
	app := newE2EApp(t)
	res, env := doReq(t, app, "GET", "/api/v1/users/999", "")
	if res.StatusCode != 404 || env.Code != "not_found" || env.Message != "资源不存在" {
		t.Fatalf("status=%d env=%+v", res.StatusCode, env)
	}
}

func TestBindValidate422(t *testing.T) {
	app := newE2EApp(t)
	res, env := doReq(t, app, "POST", "/api/v1/users", `{"username":"a","email":"bad"}`)
	if res.StatusCode != 422 || env.Code != "invalid_argument" {
		t.Fatalf("status=%d env=%+v", res.StatusCode, env)
	}
	fields, ok := env.Data["fields"].([]any)
	if !ok || len(fields) < 2 {
		t.Fatalf("data 应携带字段明细: %+v", env.Data)
	}
	seen := map[string]bool{}
	for _, raw := range fields {
		item, ok := raw.(map[string]any)
		if !ok {
			t.Fatalf("字段明细项应为对象: %+v", raw)
		}
		name, _ := item["field"].(string)
		seen[name] = true
	}
	if !seen["username"] || !seen["email"] {
		t.Fatalf("校验错误 field 应与请求 JSON 字段名一致，实际: %+v", fields)
	}
}

func TestPanicRecovered500(t *testing.T) {
	app := newE2EApp(t)
	res, env := doReq(t, app, "GET", "/api/v1/panic", "")
	if res.StatusCode != 500 || env.Code != "internal_error" || env.Message == "boom" {
		t.Fatalf("panic 应转通用 500 包络（不泄漏 panic 值）: status=%d env=%+v", res.StatusCode, env)
	}
}

func TestNotFound404(t *testing.T) {
	app := newE2EApp(t)
	res, env := doReq(t, app, "GET", "/api/v1/nope", "")
	if res.StatusCode != 404 || env.Code != "not_found" {
		t.Fatalf("未知路由应 404 包络: status=%d env=%+v", res.StatusCode, env)
	}
}

func TestHandlerErrorDiscardsBuffer(t *testing.T) {
	app := risego.New()
	app.Routes(func(r *risego.Router) {
		r.Get("/x", func(c *risego.Context) error {
			_ = c.Success("不会被写出", nil)
			return errs.NewError("conflict", "状态冲突", errs.WithStatus(409))
		})
	})
	res, env := doReq(t, app, "GET", "/x", "")
	if res.StatusCode != 409 || env.Code != "conflict" || env.Message == "不会被写出" {
		t.Fatalf("错误应覆盖缓冲响应: status=%d env=%+v", res.StatusCode, env)
	}
}
