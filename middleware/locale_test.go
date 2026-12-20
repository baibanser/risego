package middleware_test

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/middleware"
)

// Locale：Accept-Language 解析 → ctx.Locale()；无会话时不 panic。
func TestLocale(t *testing.T) {
	app := risego.New()
	app.Use(middleware.Locale())
	app.Routes(func(r *risego.Router) {
		r.Get("/loc", func(c *risego.Context) error {
			return c.Success("ok", map[string]string{"locale": c.Locale()})
		})
	})

	do := func(t *testing.T, accept string) (int, string) {
		req := httptest.NewRequest("GET", "/loc", nil)
		if accept != "" {
			req.Header.Set("Accept-Language", accept)
		}
		rec := httptest.NewRecorder()
		app.Handler().ServeHTTP(rec, req)
		var body struct {
			Data map[string]string `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("响应解析失败: %v (%s)", err, rec.Body.String())
		}
		return rec.Code, body.Data["locale"]
	}

	code, locale := do(t, "en-US,en;q=0.9")
	if code != 200 || locale != "en_US" {
		t.Fatalf("Accept-Language 应解析为 en_US: %d %q", code, locale)
	}
	_, locale = do(t, "zh-CN,zh;q=0.9")
	if locale != "zh_CN" {
		t.Fatalf("zh-CN 应解析: %q", locale)
	}
	_, locale = do(t, "")
	if locale != "zh-CN" {
		t.Fatalf("空头应默认 zh-CN: %q", locale)
	}
}
