package database_test

import (
	"context"
	"errors"
	"testing"
	"time"

	cachedatabase "github.com/baibanser/risego/cache/database"
	"github.com/baibanser/risego/database"
	"github.com/baibanser/risego/database/sqlite"
	"github.com/baibanser/risego/errs"
	"github.com/baibanser/risego/session"
	sessiondatabase "github.com/baibanser/risego/session/database"
)

func sqliteDB(t *testing.T) (context.Context, *database.DB) {
	t.Helper()
	ctx := context.Background()
	db, err := sqlite.Open(t.TempDir() + "/drivers.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return ctx, db
}

// session/database 全生命周期（ADR-010：sqlite 上可测）。
func TestSessionDatabaseStore(t *testing.T) {
	ctx, db := sqliteDB(t)
	s := sessiondatabase.New(db, time.Hour)
	if err := s.Ensure(ctx); err != nil {
		t.Fatal(err)
	}
	d := &session.Data{Values: map[string]any{"uid": int64(42)}, CreatedAt: time.Now().UTC(), LastSeen: time.Now().UTC()}
	if err := s.Save(ctx, "sess-1", d); err != nil {
		t.Fatalf("Save: %v", err)
	}
	loaded, ok, err := s.Load(ctx, "sess-1")
	if err != nil || !ok {
		t.Fatalf("Load: %v %v", err, ok)
	}
	// JSON 往返语义：数字统一 float64（与 session/redis 驱动一致）
	if loaded.Values["uid"] != float64(42) {
		t.Fatalf("值应往返: %+v", loaded)
	}
	if err := s.Destroy(ctx, "sess-1"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.Load(ctx, "sess-1"); ok {
		t.Fatal("Destroy 后不应可见")
	}
}

// cache/database 全生命周期 + TTL 过期惰性删除。
func TestCacheDatabaseStore(t *testing.T) {
	ctx, db := sqliteDB(t)
	s := cachedatabase.New(db)
	if err := s.Ensure(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.Set(ctx, "k1", []byte("v1"), time.Hour); err != nil {
		t.Fatalf("Set: %v", err)
	}
	v, err := s.Get(ctx, "k1")
	if err != nil || string(v) != "v1" {
		t.Fatalf("Get: %v %q", err, v)
	}
	ok, _ := s.Exists(ctx, "k1")
	if !ok {
		t.Fatal("Exists 应 true")
	}
	n, err := s.Incr(ctx, "counter", 3)
	if err != nil || n != 3 {
		t.Fatalf("Incr: %v %d", err, n)
	}
	n, _ = s.Incr(ctx, "counter", 2)
	if n != 5 {
		t.Fatalf("Incr 累计: %d", n)
	}
	if _, err := s.Expire(ctx, "k1", time.Hour); err != nil {
		t.Fatal(err)
	}
	// TTL 过期（写入极短 TTL，等待过期后惰性删除生效）
	if err := s.Set(ctx, "k2", []byte("v2"), 20*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	if _, err := s.Get(ctx, "k2"); !errors.Is(err, errs.ErrMiss) {
		t.Fatalf("过期后应 ErrMiss: %v", err)
	}
	if err := s.Delete(ctx, "k1"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, "k1"); !errors.Is(err, errs.ErrMiss) {
		t.Fatalf("删除后应 ErrMiss: %v", err)
	}
}
