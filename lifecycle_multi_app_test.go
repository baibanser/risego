package risego

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

// RG20-040：多个 App 实例的全局中间件、路由与生命周期 hook 相互隔离，并发请求/关闭无状态污染。
func TestLifecycleMultipleAppsIsolated(t *testing.T) {
	const n = 4
	apps := make([]*App, n)
	hooks := make([]atomic.Int32, n)
	for i := 0; i < n; i++ {
		idx := i
		app := New()
		app.Use(func(next Handler) Handler {
			return func(c *Context) error {
				c.Response().Header().Set("X-App", strconv.Itoa(idx))
				return next(c)
			}
		})
		app.Routes(func(r *Router) {
			r.Get("/who", func(c *Context) error {
				return c.Success("ok", map[string]any{"app": idx})
			})
		})
		app.OnShutdown(StageClose, fmt.Sprintf("app-%d", idx), func(context.Context) error {
			hooks[idx].Add(1)
			return nil
		})
		apps[i] = app
	}

	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				idx := (g + j) % n
				rec := httptest.NewRecorder()
				apps[idx].Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/who", nil))
				if rec.Code != http.StatusOK {
					t.Errorf("app[%d] /who 状态=%d body=%s", idx, rec.Code, rec.Body.String())
					return
				}
				if got := rec.Header().Get("X-App"); got != strconv.Itoa(idx) {
					t.Errorf("app[%d] 串扰：X-App=%q", idx, got)
					return
				}
				if body := rec.Body.String(); !strings.Contains(body, `"app":`+strconv.Itoa(idx)) {
					t.Errorf("app[%d] 响应串扰：%s", idx, body)
					return
				}
			}
		}(g)
	}
	wg.Wait()

	// 并发关闭：每个 App 只执行自己的 hook，不共享关闭状态/错误结果。
	var swg sync.WaitGroup
	for i := 0; i < n; i++ {
		swg.Add(1)
		go func(idx int) {
			defer swg.Done()
			if err := apps[idx].Shutdown(context.Background()); err != nil {
				t.Errorf("app[%d] Shutdown: %v", idx, err)
			}
			// 重复关闭幂等且只执行一次 hook。
			if err := apps[idx].Shutdown(context.Background()); err != nil {
				t.Errorf("app[%d] 重复 Shutdown: %v", idx, err)
			}
		}(i)
	}
	swg.Wait()
	for i := 0; i < n; i++ {
		if got := hooks[i].Load(); got != 1 {
			t.Fatalf("app[%d] hook 执行次数=%d，期望 1", i, got)
		}
	}
}
