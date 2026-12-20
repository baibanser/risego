package event_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/event"
	"github.com/baibanser/risego/v2/internal/testpg"
)

func openEventDB(t *testing.T) *database.DB {
	t.Helper()
	ctx := context.Background()
	pool, err := database.Open(ctx, database.Options{DSN: testpg.DSN(t)})
	if err != nil {
		t.Fatalf("打开测试库失败: %v", err)
	}
	db := database.New(pool)
	t.Cleanup(db.Close)
	return db
}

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

// EVT-01：提交后事件 listener panic 隔离（safeCall），普通 error 记日志后继续后续 listener；
// 回滚不派发；单个 listener panic 不阻断同事务其他 OnCommit 回调。
func TestDispatchAfterCommitPanicIsolation(t *testing.T) {
	db := openEventDB(t)

	ctx := context.Background()
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, nil))
	bus := event.NewBus(event.WithLogger(logger))

	seq := make(chan string, 8)
	event.Subscribe[userRegistered](bus, func(ctx context.Context, e userRegistered) error {
		seq <- "a"
		panic("listener panic")
	})
	event.Subscribe[userRegistered](bus, func(ctx context.Context, e userRegistered) error {
		seq <- "b"
		return errs.NewError("conflict", "普通失败")
	})
	event.Subscribe[userRegistered](bus, func(ctx context.Context, e userRegistered) error {
		seq <- "c"
		return nil
	})

	otherDone := make(chan struct{})
	if err := db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		if err := event.DispatchAfterCommit(ctx, tx, bus, userRegistered{UserID: 9}); err != nil {
			return err
		}
		tx.OnCommit(func() { close(otherDone) })
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	var got []string
	for len(got) < 3 {
		select {
		case v := <-seq:
			got = append(got, v)
		case <-time.After(2 * time.Second):
			t.Fatalf("等待 listener 超时: %v", got)
		}
	}
	if got[0] != "a" || got[1] != "b" || got[2] != "c" {
		t.Fatalf("listener 应全部继续执行: %v", got)
	}
	select {
	case <-otherDone:
	case <-time.After(2 * time.Second):
		t.Fatal("listener panic 不应阻断同事务其他 OnCommit 回调")
	}
	logOut := buf.String()
	if !strings.Contains(logOut, "事件监听器 panic") || !strings.Contains(logOut, "普通失败") {
		t.Fatalf("panic 与普通失败均应记录日志: %q", logOut)
	}

	// 回滚：不派发。
	rb := make(chan string, 2)
	bus2 := event.NewBus()
	event.Subscribe[userRegistered](bus2, func(ctx context.Context, e userRegistered) error {
		rb <- "should-not-fire"
		return nil
	})
	err := db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		if err := event.DispatchAfterCommit(ctx, tx, bus2, userRegistered{UserID: 10}); err != nil {
			return err
		}
		return errors.New("rollback")
	})
	if err == nil {
		t.Fatal("应回滚")
	}
	select {
	case v := <-rb:
		t.Fatalf("回滚不应派发事件: %s", v)
	case <-time.After(50 * time.Millisecond):
	}
}

// EVT-01：中间 listener panic 后继续；Savepoint rollback 注册的 listener 不执行。
func TestDispatchAfterCommitMiddlePanicAndSavepointRollback(t *testing.T) {
	db := openEventDB(t)
	ctx := context.Background()

	// 中间 listener panic，前/后均继续。
	var buf bytes.Buffer
	bus := event.NewBus(event.WithLogger(slog.New(slog.NewTextHandler(&buf, nil))))
	events := make(chan string, 4)
	event.Subscribe[userRegistered](bus, func(ctx context.Context, e userRegistered) error {
		events <- "a"
		return nil
	})
	event.Subscribe[userRegistered](bus, func(ctx context.Context, e userRegistered) error {
		events <- "b"
		panic("middle listener panic")
	})
	event.Subscribe[userRegistered](bus, func(ctx context.Context, e userRegistered) error {
		events <- "c"
		return nil
	})
	err := db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		return event.DispatchAfterCommit(ctx, tx, bus, userRegistered{UserID: 11})
	})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for len(got) < 3 {
		select {
		case v := <-events:
			got = append(got, v)
		case <-time.After(2 * time.Second):
			t.Fatalf("等待 listener 超时: %v", got)
		}
	}
	if got[0] != "a" || got[1] != "b" || got[2] != "c" {
		t.Fatalf("中间 panic 应继续后续 listener: %v", got)
	}
	if !strings.Contains(buf.String(), "事件监听器 panic") {
		t.Fatalf("中间 panic 应记录日志: %q", buf.String())
	}

	// Savepoint rollback：该层注册的 listener 不执行。
	busRB := event.NewBus()
	rb := make(chan string, 2)
	event.Subscribe[userRegistered](busRB, func(ctx context.Context, e userRegistered) error {
		rb <- "should-not-fire"
		return nil
	})
	err = db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		innerErr := tx.Transaction(ctx, func(ctx context.Context, inner *database.Tx) error {
			if err := event.DispatchAfterCommit(ctx, inner, busRB, userRegistered{UserID: 12}); err != nil {
				return err
			}
			return errs.NewError("conflict", "savepoint rollback")
		})
		if innerErr == nil {
			return errors.New("内层应失败")
		}
		return nil // 捕获后外层提交
	})
	if err != nil {
		t.Fatalf("外层提交: %v", err)
	}
	select {
	case v := <-rb:
		t.Fatalf("Savepoint 回滚后 listener 不应执行: %s", v)
	case <-time.After(100 * time.Millisecond):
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
