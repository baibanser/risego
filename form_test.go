package risego_test

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2"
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

// v1.7.7 P3-3：multipart/form-data 的 Context.Bind/Post 可用（有界解析）。
func TestMultipartBinding(t *testing.T) {
	type input struct {
		Name string `form:"name"`
		Age  int    `form:"age"`
	}
	app := risego.New()
	app.Routes(func(r *risego.Router) {
		r.Post("/mp", func(c *risego.Context) error {
			var in input
			if err := c.Bind(&in); err != nil {
				return err
			}
			return c.Success("ok", map[string]any{"name": in.Name, "age": in.Age, "post": c.Post("name")})
		})
	})
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	_ = w.WriteField("name", "tom")
	_ = w.WriteField("age", "30")
	_ = w.Close()
	req := httptest.NewRequest(http.MethodPost, "/mp", &buf)
	req.Header.Set("Content-Type", w.FormDataContentType())
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("multipart Bind 应成功: %d %s", rec.Code, rec.Body.String())
	}
	for _, want := range []string{`"name":"tom"`, `"age":30`, `"post":"tom"`} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Fatalf("响应缺少 %s: %s", want, rec.Body.String())
		}
	}
}

// v1.7.7 P3-7：QueryInt/ParamInt64 使用严格整数解析，尾随杂质回退默认/0。
func TestStrictIntegerReaders(t *testing.T) {
	app := risego.New()
	app.Routes(func(r *risego.Router) {
		r.Get("/items/{id}", func(c *risego.Context) error {
			return c.Success("ok", map[string]any{
				"page": c.QueryInt("page", 1),
				"id":   c.ParamInt64("id"),
			})
		})
	})
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/items/12abc?page=12xyz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("应 200: %d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `"page":1`) || !strings.Contains(body, `"id":0`) {
		t.Fatalf("尾随杂质应回退默认值/0，不得宽松解析: %s", body)
	}
	rec2 := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, "/items/42?page=3", nil))
	if !strings.Contains(rec2.Body.String(), `"page":3`) || !strings.Contains(rec2.Body.String(), `"id":42`) {
		t.Fatalf("合法整数解析失败: %s", rec2.Body.String())
	}
}
