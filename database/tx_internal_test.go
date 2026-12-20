package database

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/errs"
)

// releaseFailQuerier 在 RELEASE SAVEPOINT 时返回错误，验证 release 失败不合并回调。
type releaseFailQuerier struct{}

func (releaseFailQuerier) Query(context.Context, string, ...any) (Rows, error) {
	return nil, errors.New("unexpected query")
}

func (releaseFailQuerier) Exec(_ context.Context, sql string, _ ...any) (Result, error) {
	if strings.HasPrefix(sql, "RELEASE SAVEPOINT") {
		return nil, errors.New("release failed")
	}
	return commandTagResult{}, nil
}

// TX-02：Savepoint RELEASE 失败时，该层 OnCommit 回调不得合并到外层。
func TestTxNestedSavepointReleaseFailureDiscardsCallbacks(t *testing.T) {
	ctx := context.Background()
	tx := &Tx{q: releaseFailQuerier{}, depth: 1, logger: slog.Default()}
	outerFired := make(chan struct{})
	innerFired := make(chan struct{})
	tx.OnCommit(func() { close(outerFired) })

	err := tx.Transaction(ctx, func(ctx context.Context, inner *Tx) error {
		inner.OnCommit(func() { close(innerFired) })
		return nil
	})
	if err == nil {
		t.Fatal("RELEASE SAVEPOINT 失败应返回错误")
	}
	// 模拟根事务提交：只应执行根层（外层）回调。
	tx.fireOnCommit()
	select {
	case <-outerFired:
	case <-time.After(2 * time.Second):
		t.Fatal("外层回调应执行")
	}
	select {
	case <-innerFired:
		t.Fatal("RELEASE 失败的内层回调不得执行")
	default:
	}
}

// cleanupFailQuerier 在指定 SQL 前缀上返回错误，用于注入 savepoint 清理失败。
type cleanupFailQuerier struct {
	failOn string
}

func (q cleanupFailQuerier) Query(context.Context, string, ...any) (Rows, error) {
	return nil, errors.New("unexpected query")
}

func (q cleanupFailQuerier) Exec(_ context.Context, sql string, _ ...any) (Result, error) {
	if q.failOn != "" && strings.HasPrefix(sql, q.failOn) {
		return nil, errors.New("injected failure: " + q.failOn)
	}
	return commandTagResult{}, nil
}

// 嵌套事务清理失败（ROLLBACK TO / RELEASE / SAVEPOINT 创建）必须保留原始错误为 cause，
// 并将根事务标记为 broken，阻止外层继续提交。
func TestTxNestedSavepointCleanupFailureMarksBroken(t *testing.T) {
	ctx := context.Background()
	innerErr := errs.NewError("conflict", "内层业务失败")
	cases := []struct {
		name   string
		failOn string
	}{
		{"rollback-to-failure", "ROLLBACK TO SAVEPOINT"},
		{"release-failure", "RELEASE SAVEPOINT"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tx := &Tx{q: cleanupFailQuerier{failOn: tc.failOn}, depth: 1, logger: slog.Default()}
			state := &txState{}
			runCtx := context.WithValue(ctx, txStateKey{}, state)
			err := tx.Transaction(runCtx, func(context.Context, *Tx) error { return innerErr })
			if err == nil {
				t.Fatal("清理失败应返回错误")
			}
			var appErr *errs.Error
			if !errors.As(err, &appErr) || appErr.Code != "internal_error" {
				t.Fatalf("顶层应包装为 internal_error: %v", err)
			}
			if !errors.Is(err, innerErr) {
				t.Fatalf("错误链应保留原始业务错误: %v", err)
			}
			broken := state.broken
			if broken == nil {
				t.Fatal("清理失败必须标记根事务 broken")
			}
			if !errors.Is(broken, innerErr) {
				t.Fatalf("broken 原因应保留原始错误: %v", broken)
			}
			// 后续嵌套事务应直接拒绝，不再执行 SAVEPOINT。
			if err2 := tx.Transaction(runCtx, func(context.Context, *Tx) error { return nil }); err2 == nil {
				t.Fatal("broken 事务应拒绝后续嵌套事务")
			}
		})
	}
}

// SAVEPOINT 创建失败同样视为事务不再可信：返回错误并标记根事务 broken。
func TestTxSavepointCreateFailureMarksBroken(t *testing.T) {
	ctx := context.Background()
	tx := &Tx{q: cleanupFailQuerier{failOn: "SAVEPOINT "}, depth: 1, logger: slog.Default()}
	state := &txState{}
	runCtx := context.WithValue(ctx, txStateKey{}, state)
	err := tx.Transaction(runCtx, func(context.Context, *Tx) error { return nil })
	if err == nil {
		t.Fatal("SAVEPOINT 创建失败应返回错误")
	}
	if state.broken == nil {
		t.Fatal("SAVEPOINT 创建失败必须标记根事务 broken")
	}
}

// 序列化冲突/死锁：清理完成后返回原错误（保留 db.deadlock 供 WithRetry 识别），
// 同时标记根事务 broken，外层捕获后也不能提交。
func TestTxNestedSerializationFailureMarksBroken(t *testing.T) {
	ctx := context.Background()
	serializationErr := errs.Wrap(errors.New("serialization failure"), "db.deadlock", "数据库冲突，请重试")
	tx := &Tx{q: cleanupFailQuerier{}, depth: 1, logger: slog.Default()}
	state := &txState{}
	runCtx := context.WithValue(ctx, txStateKey{}, state)
	err := tx.Transaction(runCtx, func(context.Context, *Tx) error { return serializationErr })
	if !errors.Is(err, errs.ErrDeadlock) {
		t.Fatalf("应返回可识别的序列化冲突错误: %v", err)
	}
	if state.broken == nil {
		t.Fatal("序列化冲突必须标记根事务 broken")
	}
	if !errors.Is(state.broken, errs.ErrDeadlock) {
		t.Fatalf("broken 原因应保留 db.deadlock: %v", state.broken)
	}
}
