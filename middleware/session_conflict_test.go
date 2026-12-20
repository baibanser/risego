package middleware_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/middleware"
	"github.com/baibanser/risego/v2/session"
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

// v1.7.7 P2-12：业务数据变更且 CAS 冲突重试耗尽默认返回明确 conflict（409），
// 不再静默丢失会话更新；IgnoreSaveConflict 可显式降级回保留成功响应；handler
// 自身业务错误仍优先于会话保存错误。
func TestSessionConflictDoesNotOverrideSuccess(t *testing.T) {
	now := time.Now().UTC()
	store := &alwaysConflictVersionedStore{data: &session.Data{
		Values: map[string]any{"seed": "1"}, CreatedAt: now, LastSeen: now,
	}}
	cfg := session.Config{CookieName: "sid", AllowInsecure: true}
	newApp := func(cfg session.Config) *risego.App {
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
		return app
	}

	req := httptest.NewRequest(http.MethodPost, "/touch", nil)
	req.AddCookie(&http.Cookie{Name: "sid", Value: "sess-1"})
	rec := httptest.NewRecorder()
	newApp(cfg).Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"conflict"`) {
		t.Fatalf("数据变更冲突默认应返回 409 conflict: status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 显式降级：保留成功响应
	cfgIgnore := cfg
	cfgIgnore.IgnoreSaveConflict = true
	reqIgnore := httptest.NewRequest(http.MethodPost, "/touch", nil)
	reqIgnore.AddCookie(&http.Cookie{Name: "sid", Value: "sess-1"})
	recIgnore := httptest.NewRecorder()
	newApp(cfgIgnore).Handler().ServeHTTP(recIgnore, reqIgnore)
	if recIgnore.Code != http.StatusOK || !strings.Contains(recIgnore.Body.String(), `"ok"`) {
		t.Fatalf("IgnoreSaveConflict 应保留成功响应: status=%d body=%s", recIgnore.Code, recIgnore.Body.String())
	}

	// handler 自身失败时仍返回业务错误（不被会话保存错误替换）
	req2 := httptest.NewRequest(http.MethodPost, "/fail", nil)
	req2.AddCookie(&http.Cookie{Name: "sid", Value: "sess-1"})
	rec2 := httptest.NewRecorder()
	newApp(cfg).Handler().ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusUnprocessableEntity {
		t.Fatalf("handler 错误应保持业务状态码 422: status=%d body=%s", rec2.Code, rec2.Body.String())
	}
}
