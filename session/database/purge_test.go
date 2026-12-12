package database_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/baibanser/risego/errs"
	"github.com/baibanser/risego/session"
	sessiondatabase "github.com/baibanser/risego/session/database"
)

// seedSession 写入一条指定时间戳的会话记录（Save 直接落库 CreatedAt/LastSeen）。
func seedSession(t *testing.T, ctx context.Context, s *sessiondatabase.Store, id string, createdAt, lastSeen time.Time) {
	t.Helper()
	d := session.Data{Values: map[string]any{"id": id}, CreatedAt: createdAt, LastSeen: lastSeen}
	if err := s.Save(ctx, id, &d); err != nil {
		t.Fatalf("Save %s: %v", id, err)
	}
}

// TestPurgeRemovesExpiredRows Q11：双超时条件清理，未过期行保留。
func TestPurgeRemovesExpiredRows(t *testing.T) {
	ctx, db := sqliteDB(t)
	s := sessiondatabase.New(db, 0)
	if err := s.Ensure(ctx); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	seedSession(t, ctx, s, "fresh", now, now)
	seedSession(t, ctx, s, "idle-out", now.Add(-2*time.Hour), now.Add(-2*time.Hour)) // 空闲超时
	seedSession(t, ctx, s, "absolute-out", now.Add(-72*time.Hour), now)              // 绝对超时
	n, err := s.Purge(ctx, time.Hour, 24*time.Hour)
	if err != nil {
		t.Fatalf("Purge: %v", err)
	}
	if n != 2 {
		t.Fatalf("Purge 删除 %d 行, want 2", n)
	}
	if _, ok, _ := s.Load(ctx, "fresh"); !ok {
		t.Fatal("未过期行不应被清理")
	}
	for _, id := range []string{"idle-out", "absolute-out"} {
		if _, ok, _ := s.Load(ctx, id); ok {
			t.Fatalf("%s 应被清理", id)
		}
	}
}

// TestPurgeTTLFallback Q11：idle/absolute 均为 0 时以构造 ttl 作为 idle 阈值
// （ttl 参数自此生效，修复前全仓零读取点）。
func TestPurgeTTLFallback(t *testing.T) {
	ctx, db := sqliteDB(t)
	s := sessiondatabase.New(db, time.Hour)
	if err := s.Ensure(ctx); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	seedSession(t, ctx, s, "stale", now, now.Add(-2*time.Hour))
	seedSession(t, ctx, s, "fresh", now, now)
	n, err := s.Purge(ctx, 0, 0)
	if err != nil {
		t.Fatalf("Purge: %v", err)
	}
	if n != 1 {
		t.Fatalf("ttl 兜底清理 %d 行, want 1", n)
	}
}

// TestPurgeRequiresThreshold 无 ttl 且无显式阈值 → invalid_argument。
func TestPurgeRequiresThreshold(t *testing.T) {
	ctx, db := sqliteDB(t)
	s := sessiondatabase.New(db, 0)
	if err := s.Ensure(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Purge(ctx, 0, 0); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("无可用阈值应报 ErrInvalid: %v", err)
	}
}
