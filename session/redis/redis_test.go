package redis_test

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/baibanser/risego/session"
	redisdrv "github.com/baibanser/risego/session/redis"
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
