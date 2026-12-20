package middleware_test

import (
	"bytes"
	"context"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/event"
	"github.com/baibanser/risego/v2/middleware"
)

// freeAddr 分配本机空闲回环地址：固定端口会与并行测试包（如 e2e 生成的
// 应用）冲突，导致请求被别处的服务截获。
func freeAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("分配空闲端口失败: %v", err)
	}
	addr := l.Addr().String()
	_ = l.Close()
	return addr
}

// S13：开放重定向防护——Redirect 拒绝绝对地址。
func TestRedirectOpenProtection(t *testing.T) {
	app := risego.New()
	app.Routes(func(r *risego.Router) {
		r.Get("/go", func(c *risego.Context) error {
			return c.Redirect(c.Query("to"))
		})
	})
	for _, bad := range []string{
		"https://evil.example.net",
		"http://evil.example.net/x",
		"//evil.example.net/x",
	} {
		req := httptest.NewRequest("GET", "/go?to="+strings.ReplaceAll(bad, ":", "%3A"), nil)
		rec := httptest.NewRecorder()
		app.Handler().ServeHTTP(rec, req)
		if rec.Code == 302 || rec.Code == 301 {
			t.Fatalf("S13: 开放重定向必须拒绝: %q → %d", bad, rec.Code)
		}
	}
	// 相对路径放行
	req := httptest.NewRequest("GET", "/go?to=/safe/relative", nil)
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)
	if rec.Code != 302 {
		t.Fatalf("相对路径应 302: %d", rec.Code)
	}
}

// S15：默认不信任代理——X-Forwarded-For 不影响限流键。
func TestRateLimitIgnoresXFF(t *testing.T) {
	app := risego.New()
	app.Use(middleware.RateLimit(2, time.Minute))
	app.Routes(func(r *risego.Router) {
		r.Get("/x", func(c *risego.Context) error { return c.NoContent() })
	})
	// 同一 RemoteAddr 伪造不同 XFF：仍应同键计数
	for i := 0; i < 2; i++ {
		req := httptest.NewRequest("GET", "/x", nil)
		req.Header.Set("X-Forwarded-For", "9.9.9."+string(rune('0'+i)))
		rec := httptest.NewRecorder()
		app.Handler().ServeHTTP(rec, req)
		if rec.Code != 204 {
			t.Fatalf("前 2 次应通过: %d", rec.Code)
		}
	}
	req := httptest.NewRequest("GET", "/x", nil)
	req.Header.Set("X-Forwarded-For", "8.8.8.8")
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)
	if rec.Code != 429 {
		t.Fatal("S15: 伪造 XFF 不得绕过限流")
	}
}

// S18：访问日志不记录请求体（密码不得出现在日志）。
func TestAccessLogNoBodyLogged(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, nil))
	app := risego.New(risego.WithLogger(logger))
	app.Use(middleware.AccessLog(logger))
	app.Routes(func(r *risego.Router) {
		r.Post("/login", func(c *risego.Context) error {
			var req struct {
				Password string `json:"password"`
			}
			_ = c.Bind(&req)
			return c.Success("ok", nil)
		})
	})
	secret := "super-secret-password-value"
	req := httptest.NewRequest("POST", "/login", strings.NewReader(`{"password":"`+secret+`"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)
	if strings.Contains(buf.String(), secret) {
		t.Fatal("S18: 请求体/密码值不得出现在访问日志")
	}
}

type panicEvent struct{}

// 失败矩阵 #8：事件监听器 panic → 转错误（不扩散、不杀进程）。
func TestEventListenerPanicRecovered(t *testing.T) {
	// 默认总线：panic 转为错误并中断（不杀进程）
	strict := event.NewBus()
	event.Subscribe[panicEvent](strict, func(ctx context.Context, e panicEvent) error {
		panic("boom")
	})
	if err := strict.Dispatch(context.Background(), panicEvent{}); err == nil {
		t.Fatal("默认总线 panic 应转为错误返回")
	}
	// ContinueOnError：panic 转错误后后续监听器继续
	bus := event.NewBus(event.ContinueOnError())
	var ran bool
	event.Subscribe[panicEvent](bus, func(ctx context.Context, e panicEvent) error {
		panic("listener boom")
	})
	event.Subscribe[panicEvent](bus, func(ctx context.Context, e panicEvent) error {
		ran = true
		return nil
	})
	// ContinueOnError：panic 转错误后后续监听器继续（错误被吞，仅记日志）
	err := bus.Dispatch(context.Background(), panicEvent{})
	if err != nil {
		t.Fatalf("ContinueOnError 不应向上返回: %v", err)
	}
	if !ran {
		t.Fatal("ContinueOnError 下后续监听器应继续")
	}
}

// 失败矩阵 #7：优雅停机期间在途请求完成、停机后不再服务。
func TestShutdownInFlightCompletes(t *testing.T) {
	addr := freeAddr(t)
	app := risego.New(risego.WithAddr(addr))
	var inFlight atomic.Int64
	app.Routes(func(r *risego.Router) {
		r.Get("/slow", func(c *risego.Context) error {
			inFlight.Add(1)
			defer inFlight.Add(-1)
			time.Sleep(300 * time.Millisecond)
			return c.Success("done", nil)
		})
	})
	srvDone := make(chan error, 1)
	go func() { srvDone <- app.Run() }()

	// 等待端口就绪（探测请求会立即完成）
	deadline := time.Now().Add(5 * time.Second)
	client := &http.Client{Timeout: 5 * time.Second}
	ready := false
	for time.Now().Before(deadline) {
		r, err := client.Get("http://" + addr + "/slow")
		if err == nil {
			_ = r.Body.Close()
			ready = true
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !ready {
		t.Fatal("服务未就绪")
	}

	// 在途请求（异步发起，handler 内标记 inFlight）
	respCh := make(chan *http.Response, 1)
	errCh := make(chan error, 1)
	go func() {
		r, err := client.Get("http://" + addr + "/slow")
		if err == nil {
			respCh <- r
		} else {
			errCh <- err
			respCh <- nil
		}
	}()
	for time.Now().Before(deadline) && inFlight.Load() <= 0 {
		time.Sleep(10 * time.Millisecond)
	}

	// 在途期间触发优雅停机
	start := time.Now()
	if err := app.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	// 在途请求应已完成（Server.Shutdown 等待 in-flight）
	resp := <-respCh
	select {
	case err := <-errCh:
		t.Fatalf("在途请求失败: %v", err)
	default:
	}
	if resp == nil {
		t.Fatal("在途请求无响应")
	}
	body := readAll2(resp)
	if !strings.Contains(body, "done") {
		t.Fatalf("在途请求应完成: %q", body)
	}
	if elapsed := time.Since(start); elapsed < 200*time.Millisecond {
		t.Fatalf("停机应等待在途请求: %v", elapsed)
	}
	// 停机后新连接失败
	_, err := client.Get("http://" + addr + "/slow")
	if err == nil {
		t.Fatal("停机后不得继续服务")
	}
	// Run 应返回 nil
	select {
	case err := <-srvDone:
		if err != nil {
			t.Fatalf("Run 返回错误: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Run 未退出")
	}
	if inFlight.Load() != 0 {
		t.Fatal("handler 应已执行")
	}
}

func readAll2(res *http.Response) string {
	b := make([]byte, 4096)
	n, _ := res.Body.Read(b)
	_ = res.Body.Close()
	return string(b[:n])
}

// v1.7.3 S-04：Redirect 拒绝任何含反斜杠的目标（含 /\evil.com 变体）。
func TestRedirectRejectsBackslash(t *testing.T) {
	app := risego.New()
	app.Routes(func(r *risego.Router) {
		r.Get("/go", func(c *risego.Context) error { return c.Redirect(c.Query("to")) })
	})
	for _, bad := range []string{`/\evil.example.net`, `/\\evil.example.net`, "/safe\\evil"} {
		req := httptest.NewRequest("GET", "/go?to="+url.QueryEscape(bad), nil)
		rec := httptest.NewRecorder()
		app.Handler().ServeHTTP(rec, req)
		if rec.Code == 302 || rec.Code == 301 {
			t.Fatalf("含反斜杠 Redirect 目标必须拒绝: %q → %d", bad, rec.Code)
		}
	}
}
