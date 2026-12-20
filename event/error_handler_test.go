package event_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/event"
)

// ADR-050：DispatchAfterCommit 异步监听失败/panic 可通过 WithErrorHandler 观察，
// 同步 Dispatch 仍返回错误且不调用异步观察器。
func TestAfterCommitErrorHandler(t *testing.T) {
	db := openEventDB(t)
	ctx := context.Background()
	var mu sync.Mutex
	var got []error
	bus := event.NewBus(event.WithErrorHandler(func(_ context.Context, _ any, err error) {
		mu.Lock()
		got = append(got, err)
		mu.Unlock()
	}))
	event.Subscribe[userRegistered](bus, func(ctx context.Context, e userRegistered) error {
		return errs.NewError("conflict", "async listener error")
	})
	event.Subscribe[userRegistered](bus, func(ctx context.Context, e userRegistered) error {
		panic("async listener panic")
	})
	// 同步 Dispatch 只返回错误，不触发异步观察器。
	if err := bus.Dispatch(ctx, userRegistered{UserID: 1}); err == nil {
		t.Fatal("同步 Dispatch 应返回错误")
	}
	if err := db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		return event.DispatchAfterCommit(ctx, tx, bus, userRegistered{UserID: 2})
	}); err != nil {
		t.Fatalf("Transaction: %v", err)
	}
	wctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if err := db.WaitOnCommit(wctx); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		mu.Lock()
		n := len(got)
		mu.Unlock()
		if n >= 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("错误观察器未收到两则失败: %v", got)
		}
		time.Sleep(time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 2 {
		t.Fatalf("同步 Dispatch 不应触发观察器: %v", got)
	}
}

// 错误观察器自身 panic 被隔离，不影响事务提交与后续派发。
func TestAfterCommitErrorHandlerPanicIsolated(t *testing.T) {
	db := openEventDB(t)
	ctx := context.Background()
	bus := event.NewBus(event.WithErrorHandler(func(context.Context, any, error) { panic("observer panic") }))
	event.Subscribe[userRegistered](bus, func(ctx context.Context, e userRegistered) error {
		return errs.NewError("conflict", "listener error")
	})
	event.Subscribe[userRegistered](bus, func(ctx context.Context, e userRegistered) error {
		return nil
	})
	if err := db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		return event.DispatchAfterCommit(ctx, tx, bus, userRegistered{UserID: 3})
	}); err != nil {
		t.Fatalf("Transaction 不应被观察器 panic 影响: %v", err)
	}
	wctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if err := db.WaitOnCommit(wctx); err != nil {
		t.Fatal(err)
	}
}
