package cache_test

import (
	"context"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/cache"
	"github.com/baibanser/risego/v2/cache/memory"
)

// BenchmarkMemoryCacheGet 类型化读取（含 JSON 解码， 总纲 §13.3 口径说明见 docs/performance.md）。
func BenchmarkMemoryCacheGet(b *testing.B) {
	store := memory.New()
	ctx := context.Background()
	key := cache.MustKey("bench", "k")
	_ = cache.Set(ctx, store, key, map[string]any{"v": 1}, time.Minute)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := cache.Get[map[string]any](ctx, store, key); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkMemoryStoreGetRaw 字节级读取（§13.3「Memory Cache Get <300ns」对应口径）。
func BenchmarkMemoryStoreGetRaw(b *testing.B) {
	store := memory.New()
	ctx := context.Background()
	key := cache.MustKey("bench", "raw")
	_ = store.Set(ctx, key, []byte(`{"v":1}`), time.Minute)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := store.Get(ctx, key); err != nil {
			b.Fatal(err)
		}
	}
}
