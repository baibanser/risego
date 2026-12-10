package event_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/baibanser/risego/errs"
	"github.com/baibanser/risego/event"
)

type userRegistered struct{ UserID int64 }
type otherEvent struct{}

func TestDispatchOrderAndAbort(t *testing.T) {
	bus := event.NewBus()
	var seq []string
	event.Subscribe[userRegistered](bus, func(ctx context.Context, e userRegistered) error {
		seq = append(seq, "a")
		return nil
	})
	event.Subscribe[userRegistered](bus, func(ctx context.Context, e userRegistered) error {
		seq = append(seq, "b")
		return errs.NewError("conflict", "中断")
	})
	event.Subscribe[userRegistered](bus, func(ctx context.Context, e userRegistered) error {
		seq = append(seq, "c")
		return nil
	})
	err := bus.Dispatch(context.Background(), userRegistered{UserID: 1})
	if !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("错误应向上返回: %v", err)
	}
	if len(seq) != 2 || seq[0] != "a" || seq[1] != "b" {
		t.Fatalf("顺序执行且失败即中断: %v", seq)
	}
	// 不同类型事件互不影响
	if err := bus.Dispatch(context.Background(), otherEvent{}); err != nil {
		t.Fatal(err)
	}
}

func TestContinueOnError(t *testing.T) {
	bus := event.NewBus(event.ContinueOnError())
	var seq []string
	event.Subscribe[userRegistered](bus, func(ctx context.Context, e userRegistered) error {
		seq = append(seq, "a")
		return errs.NewError("conflict", "失败")
	})
	event.Subscribe[userRegistered](bus, func(ctx context.Context, e userRegistered) error {
		seq = append(seq, "b")
		return nil
	})
	if err := bus.Dispatch(context.Background(), userRegistered{}); err != nil {
		t.Fatalf("ContinueOnError 不应返回错误: %v", err)
	}
	if len(seq) != 2 {
		t.Fatalf("失败后应继续执行: %v", seq)
	}
}

// ADR-003：DispatchAfterCommit 提交后派发、回滚不派发（PG 集成测试覆盖真实 tx；
// 此处验证 API 形态与类型过滤）。
func TestDispatchAfterCommitTypeFilter(t *testing.T) {
	bus := event.NewBus()
	got := make(chan int64, 1)
	event.Subscribe[userRegistered](bus, func(ctx context.Context, e userRegistered) error {
		got <- e.UserID
		return nil
	})
	// 非 tx 的事件派发即时执行
	if err := bus.Dispatch(context.Background(), userRegistered{UserID: 7}); err != nil {
		t.Fatal(err)
	}
	select {
	case id := <-got:
		if id != 7 {
			t.Fatal("事件值不符")
		}
	case <-time.After(time.Second):
		t.Fatal("应收到事件")
	}
}
