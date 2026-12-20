package routes_test

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/examples/blog-api/app/web/controller"
	"github.com/baibanser/risego/v2/examples/blog-api/routes"
)

// /api/v1 应命中 API 分组索引（或 401 JSON），未知 API 路径应 404，不得回落 Web 首页。
func TestAPIRootAndUnknownDoNotFallbackToWeb(t *testing.T) {
	assets := t.TempDir()
	if err := os.WriteFile(filepath.Join(assets, "style.css"), []byte("body{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	app := risego.New()
	app.Routes(func(r *risego.Router) {
		routes.Register(r, noopMW, nil, nil)
		routes.RegisterWeb(r, assets, (*controller.PostController)(nil))
	})
	h := app.Handler()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"blog-api"`) || strings.Contains(rec.Body.String(), "<!DOCTYPE") {
		t.Fatalf("/api/v1 应返回 API 索引 JSON: %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/unknown", nil))
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), `"code":"not_found"`) {
		t.Fatalf("/api/v1/unknown 应 404 JSON: %d %s", rec.Code, rec.Body.String())
	}
}
