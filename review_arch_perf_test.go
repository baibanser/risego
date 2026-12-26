package risego_test

import (
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/auth"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/middleware"
	"github.com/baibanser/risego/v2/tenant"
)

type reviewCtxKey struct{}

type reviewPinger struct{}

func (reviewPinger) Ping(context.Context) error { return nil }

func reviewIssuer(t *testing.T) *auth.TokenIssuer {
	t.Helper()
	iss, err := auth.NewHS256([]byte("01234567890123456789012345678901"), "review")
	if err != nil {
		t.Fatal(err)
	}
	return iss
}

func TestReviewHealthAndMetricsIsolatedFromBusinessChain(t *testing.T) {
	iss := reviewIssuer(t)
	tok, err := iss.Issue("user-1", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	app := risego.New(risego.WithDB(reviewPinger{}))
	app.UseInfrastructure(func(next risego.Handler) risego.Handler {
		return func(c *risego.Context) error {
			c.Response().Header().Set("X-Infra", "1")
			return next(c)
		}
	})
	app.Use(middleware.TokenAuth(iss), middleware.RateLimit(1, time.Minute))
	app.Routes(func(r *risego.Router) {
		r.Get("/api/v1/ping", func(c *risego.Context) error { return c.Success("ok", nil) })
		r.Get("/metrics", func(c *risego.Context) error {
			if c.Header("Authorization") != "Bearer metrics-token-secret" {
				return risego.ErrUnauthorized
			}
			return c.Success("metrics", nil)
		})
	})
	h := app.Handler()
	// 健康检查与 /metrics 多次请求不受业务链 RateLimit/TokenAuth 影响，且基础设施链仍生效。
	for _, path := range []string{"/healthz", "/healthz", "/readyz", "/metrics"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		if path == "/metrics" {
			req.Header.Set("Authorization", "Bearer metrics-token-secret")
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s 应 200（隔离业务全局链），实际 %d %s", path, rec.Code, rec.Body.String())
		}
		if rec.Header().Get("X-Infra") != "1" {
			t.Fatalf("%s 应经过基础设施全局链", path)
		}
	}
	// 业务路由仍受 TokenAuth 与 RateLimit 约束。
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/ping", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("业务路由未认证应 401: %d", rec.Code)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/ping", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("业务路由认证后应 200: %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("业务路由第二次应触发限流 429: %d", rec.Code)
	}
	// /metrics 未带令牌仍由处理器自身返回 401。
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("/metrics 自带鉴权应 401: %d", rec.Code)
	}
}

func TestReviewAbandonCleansEntityHeadersOverRealHTTP(t *testing.T) {
	app := risego.New()
	app.Routes(func(r *risego.Router) {
		r.Get("/fail", func(c *risego.Context) error {
			c.Response().Header().Set("Content-Length", "4")
			c.Response().Header().Set("ETag", `"success-body-v1"`)
			c.Response().Header().Set("Content-Encoding", "gzip")
			_ = c.JSON(map[string]any{"result": "a long success payload"})
			return errs.ErrForbidden
		})
	})
	srv := httptest.NewServer(app.Handler())
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/fail")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, readErr := io.ReadAll(resp.Body)
	if readErr != nil {
		t.Fatalf("读取错误响应失败: %v", readErr)
	}
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("状态码=%d", resp.StatusCode)
	}
	want := `{"code":"forbidden","message":"无权限","data":null}`
	if string(body) != want {
		t.Fatalf("错误包络=%q want %q", string(body), want)
	}
	if resp.Header.Get("ETag") != "" || resp.Header.Get("Content-Encoding") != "" {
		t.Fatalf("实体头残留: ETag=%q Content-Encoding=%q", resp.Header.Get("ETag"), resp.Header.Get("Content-Encoding"))
	}
}

func TestReviewSSENormalizesAndSanitizes(t *testing.T) {
	app := risego.New()
	app.Routes(func(r *risego.Router) {
		r.Get("/sse", func(c *risego.Context) error {
			return c.SSE(func(ev *risego.SSEWriter) error {
				if err := ev.Event("notice", "hello\revent: forged"); err != nil {
					return err
				}
				return ev.Event("notice\n\nevent: forged\ndata: admin", "payload")
			})
		})
	})
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/sse", nil))
	raw := rec.Body.String()
	if strings.Contains(raw, "\r") {
		t.Fatalf("SSE 输出不得含裸 CR: %q", raw)
	}
	if !strings.Contains(raw, "data: hello\ndata: event: forged\n") {
		t.Fatalf("data 裸 CR 应归一为多行 data:；实际 %q", raw)
	}
	eventLines := 0
	for _, line := range strings.Split(raw, "\n") {
		if strings.HasPrefix(line, "event:") {
			eventLines++
		}
	}
	if eventLines != 2 {
		t.Fatalf("两个 Event 调用应只产生两条 event 行（换行已清洗），实际 %d: %q", eventLines, raw)
	}
	if got := strings.Count(raw, "\n\n"); got != 2 {
		t.Fatalf("两个 Event 调用应只产生两个事件块，实际 %d: %q", got, raw)
	}
}

func TestReviewRequestTimeoutRestoresContext(t *testing.T) {
	outerSawErr := error(nil)
	reqHadDeadline := false
	outer := func(next risego.Handler) risego.Handler {
		return func(c *risego.Context) error {
			c.Context = context.WithValue(c.Context, reviewCtxKey{}, "v")
			err := next(c)
			outerSawErr = c.Err()
			return err
		}
	}
	app := risego.New()
	app.Use(outer, middleware.RequestTimeout(2*time.Second))
	app.Routes(func(r *risego.Router) {
		r.Get("/ok", func(c *risego.Context) error {
			_, reqHadDeadline = c.Request().Context().Deadline()
			return c.Success("ok", nil)
		})
	})
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/ok", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d", rec.Code)
	}
	if !reqHadDeadline {
		t.Fatal("Request().Context() 应感知 RequestTimeout deadline")
	}
	if outerSawErr != nil {
		t.Fatalf("next 返回后外层 c.Context 应已恢复，实际 err=%v", outerSawErr)
	}
}

func TestReviewSettersSyncEmbeddedContext(t *testing.T) {
	app := risego.New()
	app.Routes(func(r *risego.Router) {
		r.Get("/ctx", func(c *risego.Context) error {
			c.SetUser(&auth.Principal{ID: 7, Username: "u7", Permissions: []string{"doc.read"}})
			c.SetTenantID(tenant.ID("tenant-a"))
			if auth.CurrentUser(c) == nil || !auth.DefaultPolicy().Can(c, "doc.read") {
				t.Error("SetUser 未同步 auth.WithUser")
			}
			id, err := tenant.Require(c)
			if err != nil || id != "tenant-a" {
				t.Errorf("SetTenantID 未同步 tenant.WithID: %q %v", id, err)
			}
			return c.Success("ok", nil)
		})
	})
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/ctx", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestReviewBodyLimitOrderIndependent(t *testing.T) {
	build := func(preparseFirst bool) http.Handler {
		app := risego.New(risego.WithMaxUpload(4 << 20))
		preparse := func(next risego.Handler) risego.Handler {
			return func(c *risego.Context) error {
				_ = c.Post("pad") // 模拟 CSRF 预解析表单
				return next(c)
			}
		}
		limit := middleware.BodyLimit(64)
		if preparseFirst {
			app.Use(preparse, limit)
		} else {
			app.Use(limit, preparse)
		}
		app.Routes(func(r *risego.Router) {
			r.Post("/submit", func(c *risego.Context) error {
				if err := c.Bind(&struct {
					Pad string `form:"pad"`
				}{}); err != nil {
					return err
				}
				return c.Success("ok", nil)
			})
		})
		return app.Handler()
	}
	form := url.Values{"pad": {strings.Repeat("A", 500)}}.Encode()
	for _, preparseFirst := range []bool{true, false} {
		req := httptest.NewRequest(http.MethodPost, "/submit", strings.NewReader(form))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		build(preparseFirst).ServeHTTP(rec, req)
		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("preparseFirst=%v 应 413，实际 %d %s", preparseFirst, rec.Code, rec.Body.String())
		}
	}
}

func TestReviewCompressCoversMappedJSONErrors(t *testing.T) {
	app := risego.New()
	app.Use(middleware.Compress())
	app.Routes(func(r *risego.Router) {
		r.Get("/err", func(c *risego.Context) error {
			return errs.ErrInvalid.WithMeta("details", strings.Repeat("abc123-", 500))
		})
	})
	req := httptest.NewRequest(http.MethodGet, "/err", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status=%d", rec.Code)
	}
	if rec.Header().Get("Content-Encoding") != "gzip" || rec.Header().Get("Vary") == "" {
		t.Fatalf("错误 JSON 包络应压缩并带 Vary: enc=%q vary=%q", rec.Header().Get("Content-Encoding"), rec.Header().Get("Vary"))
	}
	zr, err := gzip.NewReader(strings.NewReader(rec.Body.String()))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := io.ReadAll(zr)
	if err != nil || !strings.Contains(string(raw), "abc123-") {
		t.Fatalf("解压错误包络失败: %v %s", err, string(raw))
	}
	_ = zr.Close()
}

func TestReviewWhereAndAllowSemantics(t *testing.T) {
	app := risego.New()
	app.Routes(func(r *risego.Router) {
		r.Get("/items/{id}", func(c *risego.Context) error {
			return c.Success("ok", c.Param("id"))
		}, risego.Where("id", `[0-9]+`))
	})
	h := app.Handler()
	if rec := doServeHandler(h, http.MethodGet, "/items/abc"); rec.Code != http.StatusNotFound {
		t.Fatalf("Where 不匹配 GET 应 404: %d", rec.Code)
	}
	if rec := doServeHandler(h, http.MethodPost, "/items/abc"); rec.Code != http.StatusNotFound {
		t.Fatalf("Where 不匹配 POST 应 404: %d", rec.Code)
	}
	rec := doServeHandler(h, http.MethodPost, "/items/123")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST 应 405: %d", rec.Code)
	}
	if allow := rec.Header().Get("Allow"); !strings.Contains(allow, "GET") || !strings.Contains(allow, "HEAD") {
		t.Fatalf("Allow 应含 GET 与自动承接的 HEAD: %q", allow)
	}
}

func doServeHandler(h http.Handler, method, target string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, target, nil))
	return rec
}

func TestReviewStaticRootClosedOnShutdown(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	app := risego.New()
	app.Routes(func(r *risego.Router) { r.Static("/assets", dir) })
	h := app.Handler()
	if rec := doServeHandler(h, http.MethodGet, "/assets/a.txt"); rec.Code != http.StatusOK {
		t.Fatalf("Shutdown 前静态资源应 200: %d", rec.Code)
	}
	if err := app.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	if rec := doServeHandler(h, http.MethodGet, "/assets/a.txt"); rec.Code != http.StatusNotFound {
		t.Fatalf("Shutdown 后 os.Root 应已关闭（静态资源 404）: %d", rec.Code)
	}
}

func TestReviewWithMaxUploadRejectsNonPositive(t *testing.T) {
	for _, n := range []int64{0, -1} {
		func() {
			defer func() {
				if recover() == nil {
					t.Fatalf("WithMaxUpload(%d) 应 panic", n)
				}
			}()
			_ = risego.New(risego.WithMaxUpload(n))
		}()
	}
}
