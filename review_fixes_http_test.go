package risego_test

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/baibanser/risego/v2"
)

// 回归 B-17：Download/Static 直写 ServeContent 的状态码（206/304/416）同步到 Response.Status。
func TestDownloadAndStaticStatusRecorded(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "data.bin")
	if err := os.WriteFile(file, []byte(strings.Repeat("a", 128)), 0o644); err != nil {
		t.Fatal(err)
	}
	assetDir := filepath.Join(dir, "assets")
	if err := os.MkdirAll(assetDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(assetDir, "x.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	var observed atomic.Int64
	mw := func(next risego.Handler) risego.Handler {
		return func(c *risego.Context) error {
			err := next(c)
			observed.Store(int64(c.Response().Status()))
			return err
		}
	}
	app := risego.New()
	app.Use(mw)
	app.Routes(func(r *risego.Router) {
		r.Get("/dl", func(c *risego.Context) error { return c.Download(file, "data.bin") })
		r.Static("/assets", assetDir)
	})
	h := app.Handler()
	doReq := func(req *http.Request) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// Range 206
	req := httptest.NewRequest(http.MethodGet, "/dl", nil)
	req.Header.Set("Range", "bytes=0-9")
	rec := doReq(req)
	if rec.Code != http.StatusPartialContent || observed.Load() != http.StatusPartialContent {
		t.Fatalf("Download Range 状态未同步: rec=%d observed=%d", rec.Code, observed.Load())
	}

	// If-Modified-Since → 304
	req = httptest.NewRequest(http.MethodGet, "/dl", nil)
	req.Header.Set("If-Modified-Since", time.Now().Add(time.Hour).UTC().Format(http.TimeFormat))
	rec = doReq(req)
	if rec.Code != http.StatusNotModified || observed.Load() != http.StatusNotModified {
		t.Fatalf("Download 304 状态未同步: rec=%d observed=%d", rec.Code, observed.Load())
	}

	// Static 416
	req = httptest.NewRequest(http.MethodGet, "/assets/x.txt", nil)
	req.Header.Set("Range", "bytes=99999-")
	rec = doReq(req)
	if rec.Code != http.StatusRequestedRangeNotSatisfiable || observed.Load() != http.StatusRequestedRangeNotSatisfiable {
		t.Fatalf("Static 416 状态未同步: rec=%d observed=%d", rec.Code, observed.Load())
	}
}

// noFlushWriter 不实现 http.Flusher，模拟包装型 ResponseWriter。
type noFlushWriter struct {
	header http.Header
	code   int
	buf    bytes.Buffer
}

func (w *noFlushWriter) Header() http.Header { return w.header }
func (w *noFlushWriter) WriteHeader(code int) {
	if w.code == 0 {
		w.code = code
	}
}
func (w *noFlushWriter) Write(p []byte) (int, error) {
	if w.code == 0 {
		w.code = http.StatusOK
	}
	return w.buf.Write(p)
}

// 回归 B-17：SSE 必须在提交响应前校验 Flusher；不支持时走错误映射而非 200 空响应。
func TestSSENonFlusherReturnsErrorBeforeCommit(t *testing.T) {
	app := risego.New()
	app.Routes(func(r *risego.Router) {
		r.Get("/sse", func(c *risego.Context) error {
			return c.SSE(func(ev *risego.SSEWriter) error { return ev.Event("tick", "x") })
		})
	})
	w := &noFlushWriter{header: make(http.Header)}
	app.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/sse", nil))
	if w.code != http.StatusInternalServerError {
		t.Fatalf("非 Flusher Writer 下 SSE 应返回 500 错误映射，got=%d", w.code)
	}
	if strings.Contains(w.buf.String(), "data:") || strings.Contains(w.Header().Get("Content-Type"), "text/event-stream") {
		t.Fatalf("SSE 校验失败不应写事件或 SSE Header: ct=%q body=%q", w.Header().Get("Content-Type"), w.buf.String())
	}
}

// 回归 B-22：WithHealthChecks 拷贝调用方 map，构造后修改/删除原 map 不影响 App。
func TestWithHealthChecksCopiesMap(t *testing.T) {
	checks := map[string]risego.HealthCheck{
		"a": func(context.Context) error { return nil },
	}
	app := risego.New(risego.WithHealthChecks(checks))
	// 构造后向原 map 注入失败项并删除原项：App 内部应仍是 {a: pass} → /readyz 200。
	checks["b"] = func(context.Context) error { return errors.New("b down") }
	delete(checks, "a")
	app.Routes(func(r *risego.Router) {})
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("原 map 修改不应影响已注册检查（应保留 a 且无新增 b）: %d %s", rec.Code, rec.Body.String())
	}
}
