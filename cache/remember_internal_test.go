package cache

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/errs"
)

// simpleStore 包内测试用最小 Store（不依赖 cache/memory，避免包循环）。
type simpleStore struct {
	mu   sync.Mutex
	data map[string][]byte
}

func newSimpleStore() *simpleStore { return &simpleStore{data: map[string][]byte{}} }

func (s *simpleStore) Get(ctx context.Context, key string) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.data[key]
	if !ok {
		return nil, errs.ErrMiss
	}
	return append([]byte(nil), v...), nil
}
func (s *simpleStore) Set(ctx context.Context, key string, val []byte, ttl time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data[key] = append([]byte(nil), val...)
	return nil
}
func (s *simpleStore) Delete(ctx context.Context, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.data, key)
	return nil
}
func (s *simpleStore) Exists(ctx context.Context, key string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.data[key]
	return ok, nil
}
func (s *simpleStore) Incr(ctx context.Context, key string, delta int64) (int64, error) {
	return 0, nil
}
func (s *simpleStore) Expire(ctx context.Context, key string, ttl time.Duration) (bool, error) {
	return false, nil
}

// 首个调用方取消不应毒化其他等待者；全部等待者退出后才取消共享计算 ctx。
func TestRememberFirstCallerCancelDoesNotPoisonWaiter(t *testing.T) {
	store := newSimpleStore()
	key := "iso-cancel"
	started := make(chan struct{})
	release := make(chan struct{})
	var calls int
	fn := func(context.Context) (string, error) {
		calls++
		close(started)
		<-release
		return "ok", nil
	}
	ctx1, cancel1 := context.WithCancel(context.Background())
	defer cancel1()
	type res struct {
		v   string
		err error
	}
	res1 := make(chan res, 1)
	go func() {
		v, err := Remember[string](ctx1, store, key, time.Minute, fn)
		res1 <- res{v, err}
	}()
	<-started

	ctx2 := context.Background()
	res2 := make(chan res, 1)
	go func() {
		v, err := Remember[string](ctx2, store, key, time.Minute, fn)
		res2 <- res{v, err}
	}()
	// 等待第二路加入同一 flight（内部状态在 rememberMu 下保护）
	deadline := time.Now().Add(2 * time.Second)
	flightKey := rememberKey[string](store, key, codecOf(nil))
	for time.Now().Before(deadline) {
		rememberMu.Lock()
		f := rememberFlights[flightKey]
		joined := f != nil && f.waiters >= 2
		rememberMu.Unlock()
		if joined {
			break
		}
		time.Sleep(time.Millisecond)
	}
	cancel1()
	select {
	case r := <-res1:
		if !errors.Is(r.err, context.Canceled) {
			t.Fatalf("首调用方应返回 context.Canceled，实际 %v", r.err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("首调用方取消后未返回")
	}
	close(release)
	select {
	case r := <-res2:
		if r.err != nil || r.v != "ok" {
			t.Fatalf("第二等待者应获得结果: %q %v", r.v, r.err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("第二等待者未返回")
	}
	if calls != 1 {
		t.Fatalf("共享计算应只执行一次: calls=%d", calls)
	}
}

// 全部等待者退出后应取消共享计算 ctx。
func TestRememberAllWaitersCancelCancelsCompute(t *testing.T) {
	store := newSimpleStore()
	key := "iso-cancel-all"
	started := make(chan struct{})
	canceled := make(chan struct{})
	fn := func(ctx context.Context) (string, error) {
		close(started)
		<-ctx.Done()
		close(canceled)
		return "", ctx.Err()
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		_, _ = Remember[string](ctx, store, key, time.Minute, fn)
	}()
	<-started
	cancel()
	select {
	case <-canceled:
	case <-time.After(2 * time.Second):
		t.Fatal("全部等待者退出后共享计算 ctx 应被取消")
	}
}

// 类型断言失败应显式返回错误而不是零值 + nil。
func TestRememberTypeMismatchReturnsError(t *testing.T) {
	store := newSimpleStore()
	key := "iso-mismatch"
	fk := rememberKey[int](store, key, codecOf(nil))
	f := &rememberFlight{done: make(chan struct{})}
	f.val = "wrong-type"
	close(f.done)
	rememberMu.Lock()
	rememberFlights[fk] = f
	rememberMu.Unlock()
	defer func() {
		rememberMu.Lock()
		delete(rememberFlights, fk)
		rememberMu.Unlock()
	}()
	_, err := Remember[int](context.Background(), store, key, time.Minute, func(context.Context) (int, error) {
		return 1, nil
	})
	if !errors.Is(err, errs.ErrInternal) {
		t.Fatalf("类型不匹配应返回 internal_error: %v", err)
	}
}

// 回归 B-24：Remember 正常完成/失败/panic 后共享计算 ctx 必须被取消（不依赖等待者 cancel）。
func TestRememberCancelsComputeContextAfterCompletion(t *testing.T) {
	cases := []struct {
		name string
		fn   func(context.Context) (string, error)
	}{
		{"success", func(c context.Context) (string, error) { return "ok", nil }},
		{"error", func(c context.Context) (string, error) {
			return "", errs.NewError("internal_error", "boom")
		}},
		{"panic", func(c context.Context) (string, error) { panic("boom") }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := newSimpleStore()
			var computeCtx context.Context
			_, _ = Remember[string](context.Background(), store, "cancel-"+tc.name, time.Minute,
				func(c context.Context) (string, error) {
					computeCtx = c
					return tc.fn(c)
				})
			if computeCtx == nil {
				t.Fatal("计算函数未被执行")
			}
			select {
			case <-computeCtx.Done():
			case <-time.After(time.Second):
				t.Fatal("Remember 完成后计算 ctx 未被取消")
			}
		})
	}
}
