package middleware_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/baibanser/risego"
	"github.com/baibanser/risego/errs"
	"github.com/baibanser/risego/middleware"
	"github.com/baibanser/risego/session"
)

// alwaysConflictVersionedStore 始终返回版本冲突的会话存储（F-06 回归用）。
type alwaysConflictVersionedStore struct {
	data *session.Data
}

func (s *alwaysConflictVersionedStore) Load(ctx context.Context, id string) (*session.Data, bool, error) {
	d, _, ok, err := s.LoadVersion(ctx, id)
	return d, ok, err
}

func (s *alwaysConflictVersionedStore) LoadVersion(ctx context.Context, id string) (*session.Data, int64, bool, error) {
	cp := *s.data
	cp.Values = map[string]any{}
	for k, v := range s.data.Values {
		cp.Values[k] = v
	}
	return &cp, 1, true, nil
}

func (s *alwaysConflictVersionedStore) Save(ctx context.Context, id string, d *session.Data) error {
	return errs.ErrConflict
}

func (s *alwaysConflictVersionedStore) SaveVersion(ctx context.Context, id string, d *session.Data, expected int64) (int64, error) {
	return 0, errs.NewError("conflict", "forced conflict", errs.WithStatus(409))
}

func (s *alwaysConflictVersionedStore) Destroy(ctx context.Context, id string) error { return nil }

// F-06：handler 已成功时，会话 CAS 冲突重试耗尽不得把成功响应覆盖为 409。
func TestSessionConflictDoesNotOverrideSuccess(t *testing.T) {
	now := time.Now().UTC()
	store := &alwaysConflictVersionedStore{data: &session.Data{
		Values: map[string]any{"seed": "1"}, CreatedAt: now, LastSeen: now,
	}}
	cfg := session.Config{CookieName: "sid", AllowInsecure: true}
	app := risego.New()
	app.Use(middleware.Session(store, cfg))
	app.Routes(func(r *risego.Router) {
		r.Post("/touch", func(c *risego.Context) error {
			c.Session().Set("k", "v")
			return c.Success("ok", map[string]any{"done": true})
		})
		r.Post("/fail", func(c *risego.Context) error {
			c.Session().Set("k", "v")
			return errs.ErrInvalid
		})
	})

	req := httptest.NewRequest(http.MethodPost, "/touch", nil)
	req.AddCookie(&http.Cookie{Name: "sid", Value: "sess-1"})
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ok"`) {
		t.Fatalf("handler 成功不应被会话冲突覆盖: status=%d body=%s", rec.Code, rec.Body.String())
	}

	// handler 自身失败时仍返回业务错误（不被会话保存错误替换）
	req2 := httptest.NewRequest(http.MethodPost, "/fail", nil)
	req2.AddCookie(&http.Cookie{Name: "sid", Value: "sess-1"})
	rec2 := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusUnprocessableEntity {
		t.Fatalf("handler 错误应保持业务状态码 422: status=%d body=%s", rec2.Code, rec2.Body.String())
	}
}
