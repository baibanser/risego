package audit_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/audit"
	"github.com/baibanser/risego/v2/auth"
)

type memSink struct{ events []audit.Event }

func (m *memSink) Write(ctx context.Context, e audit.Event) error {
	m.events = append(m.events, e)
	return nil
}

type failSink struct{}

func (failSink) Write(context.Context, audit.Event) error { return errors.New("sink down") }

func newTestApp(sink audit.Sink) *risego.App {
	app := risego.New()
	app.Use(audit.Middleware(sink,
		audit.WithAction(func(c *risego.Context) string { return "user.create" }),
		audit.WithResource(func(c *risego.Context) string { return "user:42" }),
	))
	app.Routes(func(r *risego.Router) {
		r.Post("/api/v1/users", func(c *risego.Context) error {
			c.SetUser(&auth.Principal{ID: 7, Username: "alice"})
			return c.Created("created", map[string]any{"id": 42})
		})
	})
	return app
}

func TestAuditMiddlewareEvent(t *testing.T) {
	sink := &memSink{}
	app := newTestApp(sink)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/users?x=1", strings.NewReader(`{"password":"secret"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if len(sink.events) != 1 {
		t.Fatalf("应记录 1 条审计事件: %+v", sink.events)
	}
	e := sink.events[0]
	if e.Method != http.MethodPost || e.Path != "/api/v1/users" || e.Route != "/api/v1/users" || e.Status != http.StatusCreated {
		t.Fatalf("事件字段不符: %+v", e)
	}
	if e.Action != "user.create" || e.Resource != "user:42" {
		t.Fatalf("自定义 action/resource 未生效: %+v", e)
	}
	if e.UserID != "7" || e.RequestID == "" || e.IP == "" || e.DurationMS < 0 {
		t.Fatalf("主体/请求元数据缺失: %+v", e)
	}
	if strings.Contains(e.Path+e.Action+e.Resource+e.ErrorCode, "password") {
		t.Fatalf("审计事件不得包含请求体敏感信息: %+v", e)
	}
}

func TestAuditSlogSinkAndFailureIsolation(t *testing.T) {
	var buf bytes.Buffer
	slogSink := audit.SlogSink{Logger: slog.New(slog.NewTextHandler(&buf, nil))}
	rec := httptest.NewRecorder()
	newTestApp(slogSink).Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/users", strings.NewReader(`{}`)))
	if !strings.Contains(buf.String(), "msg=audit") || !strings.Contains(buf.String(), "status=201") {
		t.Fatalf("SlogSink 输出不符: %s", buf.String())
	}

	rec2 := httptest.NewRecorder()
	newTestApp(failSink{}).Handler().ServeHTTP(rec2, httptest.NewRequest(http.MethodPost, "/api/v1/users", strings.NewReader(`{}`)))
	if rec2.Code != http.StatusCreated {
		t.Fatalf("审计 sink 失败不应覆盖业务响应: %d", rec2.Code)
	}
}

type idUser struct{ id int64 }

func (u idUser) GetID() int64 { return u.id }

// 覆盖 WithSkip、默认 action、GetID 主体与空用户分支。
func TestAuditOptionsAndDefaults(t *testing.T) {
	sink := &memSink{}
	app := risego.New()
	app.Use(audit.Middleware(sink,
		audit.WithSkip(func(c *risego.Context) bool { return c.Request().URL.Path == "/healthz" }),
	))
	app.Routes(func(r *risego.Router) {
		r.Get("/healthz", func(c *risego.Context) error { return c.Success("ok", nil) })
		r.Get("/u", func(c *risego.Context) error {
			c.SetUser(idUser{id: 9})
			return c.Success("ok", nil)
		})
		r.Get("/anon", func(c *risego.Context) error { return c.Success("ok", nil) })
	})
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if len(sink.events) != 0 {
		t.Fatalf("WithSkip 应跳过审计: %+v", sink.events)
	}
	rec = httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/u", nil))
	if len(sink.events) != 1 || sink.events[0].Action != "/u" || sink.events[0].UserID != "9" {
		t.Fatalf("默认 action/GetID 主体不符: %+v", sink.events)
	}
	rec = httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/anon", nil))
	if len(sink.events) != 2 || sink.events[1].UserID != "" {
		t.Fatalf("匿名主体应为空: %+v", sink.events)
	}
}

// v1.7.9：WithPath 脱敏路径、WithObserver 结果回调、WithAsyncBuffer 异步排队/丢弃。
func TestAuditPathObserverAndAsync(t *testing.T) {
	// 同步 + path 覆盖 + observer ok/error。
	var results []string
	var mu sync.Mutex
	observe := func(r string) { mu.Lock(); results = append(results, r); mu.Unlock() }
	sink := &memSink{}
	app := risego.New()
	app.Use(audit.Middleware(sink,
		audit.WithPath(func(c *risego.Context) string { return "/users/{id}" }),
		audit.WithObserver(observe),
	))
	app.Routes(func(r *risego.Router) {
		r.Get("/users/{id}", func(c *risego.Context) error { return c.Success("ok", nil) })
	})
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/users/123?token=secret", nil))
	if len(sink.events) != 1 || sink.events[0].Path != "/users/{id}" {
		t.Fatalf("WithPath 未生效: %+v", sink.events)
	}
	mu.Lock()
	if len(results) != 1 || results[0] != "ok" {
		t.Fatalf("observer 应记录 ok: %v", results)
	}
	mu.Unlock()

	// 失败 sink → observer error，且不覆盖业务响应。
	failResults := make(chan string, 2)
	failApp := risego.New()
	failApp.Use(audit.Middleware(failSink{}, audit.WithObserver(func(r string) {
		select {
		case failResults <- r:
		default:
		}
	})))
	failApp.Routes(func(r *risego.Router) {
		r.Post("/x", func(c *risego.Context) error { return c.Created("ok", nil) })
	})
	rec2 := httptest.NewRecorder()
	failApp.Handler().ServeHTTP(rec2, httptest.NewRequest(http.MethodPost, "/x", nil))
	if rec2.Code != http.StatusCreated {
		t.Fatalf("sink 失败不应覆盖业务响应: %d", rec2.Code)
	}
	if got := <-failResults; got != "error" {
		t.Fatalf("observer 应记录 error，得到 %q", got)
	}

	// 异步队列：buffer=1，首个事件阻塞 sink，第二个排队，第三个丢弃。
	block := make(chan struct{})
	started := make(chan struct{})
	var once sync.Once
	slow := sinkFunc(func(ctx context.Context, e audit.Event) error {
		once.Do(func() { close(started) })
		<-block
		return nil
	})
	var asyncMu sync.Mutex
	var asyncResults []string
	asyncApp := risego.New()
	asyncApp.Use(audit.Middleware(slow,
		audit.WithAsyncBuffer(1),
		audit.WithObserver(func(r string) {
			asyncMu.Lock()
			asyncResults = append(asyncResults, r)
			asyncMu.Unlock()
		}),
	))
	asyncApp.Routes(func(r *risego.Router) {
		r.Get("/a", func(c *risego.Context) error { return c.Success("ok", nil) })
	})
	doReq := func() {
		rec := httptest.NewRecorder()
		asyncApp.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/a", nil))
	}
	doReq()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("异步 sink 未开始")
	}
	doReq() // 进入 buffer 队列
	doReq() // 队列满丢弃
	close(block)
	deadline := time.Now().Add(time.Second)
	for {
		asyncMu.Lock()
		okCount := 0
		hasDrop := false
		snapshot := append([]string(nil), asyncResults...)
		for _, r := range asyncResults {
			if r == "ok" {
				okCount++
			}
			if r == "dropped" {
				hasDrop = true
			}
		}
		asyncMu.Unlock()
		if hasDrop && okCount >= 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("异步 observer 结果不符: %v", snapshot)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

type sinkFunc func(ctx context.Context, e audit.Event) error

func (f sinkFunc) Write(ctx context.Context, e audit.Event) error { return f(ctx, e) }

type panicSink struct{}

func (panicSink) Write(ctx context.Context, e audit.Event) error { panic("sink boom") }

type syncMemSink struct {
	mu     sync.Mutex
	events []audit.Event
}

func (s *syncMemSink) Write(ctx context.Context, e audit.Event) error {
	s.mu.Lock()
	s.events = append(s.events, e)
	s.mu.Unlock()
	return nil
}

func (s *syncMemSink) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.events)
}

// v1.7.11 P2-02：异步队列在 App Shutdown StageFlush 自动排空；关闭后继续请求安全丢弃不 panic。
func TestAuditAsyncDrainsOnShutdown(t *testing.T) {
	sink := &syncMemSink{}
	app := risego.New()
	app.Use(audit.Middleware(sink, audit.WithAsyncBuffer(8)))
	app.Routes(func(r *risego.Router) {
		r.Get("/a", func(c *risego.Context) error { return c.Success("ok", nil) })
	})
	for i := 0; i < 5; i++ {
		rec := httptest.NewRecorder()
		app.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/a", nil))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := app.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown 应排空审计队列: %v", err)
	}
	if got := sink.count(); got != 5 {
		t.Fatalf("Shutdown 后应写出全部 5 条审计事件，实际 %d", got)
	}
	// 关闭后继续请求不应 panic（事件安全丢弃）
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/a", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("关闭后请求仍应正常响应: %d", rec.Code)
	}
}

// v1.7.11 P2-02：sink panic 被隔离为 error，不终止进程/worker，后续事件继续处理。
func TestAuditSinkPanicIsolated(t *testing.T) {
	results := make(chan string, 4)
	app := risego.New()
	app.Use(audit.Middleware(panicSink{}, audit.WithObserver(func(r string) { results <- r })))
	app.Routes(func(r *risego.Router) {
		r.Get("/p", func(c *risego.Context) error { return c.Created("ok", nil) })
	})
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/p", nil))
	if rec.Code != http.StatusCreated {
		t.Fatalf("sink panic 不应覆盖业务响应: %d", rec.Code)
	}
	if got := <-results; got != "error" {
		t.Fatalf("observer 应收到 error，实际 %q", got)
	}

	asyncResults := make(chan string, 4)
	asyncApp := risego.New()
	asyncApp.Use(audit.Middleware(panicSink{}, audit.WithAsyncBuffer(2),
		audit.WithObserver(func(r string) { asyncResults <- r })))
	asyncApp.Routes(func(r *risego.Router) {
		r.Get("/p", func(c *risego.Context) error { return c.NoContent() })
	})
	for i := 0; i < 2; i++ {
		rec := httptest.NewRecorder()
		asyncApp.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/p", nil))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := asyncApp.Shutdown(ctx); err != nil {
		t.Fatalf("异步 sink panic 后仍应完成排空: %v", err)
	}
	for i := 0; i < 2; i++ {
		select {
		case got := <-asyncResults:
			if got != "error" {
				t.Fatalf("async observer 应收到 error，实际 %q", got)
			}
		case <-time.After(time.Second):
			t.Fatal("异步 worker 应在 sink panic 后继续处理后续事件")
		}
	}
}
