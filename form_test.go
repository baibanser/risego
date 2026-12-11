package risego_test

import (
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/baibanser/risego"
)

// form.go：POST form 解析（Post/PostInt64/PostBool）。
func TestFormParsing(t *testing.T) {
	app := risego.New()
	app.Routes(func(r *risego.Router) {
		r.Post("/form", func(c *risego.Context) error {
			return c.Success("ok", map[string]any{
				"name":  c.Post("name"),
				"age":   c.PostInt64("age"),
				"page":  c.PostInt64("page"), // 非数字 → 0
				"empty": c.Post("missing"),   // 缺失 → ""
			})
		})
	})

	form := url.Values{}
	form.Set("name", "tom")
	form.Set("age", "42")
	form.Set("page", "abc")
	req := httptest.NewRequest("POST", "/form", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("form 提交应 200: %d %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{`"name":"tom"`, `"age":42`, `"page":0`, `"empty":""`} {
		if !strings.Contains(body, want) {
			t.Fatalf("form 解析缺 %s: %s", want, body)
		}
	}
}
