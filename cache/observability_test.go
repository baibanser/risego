package cache_test

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/cache"
	"github.com/baibanser/risego/v2/cache/memory"
	"github.com/baibanser/risego/v2/errs"
)

type fakeTTLStore struct {
	ttls []time.Duration
}

func (f *fakeTTLStore) Get(context.Context, string) ([]byte, error) { return nil, errs.ErrMiss }
func (f *fakeTTLStore) Set(_ context.Context, _ string, _ []byte, ttl time.Duration) error {
	f.ttls = append(f.ttls, ttl)
	return nil
}
func (f *fakeTTLStore) Delete(context.Context, string) error               { return nil }
func (f *fakeTTLStore) Exists(context.Context, string) (bool, error)       { return false, nil }
func (f *fakeTTLStore) Incr(context.Context, string, int64) (int64, error) { return 1, nil }
func (f *fakeTTLStore) Expire(_ context.Context, _ string, ttl time.Duration) (bool, error) {
	f.ttls = append(f.ttls, ttl)
	return true, nil
}

func TestWithJitterValidationAndTTL(t *testing.T) {
	base := &fakeTTLStore{}
	if _, err := cache.WithJitter(nil, 0.1); err == nil {
		t.Fatal("nil store 应报错")
	}
	for _, ratio := range []float64{0, -0.1, 0.6} {
		if _, err := cache.WithJitter(base, ratio); err == nil {
			t.Fatalf("非法 ratio %v 应报错", ratio)
		}
	}
	// 确定性随机源：r=0 → factor=1-ratio；r=1 → factor=1+ratio（边界测试用 0 与 0.999）
	low, err := cache.WithJitter(base, 0.2, cache.WithJitterRand(func() float64 { return 0 }))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := low.Set(ctx, "k", []byte("v"), 10*time.Second); err != nil {
		t.Fatal(err)
	}
	if got := base.ttls[len(base.ttls)-1]; got != 8*time.Second {
		t.Fatalf("ratio=0.2, r=0 期望 TTL 8s，实际 %v", got)
	}
	high, _ := cache.WithJitter(base, 0.2, cache.WithJitterRand(func() float64 { return 1 }))
	if err := high.Set(ctx, "k", []byte("v"), 10*time.Second); err != nil {
		t.Fatal(err)
	}
	if got := base.ttls[len(base.ttls)-1]; got != 12*time.Second {
		t.Fatalf("ratio=0.2, r=1 期望 TTL 12s，实际 %v", got)
	}
	// Forever/非正 TTL 不变
	if err := high.Set(ctx, "k", []byte("v"), cache.Forever); err != nil {
		t.Fatal(err)
	}
	if got := base.ttls[len(base.ttls)-1]; got != cache.Forever {
		t.Fatalf("Forever 不应抖动，实际 %v", got)
	}
	if _, err := high.Expire(ctx, "k", 5*time.Second); err != nil {
		t.Fatal(err)
	}
	if got := base.ttls[len(base.ttls)-1]; got != 6*time.Second {
		t.Fatalf("Expire 也应抖动，期望 6s 实际 %v", got)
	}
}

func TestWithObserver(t *testing.T) {
	base := memory.New()
	type ev struct {
		op   string
		key  string
		hit  bool
		isEr bool
	}
	var events []ev
	obs := cache.ObserverFunc(func(op, key string, hit bool, err error) {
		events = append(events, ev{op, key, hit, err != nil})
	})
	s := cache.WithObserver(base, obs)
	ctx := context.Background()
	if err := cache.Set(ctx, s, "k", "v", time.Minute); err != nil {
		t.Fatal(err)
	}
	if v, err := cache.Get[string](ctx, s, "k"); err != nil || v != "v" {
		t.Fatalf("observed Get: %v %v", v, err)
	}
	if _, err := cache.Get[string](ctx, s, "missing"); err == nil {
		t.Fatal("missing 应返回错误")
	}
	if ok, err := s.Exists(ctx, "k"); err != nil || !ok {
		t.Fatalf("Exists: %v %v", ok, err)
	}
	if err := s.Delete(ctx, "k"); err != nil {
		t.Fatal(err)
	}
	// 断言关键观测事件存在
	want := []struct {
		op, key string
		hit     bool
	}{{"set", "k", false}, {"get", "k", true}, {"get", "missing", false}, {"exists", "k", true}, {"delete", "k", false}}
	for _, w := range want {
		found := false
		for _, e := range events {
			if e.op == w.op && e.key == w.key && e.hit == w.hit {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("缺少观测事件 %+v，实际 %+v", w, events)
		}
	}
	if cache.WithObserver(nil, obs) != nil || cache.WithObserver(base, nil) != base {
		t.Fatal("nil 参数应原样返回")
	}
}

// 数值边界：NaN/Inf 拒绝、随机源 nil、超大 TTL 饱和、因子非法保护。
func TestJitterNumericBounds(t *testing.T) {
	base := &fakeTTLStore{}
	for _, r := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		if _, err := cache.WithJitter(base, r); err == nil {
			t.Fatalf("ratio %v 应拒绝", r)
		}
	}
	j, err := cache.WithJitter(base, 0.5, cache.WithJitterRand(nil))
	if err != nil {
		t.Fatal(err)
	}
	_ = j.Set(context.Background(), "k", nil, time.Duration(math.MaxInt64))
	if base.ttls[len(base.ttls)-1] <= 0 {
		t.Fatalf("超大 TTL 不应溢出为负: %v", base.ttls[len(base.ttls)-1])
	}
	j2, _ := cache.WithJitter(base, 0.5, cache.WithJitterRand(func() float64 { return 1 }))
	_ = j2.Set(context.Background(), "k", nil, time.Duration(math.MaxInt64))
	if base.ttls[len(base.ttls)-1] != time.Duration(math.MaxInt64) {
		t.Fatalf("溢出应饱和为正数: %v", base.ttls[len(base.ttls)-1])
	}
	j3, _ := cache.WithJitter(base, 0.5, cache.WithJitterRand(func() float64 { return -1 }))
	_ = j3.Set(context.Background(), "k", nil, time.Second)
	if base.ttls[len(base.ttls)-1] <= 0 {
		t.Fatal("非法因子应兜底正 TTL")
	}
}
