package risego_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/auth"
	"github.com/baibanser/risego/v2/middleware"
	"github.com/baibanser/risego/v2/schedule"
	"github.com/baibanser/risego/v2/tenant"
)

// COR-01：SetUser/SetTenantID 同步 Request().Context()，且 Trace/RequestTimeout
// 的 restore 不抹掉内层身份与租户（ADR-103）。
func TestReviewCSPIdentitySyncedAndRestored(t *testing.T) {
	var outerErr error
	app := risego.New()
	app.UseInfrastructure(func(next risego.Handler) risego.Handler {
		return func(c *risego.Context) error {
			err := next(c)
			if u := auth.CurrentUser(c); u == nil || u.ID != 7 {
				outerErr = fmt.Errorf("外层观测丢失主体: CurrentUser=%v c.User=%v", u, c.User())
			} else if u2 := auth.CurrentUser(c.Request().Context()); u2 == nil || u2.ID != 7 {
				outerErr = fmt.Errorf("外层 Request().Context() 丢失主体: %v", u2)
			}
			tid, terr := tenant.Require(c)
			if terr != nil || tid != "tenant-a" {
				outerErr = fmt.Errorf("外层观测丢失租户: %q %v (c.TenantID=%q)", tid, terr, c.TenantID())
			}
			return err
		}
	}, middleware.Trace(), middleware.RequestTimeout(5*time.Second))
	app.Use(func(next risego.Handler) risego.Handler {
		return func(c *risego.Context) error {
			c.SetUser(&auth.Principal{ID: 7, Username: "u7", Permissions: []string{"doc.read"}})
			c.SetTenantID("tenant-a")
			return next(c)
		}
	})
	var reqUser *auth.Principal
	var reqTenant tenant.ID
	app.Routes(func(r *risego.Router) {
		r.Get("/probe", func(c *risego.Context) error {
			reqUser = auth.CurrentUser(c.Request().Context())
			reqTenant, _ = tenant.Require(c.Request().Context())
			return c.Success("ok", nil)
		})
	})
	rec := doServeHandler(app.Handler(), http.MethodGet, "/probe")
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d", rec.Code)
	}
	if reqUser == nil || reqUser.ID != 7 || reqTenant != "tenant-a" {
		t.Fatalf("handle 内 Request().Context() 丢失身份/租户: user=%v tenant=%q", reqUser, reqTenant)
	}
	if outerErr != nil {
		t.Fatal(outerErr)
	}
}

// SEC-02：SetUser(nil) 后旧 Principal 权限必须清除，auth.Can 不得继续放行。
func TestReviewCSPSetUserNilClearsStalePrincipal(t *testing.T) {
	app := risego.New()
	app.Routes(func(r *risego.Router) {
		r.Get("/switch", func(c *risego.Context) error {
			c.SetUser(&auth.Principal{ID: 1, Permissions: []string{"admin.delete"}})
			if !auth.Can(c, "admin.delete") {
				t.Fatal("前置：Principal 授权应生效")
			}
			c.SetUser(nil)
			if c.User() != nil || auth.CurrentUser(c) != nil || auth.Can(c, "admin.delete") {
				t.Errorf("SetUser(nil) 后旧权限残留: CurrentUser=%v Can=%v", auth.CurrentUser(c), auth.Can(c, "admin.delete"))
			}
			if auth.CurrentUser(c.Request().Context()) != nil {
				t.Error("SetUser(nil) 未同步清除 Request().Context() 主体")
			}
			// 非 WithContext 自定义主体同样清除旧 Principal
			c.SetUser(&auth.Principal{ID: 2, Permissions: []string{"admin.delete"}})
			c.SetUser("custom-principal")
			if auth.CurrentUser(c) != nil || auth.Can(c, "admin.delete") {
				t.Errorf("切换自定义主体后旧 Principal 残留: %v", auth.CurrentUser(c))
			}
			return c.Success("ok", nil)
		})
	})
	if rec := doServeHandler(app.Handler(), http.MethodGet, "/switch"); rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}

// COR-05：请求体已被预读恰好等于上限时不得误报 413（超限仍 413）。
func TestReviewCSPBodyLimitExactBoundary(t *testing.T) {
	const limit = 512
	build := func(preRead int) http.Handler {
		app := risego.New()
		app.Use(func(next risego.Handler) risego.Handler {
			return func(c *risego.Context) error {
				buf := make([]byte, preRead)
				if _, err := io.ReadFull(c.Request().Body, buf); err != nil {
					return err
				}
				return next(c)
			}
		}, middleware.BodyLimit(limit))
		app.Routes(func(r *risego.Router) {
			r.Post("/upload", func(c *risego.Context) error { return c.Success("ok", nil) })
		})
		return app.Handler()
	}
	req := httptest.NewRequest(http.MethodPost, "/upload", strings.NewReader(strings.Repeat("A", limit)))
	rec := httptest.NewRecorder()
	build(limit).ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("恰好等于上限 %d 字节应 200，实际 %d body=%s", limit, rec.Code, rec.Body.String())
	}
	req2 := httptest.NewRequest(http.MethodPost, "/upload", strings.NewReader(strings.Repeat("A", limit+1)))
	rec2 := httptest.NewRecorder()
	build(limit+1).ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("超过上限应 413，实际 %d", rec2.Code)
	}
}

// MAIN-03：基础设施端点 405 兜底同样只走 infra 链，不被业务全局 TokenAuth 拦成 401。
func TestReviewCSPInfraEndpoint405SkipsBusinessChain(t *testing.T) {
	app := risego.New()
	issuer, err := auth.NewHS256([]byte("01234567890123456789012345678901"), "aud")
	if err != nil {
		t.Fatal(err)
	}
	app.Use(middleware.TokenAuth(issuer))
	app.Routes(func(r *risego.Router) {
		r.Get("/metrics", func(c *risego.Context) error { return c.Success("ok", nil) })
	})
	h := app.Handler()
	if rec := doServeHandler(h, http.MethodGet, "/metrics"); rec.Code != http.StatusOK {
		t.Fatalf("GET /metrics 应跳过业务链 200，实际 %d", rec.Code)
	}
	rec := doServeHandler(h, http.MethodPost, "/metrics")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /metrics 应 405（基础设施链），实际 %d", rec.Code)
	}
	if rec.Header().Get("Allow") == "" {
		t.Fatal("405 响应缺少 Allow 头")
	}
}

// COR-01：restore 保留内层身份的同时，不破坏既有自定义 context value 的恢复。
func TestReviewCSPSetContextRestoreKeepsInnerIdentityAndOuterValue(t *testing.T) {
	type key struct{}
	var gotArtifact any
	app := risego.New()
	app.Use(func(next risego.Handler) risego.Handler {
		return func(c *risego.Context) error {
			c.Context = context.WithValue(c.Context, key{}, "outer")
			err := next(c)
			if v := c.Value(key{}); v != "outer" {
				t.Errorf("restore 后外层 context value 丢失: %v", v)
			}
			if auth.CurrentUser(c) != nil {
				gotArtifact = auth.CurrentUser(c)
			}
			return err
		}
	}, middleware.RequestTimeout(5*time.Second))
	app.Use(func(next risego.Handler) risego.Handler {
		return func(c *risego.Context) error {
			c.SetUser(&auth.Principal{ID: 9, Username: "u9"})
			return next(c)
		}
	})
	app.Routes(func(r *risego.Router) {
		r.Get("/ok", func(c *risego.Context) error { return c.Success("ok", nil) })
	})
	if rec := doServeHandler(app.Handler(), http.MethodGet, "/ok"); rec.Code != http.StatusOK {
		t.Fatalf("status=%d", rec.Code)
	}
	if gotArtifact == nil {
		t.Fatal("restore 后内层 SetUser 身份被抹掉")
	}
}

// COR-02：Runner.Run 的停机硬超时错误经 App.OnShutdown(StageScheduler) hook 返回后
// 进入 App.Shutdown 错误汇总（ADR-103）。
func TestReviewCSPSchedulerErrorAggregatedByAppShutdown(t *testing.T) {
	blocker := make(chan struct{})
	started := make(chan struct{})
	defer close(blocker)
	r := schedule.New().WithTickInterval(5 * time.Millisecond).WithShutdownTimeout(40 * time.Millisecond)
	if err := r.Add(schedule.Task{
		Name: "stubborn", Interval: time.Hour,
		Fn: func(context.Context) error {
			close(started)
			<-blocker
			return nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	app := risego.New(risego.WithShutdownConfig(risego.ShutdownConfig{
		TotalTimeout: 2 * time.Second,
		StageTimeout: map[risego.ShutdownStage]time.Duration{risego.StageScheduler: time.Second},
		HookTimeout:  time.Second,
	}))
	runCtx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- r.Run(runCtx) }()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("任务未启动")
	}
	app.OnShutdown(risego.StageScheduler, "scheduler", func(hctx context.Context) error {
		cancel()
		select {
		case err := <-done:
			return err
		case <-hctx.Done():
			return hctx.Err()
		}
	})
	err := app.Shutdown(context.Background())
	if err == nil || !strings.Contains(err.Error(), "schedule:") {
		t.Fatalf("App.Shutdown 应汇总 Runner.Run 的 timeout 错误，实际: %v", err)
	}
}
