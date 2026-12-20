package risego_test

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/middleware"
)

type bodyLimitPayload struct {
	Name string `json:"name" form:"name" validate:"required"`
}

func bodyLimitApp(opts ...risego.Option) *risego.App {
	app := risego.New(opts...)
	app.Routes(func(r *risego.Router) {
		r.Post("/bind", func(c *risego.Context) error {
			var in bodyLimitPayload
			if err := c.Bind(&in); err != nil {
				return err
			}
			return c.Success("ok", map[string]any{"name": in.Name})
		})
		r.Post("/file", func(c *risego.Context) error {
			if _, err := c.File("file"); err != nil {
				return err
			}
			return c.Success("ok", nil)
		})
		r.Get("/ping", func(c *risego.Context) error { return c.Success("ok", nil) })
	})
	return app
}

func serveApp(app *risego.App, req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)
	return rec
}

// F-05：JSON 请求体超过 WithMaxUpload 返回 413（不再无上限读入内存）。
func TestBodyLimitJSON413(t *testing.T) {
	app := bodyLimitApp(risego.WithMaxUpload(64))
	// 截至上限：len(`{"name":"`)=9 + 53 + len(`"}`)=2 = 64
	body := `{"name":"` + strings.Repeat("a", 53) + `"}`
	if len(body) != 64 {
		t.Fatalf("测试基线长度应为 64: %d", len(body))
	}
	req := httptest.NewRequest(http.MethodPost, "/bind", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if rec := serveApp(app, req); rec.Code != http.StatusOK {
		t.Fatalf("恰好等于上限应通过: %d %s", rec.Code, rec.Body.String())
	}

	// 超限：JSON 值本身超过上限 → 413 payload_too_large
	over := `{"name":"` + strings.Repeat("a", 54) + `"}`
	req2 := httptest.NewRequest(http.MethodPost, "/bind", strings.NewReader(over))
	req2.Header.Set("Content-Type", "application/json")
	rec := serveApp(app, req2)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("JSON 超限应返回 413: %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "payload_too_large") {
		t.Fatalf("错误码应为 payload_too_large: %s", rec.Body.String())
	}
}

// F-05：urlencoded 表单超限同样 413。
func TestBodyLimitForm413(t *testing.T) {
	app := bodyLimitApp(risego.WithMaxUpload(32))
	form := "name=" + strings.Repeat("b", 64)
	req := httptest.NewRequest(http.MethodPost, "/bind", strings.NewReader(form))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := serveApp(app, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("表单超限应返回 413: %d %s", rec.Code, rec.Body.String())
	}
}

// F-05：multipart 上传总大小超过上限返回 413。
func TestBodyLimitMultipartUpload413(t *testing.T) {
	app := bodyLimitApp(risego.WithMaxUpload(512))
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile("file", "big.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fw.Write([]byte(strings.Repeat("x", 2048))); err != nil {
		t.Fatal(err)
	}
	_ = mw.Close()
	if buf.Len() <= 512 {
		t.Fatalf("测试请求体应超限: %d", buf.Len())
	}
	req := httptest.NewRequest(http.MethodPost, "/file", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rec := serveApp(app, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("上传超限应返回 413: %d %s", rec.Code, rec.Body.String())
	}
}

// F-05：默认上限 8MB（无需显式 WithMaxUpload）。
func TestBodyLimitDefault8MB(t *testing.T) {
	app := bodyLimitApp()
	over := `{"name":"` + strings.Repeat("x", 8<<20) + `"}`
	req := httptest.NewRequest(http.MethodPost, "/bind", strings.NewReader(over))
	req.Header.Set("Content-Type", "application/json")
	rec := serveApp(app, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("默认 8MB 上限应返回 413: %d", rec.Code)
	}
}

// F-05：BodyLimit 中间件更小上限与 Bind 组合仍映射 413（不被包成 422）。
func TestBodyLimitMiddlewareWithBind413(t *testing.T) {
	app2 := risego.New(risego.WithMaxUpload(1024))
	app2.Use(middleware.BodyLimit(64))
	app2.Routes(func(r *risego.Router) {
		r.Post("/bind", func(c *risego.Context) error {
			var in bodyLimitPayload
			if err := c.Bind(&in); err != nil {
				return err
			}
			return c.Success("ok", nil)
		})
	})
	body, _ := json.Marshal(bodyLimitPayload{Name: strings.Repeat("y", 200)})
	req := httptest.NewRequest(http.MethodPost, "/bind", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := serveApp(app2, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("BodyLimit+Bind 应返回 413 而非 422: %d %s", rec.Code, rec.Body.String())
	}
}

// GET 无 body 不受请求体上限影响。
func TestBodyLimitGetUnaffected(t *testing.T) {
	app := bodyLimitApp(risego.WithMaxUpload(1))
	req := httptest.NewRequest(http.MethodGet, "/ping", nil)
	rec := serveApp(app, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET 无 body 不应受影响: %d %s", rec.Code, rec.Body.String())
	}
}
