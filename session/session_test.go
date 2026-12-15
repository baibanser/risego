package session_test

import (
	"context"
	"errors"
	"net/http/httptest"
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

// v1.7.0（ADR-025）：同一会话并发修改不同字段，后保存者版本冲突（不静默丢失更新）。
func TestSessionLostUpdateReturnsConflict(t *testing.T) {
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
	if err := s2.Save(ctx, noopWriter()); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("并发保存应返回 conflict: %v", err)
	}
	loaded, _ := session.Load(ctx, store, cfg, id, now)
	if loaded.GetString("a") != "from-1" || loaded.GetString("b") != "" {
		t.Fatalf("冲突保存不应覆盖已提交修改: a=%q b=%q", loaded.GetString("a"), loaded.GetString("b"))
	}
}
