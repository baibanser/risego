package redis_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/session"
	redisdrv "github.com/baibanser/risego/v2/session/redis"
	goredis "github.com/redis/go-redis/v9"
)

func TestRedisStoreRoundTrip(t *testing.T) {
	mr := miniredis.RunT(t)
	client := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	defer func() { _ = client.Close() }()
	store := redisdrv.New(client, time.Hour)
	cfg := session.Config{}.WithDefaults()

	s, err := session.Load(context.Background(), store, cfg, "", time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	s.Set("user_id", int64(7))
	if err := s.Save(context.Background(), httptest.NewRecorder()); err != nil {
		t.Fatal(err)
	}
	loaded, ok, err := store.Load(context.Background(), s.ID())
	if err != nil || !ok {
		t.Fatalf("Redis 读回失败: %v %v", ok, err)
	}
	// JSON 序列化语义：数值读回为 float64（Session.GetInt64 已兼容）
	if v, ok := loaded.Values["user_id"].(float64); !ok || v != 7 {
		t.Fatalf("Redis 读回值不符: %+v", loaded.Values)
	}
	// TTL 已设置
	if mr.TTL("risego:sess:"+s.ID()) <= 0 {
		t.Fatal("Redis 键应设置 TTL")
	}
	// Destroy
	s.Destroy()
	if err := s.Save(context.Background(), httptest.NewRecorder()); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := store.Load(context.Background(), s.ID()); ok {
		t.Fatal("Destroy 后应不可读")
	}
}

// v1.7.0（ADR-025）：Redis VersionedStore Lua CAS 写入。
func TestRedisSaveVersionCAS(t *testing.T) {
	ctx := context.Background()
	mr := miniredis.RunT(t)
	client := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	defer func() { _ = client.Close() }()
	store := redisdrv.New(client, time.Hour)
	now := time.Now().UTC()
	d := &session.Data{Values: map[string]any{"k": "v1"}, CreatedAt: now, LastSeen: now}
	v, err := store.SaveVersion(ctx, "sid-1", d, 0)
	if err != nil || v != 1 {
		t.Fatalf("首次 SaveVersion=%d,%v want 1", v, err)
	}
	if _, err := store.SaveVersion(ctx, "sid-1", d, 0); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("过期版本写入应 conflict: %v", err)
	}
	d.Values["k"] = "v2"
	v, err = store.SaveVersion(ctx, "sid-1", d, 1)
	if err != nil || v != 2 {
		t.Fatalf("SaveVersion expected=1 => %d,%v want 2", v, err)
	}
	got, ver, ok, err := store.LoadVersion(ctx, "sid-1")
	if err != nil || !ok || ver != 2 || got.Values["k"] != "v2" {
		t.Fatalf("LoadVersion: ok=%v ver=%d data=%v err=%v", ok, ver, got, err)
	}
	// 旧数据无版本键：LoadVersion 视为 0，expected=0 可升级写入
	raw, _ := jsonMarshalData(&session.Data{Values: map[string]any{"old": true}, CreatedAt: now, LastSeen: now})
	if err := client.Set(ctx, "risego:sess:legacy", raw, time.Hour).Err(); err != nil {
		t.Fatal(err)
	}
	got2, ver2, ok2, err := store.LoadVersion(ctx, "legacy")
	if err != nil || !ok2 || ver2 != 0 || got2.Values["old"] != true {
		t.Fatalf("legacy LoadVersion: ok=%v ver=%d err=%v", ok2, ver2, err)
	}
	if _, err := store.SaveVersion(ctx, "legacy", got2, 0); err != nil {
		t.Fatalf("legacy 首次版本化写入应成功: %v", err)
	}
}

func jsonMarshalData(d *session.Data) ([]byte, error) {
	type alias session.Data
	return json.Marshal((*alias)(d))
}

// 覆盖 legacy Store.Save（无条件写入）与缺失键读取。
func TestRedisLegacySaveAndMissing(t *testing.T) {
	ctx := context.Background()
	mr := miniredis.RunT(t)
	client := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	defer func() { _ = client.Close() }()
	store := redisdrv.New(client, 0) // ttl<=0 使用默认 24h
	if _, ok, err := store.Load(ctx, "nope"); err != nil || ok {
		t.Fatalf("缺失键 Load: ok=%v err=%v", ok, err)
	}
	now := time.Now().UTC()
	d := &session.Data{Values: map[string]any{"k": "v"}, CreatedAt: now, LastSeen: now}
	if err := store.Save(ctx, "legacy2", d); err != nil {
		t.Fatalf("legacy Save: %v", err)
	}
	got, ver, ok, err := store.LoadVersion(ctx, "legacy2")
	if err != nil || !ok || ver != 1 || got.Values["k"] != "v" {
		t.Fatalf("legacy Save 后 LoadVersion: ok=%v ver=%d err=%v", ok, ver, err)
	}
}

// v1.7.4 P-07：saveVersionLua 同步为 verKey 设置 TTL（避免数据过期后版本键永久残留）；
// LoadVersion 单 Lua 原子返回数据与版本。
func TestRedisVersionKeyTTLAndAtomicLoad(t *testing.T) {
	mr := miniredis.RunT(t)
	client := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	store := redisdrv.New(client, 2*time.Second)
	ctx := context.Background()
	d := &session.Data{Values: map[string]any{"k": "v"}, CreatedAt: time.Now().UTC(), LastSeen: time.Now().UTC()}
	v, err := store.SaveVersion(ctx, "sid-ttl", d, 0)
	if err != nil || v != 1 {
		t.Fatalf("SaveVersion: %d %v", v, err)
	}
	verKey := "risego:sess:sid-ttl:ver"
	if ttl := mr.TTL(verKey); ttl <= 0 {
		t.Fatalf("verKey 应设置与数据键一致的 TTL，实际 %v", ttl)
	}
	got, ver, ok, err := store.LoadVersion(ctx, "sid-ttl")
	if err != nil || !ok || ver != 1 || got.Values["k"] != "v" {
		t.Fatalf("LoadVersion 原子读取不符: %v %d %v %+v", err, ver, ok, got)
	}
}
