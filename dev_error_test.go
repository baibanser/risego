package risego_test

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/middleware"
	"github.com/baibanser/risego/v2/validate"
	"github.com/baibanser/risego/v2/view"
)

func TestDevErrorHandlerViewErrors(t *testing.T) {
	dir := t.TempDir()
	writeViewFile(t, dir, "err.html", `{if condition="$s > 0"}x{/if}`)
	writeViewFile(t, dir, "raw.html", `ok`)
	app := risego.New(
		risego.WithViewConfig(view.Config{Directory: dir}),
		risego.WithErrorHandler(risego.DevErrorHandler{}),
	)
	app.Routes(func(r *risego.Router) {
		r.Get("/view", func(c *risego.Context) error {
			return c.View("err", map[string]any{"s": "abc"})
		})
		r.Get("/notfound", func(c *risego.Context) error {
			return c.View("nope", nil)
		})
		r.Get("/escape", func(c *risego.Context) error {
			return errs.NewError("view.parse_failed", "模板语法错误").
				WithCause(errors.New(`<script>alert(1)</script>`))
		})
		r.Get("/biz", func(c *risego.Context) error {
			return errs.NewError("biz.fail", "业务失败")
		})
	})

	res := run(t, app, httptest.NewRequest(http.MethodGet, "/view", nil))
	if res.StatusCode != http.StatusInternalServerError {
		t.Fatalf("状态码 = %d", res.StatusCode)
	}
	if ct := res.Header.Get("Content-Type"); !strings.Contains(ct, "text/html") {
		t.Fatalf("Content-Type = %q", ct)
	}
	body := readAll(t, res)
	if !strings.Contains(body, view.CodeExprType) || !strings.Contains(body, "Cause:") {
		t.Fatalf("开发错误页缺少错误信息: %q", body)
	}

	res = run(t, app, httptest.NewRequest(http.MethodGet, "/notfound", nil))
	body = readAll(t, res)
	if res.StatusCode != http.StatusInternalServerError || !strings.Contains(body, view.CodeNotFound) {
		t.Fatalf("not_found 页面异常: status=%d body=%q", res.StatusCode, body)
	}

	res = run(t, app, httptest.NewRequest(http.MethodGet, "/escape", nil))
	body = readAll(t, res)
	if strings.Contains(body, "<script>") || !strings.Contains(body, "&lt;script&gt;") {
		t.Fatalf("开发错误页未转义: %q", body)
	}

	// 非 view 错误回退 DefaultErrorHandler（JSON 包络）
	res = run(t, app, httptest.NewRequest(http.MethodGet, "/biz", nil))
	if ct := res.Header.Get("Content-Type"); !strings.Contains(ct, "application/json") {
		t.Fatalf("非 view 错误应回退 JSON，Content-Type = %q", ct)
	}
	body = readAll(t, res)
	if !strings.Contains(body, "biz.fail") {
		t.Fatalf("回退响应异常: %q", body)
	}
}

func TestDefaultErrorHandlerDoesNotLeakViewDetails(t *testing.T) {
	dir := t.TempDir()
	writeViewFile(t, dir, "err.html", `{if condition="$s > 0"}x{/if}`)
	app := risego.New(risego.WithViewConfig(view.Config{Directory: dir}))
	app.Routes(func(r *risego.Router) {
		r.Get("/view", func(c *risego.Context) error {
			return c.View("err", map[string]any{"s": "abc"})
		})
	})
	res := run(t, app, httptest.NewRequest(http.MethodGet, "/view", nil))
	body := readAll(t, res)
	if strings.Contains(body, "err.html") || strings.Contains(body, "abc") {
		t.Fatalf("生产默认响应泄漏细节: %q", body)
	}
	if !strings.Contains(body, view.CodeExprType) {
		t.Fatalf("默认响应缺少错误码: %q", body)
	}
}

func devBodyMap(t *testing.T, body string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(body), &m); err != nil {
		t.Fatalf("响应不是合法 JSON: %v body=%q", err, body)
	}
	return m
}

// RG20-044：DevErrorHandler 开发诊断展示（view HTML 与 JSON fallback）及生产不泄漏。
func TestDevErrorHandlerEnhancedDiagnostics(t *testing.T) {
	app := risego.New(
		risego.WithErrorHandler(risego.DevErrorHandler{}),
	)
	app.Use(middleware.RequestID())
	app.Routes(func(r *risego.Router) {
		r.Get("/dev-view", func(c *risego.Context) error {
			return errs.NewError("view.parse_failed", "模板错误", errs.WithStatus(500)).
				WithMeta("fields", []map[string]string{{"field": "name", "rule": "require", "message": "名称必填"}}).
				WithCause(errors.Join(errors.New("inner db detail"), errors.New("<script>alert(2)</script>")))
		})
		r.Get("/dev-json", func(c *risego.Context) error {
			return errs.NewError("biz.fail", "业务失败", errs.WithStatus(409)).
				WithMeta("fields", []map[string]string{{"field": "email", "rule": "email", "message": "邮箱格式"}}).
				WithCause(errors.New("sql detail"))
		})
		r.Get("/dev-valid", func(c *risego.Context) error {
			return validate.Struct(createUserReq{Username: "a", Email: "bad"})
		})
	})

	// view.*：开发 HTML 错误页包含 request_id、方法/路径/路由、状态码、字段、完整 cause 链并转义。
	res := run(t, app, httptest.NewRequest(http.MethodGet, "/dev-view?x=1", nil))
	if res.StatusCode != http.StatusInternalServerError {
		t.Fatalf("view 错误状态码=%d", res.StatusCode)
	}
	rid := res.Header.Get("X-Request-Id")
	if rid == "" {
		t.Fatal("RequestID 中间件应写入 X-Request-Id")
	}
	if ct := res.Header.Get("Content-Type"); !strings.Contains(ct, "text/html") {
		t.Fatalf("Content-Type=%q", ct)
	}
	body := readAll(t, res)
	for _, want := range []string{
		"view.parse_failed", "模板错误", rid, "Method: GET", "Path: /dev-view",
		"Route: /dev-view", "Status: 500", "Validation fields:", "name", "require", "名称必填",
		"Cause:", "inner db detail", "&lt;script&gt;alert(2)&lt;/script&gt;",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("开发 HTML 错误页缺少 %q: %q", want, body)
		}
	}
	if strings.Contains(body, "<script>alert(2)</script>") {
		t.Fatalf("开发错误页未转义 cause: %q", body)
	}

	// 非 view.*：保持原状态码/code/message/data 包络，JSON 顶层附加 debug。
	res = run(t, app, httptest.NewRequest(http.MethodGet, "/dev-json?y=2", nil))
	if res.StatusCode != http.StatusConflict {
		t.Fatalf("业务错误状态码=%d body=%s", res.StatusCode, readAll(t, res))
	}
	rid2 := res.Header.Get("X-Request-Id")
	body = readAll(t, res)
	m := devBodyMap(t, body)
	if m["code"] != "biz.fail" || m["message"] != "业务失败" {
		t.Fatalf("默认包络字段被改变: %+v", m)
	}
	data, ok := m["data"].(map[string]any)
	if !ok || data["fields"] == nil {
		t.Fatalf("data.fields 应保留: %+v", m)
	}
	debug, ok := m["debug"].(map[string]any)
	if !ok {
		t.Fatalf("开发 JSON 缺少 debug: %+v", m)
	}
	if debug["request_id"] != rid2 || debug["method"] != "GET" || debug["path"] != "/dev-json" ||
		debug["route"] != "/dev-json" || debug["status"] != float64(409) || debug["code"] != "biz.fail" {
		t.Fatalf("debug 请求/状态信息不符: %+v", debug)
	}
	if cause, _ := debug["cause"].(string); !strings.Contains(cause, "sql detail") {
		t.Fatalf("debug.cause 缺少 cause 链: %+v", debug)
	}
	if fs, ok := debug["fields"].([]any); !ok || len(fs) != 1 {
		t.Fatalf("debug.fields 不符: %+v", debug)
	}

	// 验证错误：422 invalid_argument + data.fields 保持，debug 展示 request_id/route/字段。
	res = run(t, app, httptest.NewRequest(http.MethodGet, "/dev-valid", nil))
	if res.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("验证错误状态码=%d body=%s", res.StatusCode, readAll(t, res))
	}
	rid3 := res.Header.Get("X-Request-Id")
	m = devBodyMap(t, readAll(t, res))
	if m["code"] != "invalid_argument" {
		t.Fatalf("验证错误 code=%v", m["code"])
	}
	debug, _ = m["debug"].(map[string]any)
	if debug["request_id"] != rid3 || debug["status"] != float64(422) || debug["code"] != "invalid_argument" ||
		debug["route"] != "/dev-valid" || debug["method"] != "GET" || debug["path"] != "/dev-valid" {
		t.Fatalf("验证错误 debug 不符: %+v", debug)
	}
	if fs, ok := debug["fields"].([]any); !ok || len(fs) != 2 {
		t.Fatalf("验证错误 debug.fields 不符: %+v", debug)
	}
}

// RG20-044：生产默认处理器不泄漏内部 SQL/cause，DevErrorHandler 在流式已 commit 后不覆盖响应。
func TestDefaultErrorHandlerProductionSafetyAndCommittedDevGuard(t *testing.T) {
	prod := risego.New()
	prod.Routes(func(r *risego.Router) {
		r.Get("/prod", func(c *risego.Context) error {
			return errors.New("SQL SELECT password FROM secrets")
		})
	})
	res := run(t, prod, httptest.NewRequest(http.MethodGet, "/prod", nil))
	if res.StatusCode != http.StatusInternalServerError {
		t.Fatalf("生产未知错误状态码=%d", res.StatusCode)
	}
	body := readAll(t, res)
	for _, leak := range []string{"SQL", "SELECT", "password", "secrets", "debug"} {
		if strings.Contains(body, leak) {
			t.Fatalf("生产默认错误响应泄漏 %q: %q", leak, body)
		}
	}
	if !strings.Contains(body, "internal_error") {
		t.Fatalf("生产响应缺少通用错误码: %q", body)
	}

	dev := risego.New(risego.WithErrorHandler(risego.DevErrorHandler{}))
	dev.Routes(func(r *risego.Router) {
		r.Get("/stream", func(c *risego.Context) error {
			return c.Stream("text/plain", func(w io.Writer) error {
				_, err := io.WriteString(w, "streamed")
				_ = c.Error(errs.NewError("view.parse_failed", "late error"))
				return err
			})
		})
	})
	res = run(t, dev, httptest.NewRequest(http.MethodGet, "/stream", nil))
	if res.StatusCode != http.StatusOK || readAll(t, res) != "streamed" {
		t.Fatalf("流式已 commit 响应被 DevErrorHandler 覆盖: status=%d", res.StatusCode)
	}
	if ct := res.Header.Get("Content-Type"); strings.Contains(ct, "text/html") {
		t.Fatalf("流式响应 Content-Type 不应被改写: %q", ct)
	}
}
