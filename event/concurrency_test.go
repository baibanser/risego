package event_test

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/baibanser/risego/v2/event"
)

type cowEvent struct{ N int }

// 回归 P-04：派发期间回调内注册的新监听器不进入当前快照，下次派发生效；
// 并发注册 + 派发在 -race 下安全。
func TestSubscribeDuringDispatchAndConcurrentRace(t *testing.T) {
	bus := event.NewBus()
	var firstCalls, lateCalls atomic.Int64
	var once sync.Once
	event.Subscribe(bus, func(ctx context.Context, e cowEvent) error {
		firstCalls.Add(1)
		once.Do(func() {
			event.Subscribe(bus, func(ctx context.Context, e cowEvent) error {
				lateCalls.Add(1)
				return nil
			})
		})
		return nil
	})
	if err := bus.Dispatch(context.Background(), cowEvent{N: 1}); err != nil {
		t.Fatal(err)
	}
	if firstCalls.Load() != 1 || lateCalls.Load() != 0 {
		t.Fatalf("回调内新注册不应进入当前派发快照: first=%d late=%d", firstCalls.Load(), lateCalls.Load())
	}
	if err := bus.Dispatch(context.Background(), cowEvent{N: 2}); err != nil {
		t.Fatal(err)
	}
	if firstCalls.Load() != 2 || lateCalls.Load() != 1 {
		t.Fatalf("新注册应在后续派发生效: first=%d late=%d", firstCalls.Load(), lateCalls.Load())
	}

	// 并发注册与派发（-race 回归）
	var wg sync.WaitGroup
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 100; i++ {
				event.Subscribe(bus, func(context.Context, cowEvent) error { return nil })
			}
		}()
	}
	for i := 0; i < 100; i++ {
		if err := bus.Dispatch(context.Background(), cowEvent{N: i}); err != nil {
			t.Fatalf("Dispatch: %v", err)
		}
	}
	wg.Wait()
}
