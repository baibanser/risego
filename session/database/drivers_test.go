package database_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	cachedatabase "github.com/baibanser/risego/v2/cache/database"
	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/internal/testpg"
	"github.com/baibanser/risego/v2/session"
	sessiondatabase "github.com/baibanser/risego/v2/session/database"
)

func openSessionTestDB(t *testing.T) (context.Context, *database.DB) {
	t.Helper()
	ctx := context.Background()
	pool, err := database.Open(ctx, database.Options{DSN: testpg.DSN(t)})
	if err != nil {
		t.Fatalf("打开测试库失败: %v", err)
	}
	db := database.New(pool)
	t.Cleanup(db.Close)
	return ctx, db
}

// session/database 全生命周期（PostgreSQL）。
func TestSessionDatabaseStore(t *testing.T) {
	ctx, db := openSessionTestDB(t)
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
	ctx, db := openSessionTestDB(t)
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

// v1.7.0（ADR-025）：session/database VersionedStore CAS 语义。
func TestSessionDatabaseSaveVersionCAS(t *testing.T) {
	ctx, db := openSessionTestDB(t)
	s := sessiondatabase.New(db, time.Hour)
	if err := s.Ensure(ctx); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	d := &session.Data{Values: map[string]any{"k": "v1"}, CreatedAt: now, LastSeen: now}
	v, err := s.SaveVersion(ctx, "sess-cas", d, 0)
	if err != nil || v != 1 {
		t.Fatalf("首次 SaveVersion=%d,%v", v, err)
	}
	if _, err := s.SaveVersion(ctx, "sess-cas", d, 0); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("过期版本应 conflict: %v", err)
	}
	d.Values["k"] = "v2"
	v, err = s.SaveVersion(ctx, "sess-cas", d, 1)
	if err != nil || v != 2 {
		t.Fatalf("SaveVersion expected=1 => %d,%v", v, err)
	}
	got, ver, ok, err := s.LoadVersion(ctx, "sess-cas")
	if err != nil || !ok || ver != 2 || got.Values["k"] != "v2" {
		t.Fatalf("LoadVersion: ok=%v ver=%d err=%v data=%v", ok, ver, err, got)
	}
}

// 旧表记录 version=0 时 expected=0 首次版本化写入应成功（CAS 兼容旧数据）。
func TestSessionDatabaseLegacyVersionZero(t *testing.T) {
	ctx, db := openSessionTestDB(t)
	s := sessiondatabase.New(db, time.Hour)
	if err := s.Ensure(ctx); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	d := &session.Data{Values: map[string]any{"old": true}, CreatedAt: now, LastSeen: now}
	raw, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Raw(ctx, `INSERT INTO "rise_sessions" (id, data, created_at, last_seen, version)
VALUES ('legacy-row', $1, $2, $3, 0)`, string(raw), now, now); err != nil {
		t.Fatal(err)
	}
	got, ver, ok, err := s.LoadVersion(ctx, "legacy-row")
	if err != nil || !ok || ver != 0 || got.Values["old"] != true {
		t.Fatalf("legacy LoadVersion: ok=%v ver=%d err=%v", ok, ver, err)
	}
	if v, err := s.SaveVersion(ctx, "legacy-row", got, 0); err != nil || v != 1 {
		t.Fatalf("legacy 首次版本化写入=%d,%v", v, err)
	}
}
