package session_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/baibanser/risego/errs"
	"github.com/baibanser/risego/session"
	"github.com/baibanser/risego/session/memory"
)

// noopWriter 捕获 Set-Cookie 的空响应（会话测试用）。
func noopWriter() *httptest.ResponseRecorder { return httptest.NewRecorder() }

func TestMemoryStoreRoundTrip(t *testing.T) {
	store := memory.New()
	cfg := session.Config{}.WithDefaults()
	s, err := session.Load(context.Background(), store, cfg, "", time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	s.Set("user_id", int64(9))
	if err := s.Save(context.Background(), noopWriter()); err != nil {
		t.Fatal(err)
	}
	loaded, ok, err := store.Load(context.Background(), s.ID())
	if err != nil || !ok {
		t.Fatalf("应能读回: %v %v", ok, err)
	}
	if loaded.Values["user_id"] != int64(9) {
		t.Fatalf("值不符: %+v", loaded.Values)
	}
}

func TestDoubleTimeoutS05(t *testing.T) {
	store := memory.New()
	cfg := session.Config{}.WithDefaults()
	now := time.Now().UTC()

	// 建立会话
	s, _ := session.Load(context.Background(), store, cfg, "", now)
	s.Set("k", 1)
	_ = s.Save(context.Background(), noopWriter())
	id := s.ID()

	// 空闲超时：LastSeen 超过 IdleTimeout → 会话失效
	got, err := session.Load(context.Background(), store, cfg, id, now.Add(cfg.IdleTimeout+time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if got.GetInt64("k") != 0 {
		t.Fatal("空闲超时后会话应失效")
	}
	// 绝对超时：CreatedAt 超过 AbsoluteTimeout → 失效（即使 LastSeen 新鲜）
	s2, _ := session.Load(context.Background(), store, cfg, "", now)
	s2.Set("k", 2)
	_ = s2.Save(context.Background(), noopWriter())
	// 手工把 CreatedAt 拨回 25h 前
	d, _, _ := store.Load(context.Background(), s2.ID())
	d.CreatedAt = now.Add(-cfg.AbsoluteTimeout - time.Hour)
	_ = store.Save(context.Background(), s2.ID(), d)
	got2, err := session.Load(context.Background(), store, cfg, s2.ID(), now)
	if err != nil {
		t.Fatal(err)
	}
	if got2.GetInt64("k") != 0 {
		t.Fatal("绝对超时会话应失效（即使活跃）")
	}
}

func TestRegenerateRotatesID(t *testing.T) {
	store := memory.New()
	cfg := session.Config{}.WithDefaults()
	s, _ := session.Load(context.Background(), store, cfg, "", time.Now().UTC())
	s.Set("k", 1)
	_ = s.Save(context.Background(), noopWriter())
	old := s.ID()
	s.Regenerate()
	_ = s.Save(context.Background(), noopWriter())
	if s.ID() == old {
		t.Fatal("Regenerate 必须更换 ID（S05）")
	}
	if _, ok, _ := store.Load(context.Background(), old); ok {
		t.Fatal("旧 ID 必须销毁（S05 固定攻击防护）")
	}
	if _, ok, _ := store.Load(context.Background(), s.ID()); !ok {
		t.Fatal("新 ID 应可读回")
	}
}

func TestCSRFTokenStable(t *testing.T) {
	store := memory.New()
	cfg := session.Config{}.WithDefaults()
	s, _ := session.Load(context.Background(), store, cfg, "", time.Now().UTC())
	t1 := s.CSRFToken()
	if t1 == "" || s.CSRFToken() != t1 {
		t.Fatal("CSRF 令牌应稳定")
	}
}

func TestDestroy(t *testing.T) {
	store := memory.New()
	cfg := session.Config{}.WithDefaults()
	s, _ := session.Load(context.Background(), store, cfg, "", time.Now().UTC())
	s.Set("k", 1)
	_ = s.Save(context.Background(), noopWriter())
	s.Destroy()
	_ = s.Save(context.Background(), noopWriter())
	if _, ok, _ := store.Load(context.Background(), s.ID()); ok {
		t.Fatal("Destroy 后应不可读")
	}
}

// F-06：同一会话并发修改不同字段时，后保存者重读合并重试（保留两者修改），
// 不再把并发正常请求变成 conflict/409。
func TestSessionConcurrentSaveMerges(t *testing.T) {
	ctx := context.Background()
	store := memory.New()
	cfg := session.Config{}.WithDefaults()
	now := time.Now().UTC()

	s0, err := session.Load(ctx, store, cfg, "", now)
	if err != nil {
		t.Fatal(err)
	}
	s0.Set("seed", "1")
	if err := s0.Save(ctx, noopWriter()); err != nil {
		t.Fatal(err)
	}
	id := s0.ID()

	s1, err := session.Load(ctx, store, cfg, id, now)
	if err != nil {
		t.Fatal(err)
	}
	s2, err := session.Load(ctx, store, cfg, id, now)
	if err != nil {
		t.Fatal(err)
	}
	s1.Set("a", "from-1")
	s2.Set("b", "from-2")
	if err := s1.Save(ctx, noopWriter()); err != nil {
		t.Fatalf("首次保存应成功: %v", err)
	}
	if err := s2.Save(ctx, noopWriter()); err != nil {
		t.Fatalf("并发保存应重读合并成功: %v", err)
	}
	loaded, _ := session.Load(ctx, store, cfg, id, now)
	if loaded.GetString("a") != "from-1" || loaded.GetString("b") != "from-2" {
		t.Fatalf("并发合并不应丢失任一方修改: seed=%q a=%q b=%q",
			loaded.GetString("seed"), loaded.GetString("a"), loaded.GetString("b"))
	}
}

// conflictingStore 可编程冲突的 VersionedStore（F-06 测试用）。
type conflictingStore struct {
	mu          sync.Mutex
	data        *session.Data
	ver         int64
	saveCalls   int
	destroyed   []string
	alwaysFail  bool
	failOnce    bool
	reloadedVer int64
}

func (s *conflictingStore) Load(ctx context.Context, id string) (*session.Data, bool, error) {
	d, _, ok, err := s.LoadVersion(ctx, id)
	return d, ok, err
}

func (s *conflictingStore) LoadVersion(ctx context.Context, id string) (*session.Data, int64, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.data == nil {
		return nil, 0, false, nil
	}
	cp := *s.data
	cp.Values = make(map[string]any, len(s.data.Values))
	for k, v := range s.data.Values {
		cp.Values[k] = v
	}
	return &cp, s.ver, true, nil
}

func (s *conflictingStore) Save(ctx context.Context, id string, d *session.Data) error {
	_, err := s.SaveVersion(ctx, id, d, -1)
	return err
}

func (s *conflictingStore) SaveVersion(ctx context.Context, id string, d *session.Data, expected int64) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.saveCalls++
	if s.alwaysFail {
		return 0, errs.NewError("conflict", "forced conflict", errs.WithStatus(409))
	}
	if s.failOnce {
		s.failOnce = false
		// 模拟另一并发请求先写入新键并推进版本
		if s.data == nil {
			s.data = &session.Data{Values: map[string]any{}}
		}
		if s.data.Values == nil {
			s.data.Values = map[string]any{}
		}
		s.data.Values["concurrent"] = "kept"
		s.ver = 2
		return 0, errs.NewError("conflict", "version changed", errs.WithStatus(409))
	}
	if expected >= 0 && expected != s.ver {
		return 0, errs.NewError("conflict", "version changed", errs.WithStatus(409))
	}
	cp := *d
	cp.Values = make(map[string]any, len(d.Values))
	for k, v := range d.Values {
		cp.Values[k] = v
	}
	s.data = &cp
	s.ver++
	return s.ver, nil
}

func (s *conflictingStore) Destroy(ctx context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.destroyed = append(s.destroyed, id)
	return nil
}

func TestSessionConflictMergeAndStatus409(t *testing.T) {
	ctx := context.Background()
	cfg := session.Config{}.WithDefaults()
	now := time.Now().UTC()

	// 1) 冲突一次后重读合并重试成功（保留并发方写入的 concurrent 键）
	st := &conflictingStore{
		data: &session.Data{Values: map[string]any{"base": "1"}, CreatedAt: now, LastSeen: now},
		ver:  1, failOnce: true,
	}
	s, err := session.Load(ctx, st, cfg, "sid-1", now)
	if err != nil {
		t.Fatal(err)
	}
	s.Set("mine", "v")
	if err := s.Save(ctx, noopWriter()); err != nil {
		t.Fatalf("冲突后重试应成功: %v", err)
	}
	got, _, _, _ := st.LoadVersion(ctx, "sid-1")
	if got == nil || got.Values["mine"] != "v" || got.Values["concurrent"] != "kept" || got.Values["base"] != "1" {
		t.Fatalf("合并结果不符: %+v", got)
	}
	if st.saveCalls != 2 {
		t.Fatalf("应恰好重试一次，saveCalls=%d", st.saveCalls)
	}

	// 2) 仅 LastSeen 续期（距上次持久化超阈值，无业务修改）遇冲突忽略，不报错
	st2 := &conflictingStore{
		data: &session.Data{Values: map[string]any{"k": "v"}, CreatedAt: now, LastSeen: now.Add(-2 * time.Minute)},
		ver:  1, alwaysFail: true,
	}
	s2, err := session.Load(ctx, st2, cfg, "sid-2", now)
	if err != nil {
		t.Fatal(err)
	}
	if err := s2.Save(ctx, noopWriter()); err != nil {
		t.Fatalf("仅续期冲突应忽略: %v", err)
	}
	if st2.saveCalls != 1 {
		t.Fatalf("仅续期不应重试: saveCalls=%d", st2.saveCalls)
	}

	// 3) 业务修改持续冲突：返回 conflict 且状态码 409；Regenerate 旧 ID 不提前销毁
	st3 := &conflictingStore{
		data: &session.Data{Values: map[string]any{"k": "v"}, CreatedAt: now, LastSeen: now},
		ver:  1, alwaysFail: true,
	}
	s3, err := session.Load(ctx, st3, cfg, "old-id", now)
	if err != nil {
		t.Fatal(err)
	}
	s3.Set("k", "new")
	s3.Regenerate()
	err = s3.Save(ctx, noopWriter())
	if !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("持续冲突应返回 conflict: %v", err)
	}
	var ee *errs.Error
	if !errors.As(err, &ee) || ee.Status != http.StatusConflict {
		t.Fatalf("冲突错误状态码应为 409: %+v", err)
	}
	if len(st3.destroyed) != 0 {
		t.Fatalf("新会话保存失败不应销毁旧 ID: %v", st3.destroyed)
	}
}

// v1.7.4 P-07：LastSeen 续期节流 + Set-Cookie 仅在新建/Regenerate 时下发。
func TestSessionLastSeenThrottleAndCookie(t *testing.T) {
	ctx := context.Background()
	cfg := session.Config{}.WithDefaults()
	now := time.Now().UTC()

	// 1) 阈值内纯读取：不写存储、不重发 Set-Cookie
	st1 := &conflictingStore{data: &session.Data{Values: map[string]any{"k": "v"}, CreatedAt: now, LastSeen: now}, ver: 1}
	s1, err := session.Load(ctx, st1, cfg, "sid-1", now)
	if err != nil {
		t.Fatal(err)
	}
	rec1 := noopWriter()
	if err := s1.Save(ctx, rec1); err != nil {
		t.Fatal(err)
	}
	if st1.saveCalls != 0 {
		t.Fatalf("阈值内纯读取不应写存储: saveCalls=%d", st1.saveCalls)
	}
	if rec1.Header().Get("Set-Cookie") != "" {
		t.Fatalf("纯读取不应重发 Set-Cookie: %q", rec1.Header().Get("Set-Cookie"))
	}

	// 2) 超过节流阈值：续期写一次 LastSeen，但不重发 Set-Cookie
	st2 := &conflictingStore{data: &session.Data{Values: map[string]any{"k": "v"}, CreatedAt: now, LastSeen: now.Add(-2 * time.Minute)}, ver: 1}
	s2, _ := session.Load(ctx, st2, cfg, "sid-2", now)
	rec2 := noopWriter()
	if err := s2.Save(ctx, rec2); err != nil {
		t.Fatal(err)
	}
	if st2.saveCalls != 1 {
		t.Fatalf("超过阈值应续期写一次: saveCalls=%d", st2.saveCalls)
	}
	if rec2.Header().Get("Set-Cookie") != "" {
		t.Fatalf("已有会话续期不应重发 Set-Cookie: %q", rec2.Header().Get("Set-Cookie"))
	}

	// 3) 已有会话业务修改：立即写存储，不重发 Cookie
	st3 := &conflictingStore{data: &session.Data{Values: map[string]any{"k": "v"}, CreatedAt: now, LastSeen: now}, ver: 1}
	s3, _ := session.Load(ctx, st3, cfg, "sid-3", now)
	s3.Set("new", "x")
	rec3 := noopWriter()
	if err := s3.Save(ctx, rec3); err != nil {
		t.Fatal(err)
	}
	if st3.saveCalls != 1 {
		t.Fatalf("业务修改应立即保存: saveCalls=%d", st3.saveCalls)
	}
	if rec3.Header().Get("Set-Cookie") != "" {
		t.Fatalf("已有会话修改不应重发 Set-Cookie: %q", rec3.Header().Get("Set-Cookie"))
	}

	// 4) 新建会话：下发 Set-Cookie
	st4 := &conflictingStore{}
	s4, _ := session.Load(ctx, st4, cfg, "", now)
	s4.Set("k", "v")
	rec4 := noopWriter()
	if err := s4.Save(ctx, rec4); err != nil {
		t.Fatal(err)
	}
	if rec4.Header().Get("Set-Cookie") == "" {
		t.Fatal("新建会话应下发 Set-Cookie")
	}

	// 5) Regenerate：下发新 Cookie 并销毁旧 ID
	st5 := &conflictingStore{data: &session.Data{Values: map[string]any{"k": "v"}, CreatedAt: now, LastSeen: now}, ver: 1}
	s5, _ := session.Load(ctx, st5, cfg, "old-sid", now)
	s5.Regenerate()
	rec5 := noopWriter()
	if err := s5.Save(ctx, rec5); err != nil {
		t.Fatal(err)
	}
	if rec5.Header().Get("Set-Cookie") == "" {
		t.Fatal("Regenerate 应下发新 Cookie")
	}
	foundOld := false
	for _, id := range st5.destroyed {
		if id == "old-sid" {
			foundOld = true
		}
	}
	if !foundOld {
		t.Fatalf("Regenerate 应销毁旧 ID: %v", st5.destroyed)
	}
}
