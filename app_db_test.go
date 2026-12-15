package risego_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/baibanser/risego"
)

type fakePinger struct{ err error }

func (p fakePinger) Ping(ctx context.Context) error { return p.err }

func TestWithDBReadyz(t *testing.T) {
	app := risego.New(risego.WithDB(fakePinger{}))
	app.Routes(func(r *risego.Router) {})
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("WithDB 正常 Ping 应 readyz 200: %d %s", rec.Code, rec.Body.String())
	}

	app2 := risego.New(risego.WithDB(fakePinger{err: errors.New("db down")}))
	app2.Routes(func(r *risego.Router) {})
	rec2 := httptest.NewRecorder()
	app2.Handler().ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if rec2.Code != http.StatusServiceUnavailable {
		t.Fatalf("WithDB Ping 失败应 readyz 503: %d", rec2.Code)
	}
	if !strings.Contains(rec2.Body.String(), "database") {
		t.Fatalf("失败原因应含 database: %s", rec2.Body.String())
	}

	// 自定义同名 health check 优先于内置 database 检查
	app3 := risego.New(
		risego.WithDB(fakePinger{err: errors.New("builtin down")}),
		risego.WithHealthChecks(map[string]risego.HealthCheck{
			"database": func(ctx context.Context) error { return nil },
		}),
	)
	app3.Routes(func(r *risego.Router) {})
	rec3 := httptest.NewRecorder()
	app3.Handler().ServeHTTP(rec3, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if rec3.Code != http.StatusOK {
		t.Fatalf("自定义同名检查应优先: %d %s", rec3.Code, rec3.Body.String())
	}
}
