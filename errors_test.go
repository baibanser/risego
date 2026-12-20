package risego_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/middleware"
)

// TestSentinelReexportIdentity 根包哨兵与 errs 哨兵必须是同一实例
// （re-export 而非拷贝），errors.Is 互通（ADR-001，文档 03 §6）。
func TestSentinelReexportIdentity(t *testing.T) {
	pairs := map[error]error{
		risego.ErrInvalid:      errs.ErrInvalid,
		risego.ErrNotFound:     errs.ErrNotFound,
		risego.ErrUnauthorized: errs.ErrUnauthorized,
		risego.ErrForbidden:    errs.ErrForbidden,
		risego.ErrConflict:     errs.ErrConflict,
		risego.ErrRateLimited:  errs.ErrRateLimited,
		risego.ErrTimeout:      errs.ErrTimeout,
		risego.ErrInternal:     errs.ErrInternal,
	}
	for rootSentinel, errsSentinel := range pairs {
		if rootSentinel != errsSentinel {
			t.Fatalf("%v 与 errs 哨兵不是同一实例", rootSentinel)
		}
		if !errors.Is(rootSentinel, errsSentinel) {
			t.Fatalf("errors.Is(%v, errs 同名哨兵) 不互通", rootSentinel)
		}
	}
}

// TestNewErrorWrapDelegate 根包 NewError/Wrap 委托 errs，行为一致。
func TestNewErrorWrapDelegate(t *testing.T) {
	e := risego.NewError("invalid_argument", "bad", errs.WithStatus(422))
	if e.Code != "invalid_argument" || e.Message != "bad" || e.Status != 422 {
		t.Fatalf("NewError 委托不符: %+v", e)
	}
	w := risego.Wrap(errors.New("io"), "internal_error", "读失败")
	if !errors.Is(w, errs.ErrInternal) {
		t.Fatal("Wrap 未映射 internal_error 哨兵")
	}
	var target *errs.Error
	if !errors.As(w, &target) || target.Message != "读失败" {
		t.Fatal("Wrap 结果类型/消息不符")
	}
}

// v1.7.11 P1-01：数据库超时/取消经 HTTP 错误链必须映射 504/499，而非 500。
func TestHTTPContextErrorMapping(t *testing.T) {
	app := risego.New()
	app.Use(middleware.RequestTimeout(2 * time.Second))
	app.Routes(func(r *risego.Router) {
		r.Get("/timeout", func(c *risego.Context) error {
			return database.WrapError(context.DeadlineExceeded)
		})
		r.Get("/canceled", func(c *risego.Context) error {
			return database.WrapError(context.Canceled)
		})
	})
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/timeout", nil))
	if rec.Code != http.StatusGatewayTimeout {
		t.Fatalf("DB 超时应映射 504，实际 %d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"code":"timeout"`) {
		t.Fatalf("504 包络 code 应为 timeout: %s", rec.Body.String())
	}
	rec2 := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, "/canceled", nil))
	if rec2.Code != 499 || rec2.Body.Len() != 0 {
		t.Fatalf("取消应映射 499 空响应，实际 %d body=%q", rec2.Code, rec2.Body.String())
	}
}

// v1.7.11 P2-05：非法状态码与非法 Redirect code 不 panic、不写出非法状态。
func TestInvalidStatusAndRedirectCode(t *testing.T) {
	app := risego.New()
	app.Routes(func(r *risego.Router) {
		r.Get("/bad-status", func(c *risego.Context) error {
			return errs.NewError("invalid_argument", "bad", errs.WithStatus(0))
		})
		r.Get("/bad-redirect", func(c *risego.Context) error {
			return c.Redirect("/ok", 0)
		})
		r.Get("/redirect", func(c *risego.Context) error {
			return c.Redirect("/ok", http.StatusMovedPermanently)
		})
	})
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/bad-status", nil))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("WithStatus(0) 应回落 500，实际 %d", rec.Code)
	}
	rec2 := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, "/bad-redirect", nil))
	if rec2.Code != http.StatusUnprocessableEntity {
		t.Fatalf("非法 Redirect code 应返回 422 包络，实际 %d", rec2.Code)
	}
	rec3 := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec3, httptest.NewRequest(http.MethodGet, "/redirect", nil))
	if rec3.Code != http.StatusMovedPermanently || rec3.Header().Get("Location") != "/ok" {
		t.Fatalf("合法 3xx Redirect 应保留: %d loc=%q", rec3.Code, rec3.Header().Get("Location"))
	}
}
