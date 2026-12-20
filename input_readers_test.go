package risego_test

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2"
)

func strictReadersTestApp() *risego.App {
	app := risego.New(risego.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))))
	app.Routes(func(r *risego.Router) {
		r.Get("/items/{id}", func(c *risego.Context) error {
			id, err := c.ParamInt64E("id")
			if err != nil {
				return err
			}
			return c.Success("ok", map[string]any{"id": id})
		})
		r.Post("/num", func(c *risego.Context) error {
			n, err := c.PostInt64E("n")
			if err != nil {
				return err
			}
			return c.Success("ok", map[string]any{"n": n})
		})
		r.Post("/legacy", func(c *risego.Context) error {
			return c.Success("ok", map[string]any{"n": c.PostInt64("n")})
		})
	})
	return app
}

func doJSONReq(app *risego.App, method, target, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)
	return rec
}

func TestStrictInputReadersParamAndPost(t *testing.T) {
	app := strictReadersTestApp()

	rec := doJSONReq(app, http.MethodGet, "/items/42", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"id":42`) {
		t.Fatalf("合法路径参数应解析: status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = doJSONReq(app, http.MethodGet, "/items/12abc", "")
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `"code":"invalid_argument"`) {
		t.Fatalf("非法路径参数应 422 invalid_argument: status=%d body=%s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "strconv") || strings.Contains(rec.Body.String(), "invalid syntax") {
		t.Fatalf("响应不得泄漏底层解析 cause: %s", rec.Body.String())
	}

	cases := []struct {
		name       string
		body       string
		wantStatus int
		wantSubstr string
	}{
		{"valid-int", `{"n":42}`, http.StatusOK, `"n":42`},
		{"valid-string-int", `{"n":"-7"}`, http.StatusOK, `"n":-7`},
		{"fractional", `{"n":1.5}`, http.StatusUnprocessableEntity, `"code":"invalid_argument"`},
		{"too-large", `{"n":1e20}`, http.StatusUnprocessableEntity, `"code":"invalid_argument"`},
		{"missing", `{}`, http.StatusUnprocessableEntity, `"code":"invalid_argument"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := doJSONReq(app, http.MethodPost, "/num", tc.body)
			if rec.Code != tc.wantStatus || !strings.Contains(rec.Body.String(), tc.wantSubstr) {
				t.Fatalf("status=%d body=%s, want %d containing %q", rec.Code, rec.Body.String(), tc.wantStatus, tc.wantSubstr)
			}
		})
	}

	// PostInt64 保持宽松返回 0 的兼容语义：小数不再截断失真。
	rec = doJSONReq(app, http.MethodPost, "/legacy", `{"n":1.5}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"n":0`) {
		t.Fatalf("旧 PostInt64 对小数应回退 0: status=%d body=%s", rec.Code, rec.Body.String())
	}
}
