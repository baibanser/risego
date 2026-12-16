package audit_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/baibanser/risego"
	"github.com/baibanser/risego/audit"
	"github.com/baibanser/risego/auth"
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
