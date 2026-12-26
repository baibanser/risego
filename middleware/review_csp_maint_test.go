package middleware_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/middleware"
)

// MAIN-04：206 Partial Content 不压缩（Content-Range 与压缩实体不匹配），
// 且 Vary 不重复追加 Accept-Encoding（ADR-103）。
func TestReviewCSPCompressSkips206AndDedupesVary(t *testing.T) {
	app := risego.New()
	app.Use(middleware.Compress())
	app.Routes(func(r *risego.Router) {
		r.Get("/range", func(c *risego.Context) error {
			return errs.NewError("partial", "range", errs.WithStatus(http.StatusPartialContent))
		})
		r.Get("/vary", func(c *risego.Context) error {
			c.Response().Header().Set("Vary", "Accept-Encoding")
			return c.Success("ok", strings.Repeat("x", 1024))
		})
	})
	call := func(target string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		req.Header.Set("Accept-Encoding", "gzip")
		rec := httptest.NewRecorder()
		app.Handler().ServeHTTP(rec, req)
		return rec
	}
	rec := call("/range")
	if rec.Code != http.StatusPartialContent {
		t.Fatalf("status=%d", rec.Code)
	}
	if enc := rec.Header().Get("Content-Encoding"); enc != "" {
		t.Fatalf("206 响应不应压缩，实际 Content-Encoding=%q", enc)
	}
	vrec := call("/vary")
	if vrec.Code != http.StatusOK {
		t.Fatalf("status=%d", vrec.Code)
	}
	if got := vrec.Header().Values("Vary"); len(got) != 1 {
		t.Fatalf("Vary 不应重复: %v", got)
	} else if !strings.EqualFold(strings.TrimSpace(got[0]), "Accept-Encoding") {
		t.Fatalf("Vary 应保持单一 Accept-Encoding: %v", got)
	}
}
