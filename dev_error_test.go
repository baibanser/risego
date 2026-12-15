package risego_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/baibanser/risego"
	"github.com/baibanser/risego/errs"
	"github.com/baibanser/risego/view"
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
