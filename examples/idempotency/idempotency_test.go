package idempotency_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/examples/idempotency"
	"github.com/baibanser/risego/v2/internal/testpg"
)

func openIdemDB(t *testing.T) (context.Context, *database.DB) {
	t.Helper()
	ctx := context.Background()
	dsn := testpg.DSN(t)
	pool, err := database.Open(ctx, database.Options{DSN: dsn})
	if err != nil {
		t.Fatalf("打开测试库失败: %v", err)
	}
	db := database.New(pool)
	t.Cleanup(db.Close)
	if err := idempotency.EnsureTable(ctx, db); err != nil {
		t.Fatalf("EnsureTable: %v", err)
	}
	return ctx, db
}

// 同 key 同载荷重复请求：只执行一次回调，第二次重放首次响应。
func TestExecuteReplaySameKeySamePayload(t *testing.T) {
	ctx, db := openIdemDB(t)
	key := "order-1001"
	hash := idempotency.HashPayload([]byte(`{"amount":"12.00"}`))
	var calls atomic.Int32
	fn := func(ctx context.Context, tx *database.Tx) (idempotency.Response, error) {
		calls.Add(1)
		if _, err := tx.Exec(ctx, `SELECT 1`); err != nil {
			return idempotency.Response{}, err
		}
		return idempotency.Response{Status: 201, Body: `{"id":1}`}, nil
	}

	r1, replayed, err := idempotency.Execute(ctx, db, key, hash, fn)
	if err != nil || replayed || r1.Status != 201 || r1.Body != `{"id":1}` {
		t.Fatalf("首次执行结果不符: resp=%+v replayed=%v err=%v", r1, replayed, err)
	}
	r2, replayed, err := idempotency.Execute(ctx, db, key, hash, fn)
	if err != nil || !replayed || r2 != r1 {
		t.Fatalf("重复请求应重放响应: resp=%+v replayed=%v err=%v", r2, replayed, err)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("回调只应执行 1 次，实际 %d", got)
	}
}

// 同 key 不同载荷：返回冲突，不执行回调。
func TestExecuteSameKeyDifferentPayloadConflict(t *testing.T) {
	ctx, db := openIdemDB(t)
	key := "order-1002"
	hash1 := idempotency.HashPayload([]byte(`{"amount":"12.00"}`))
	hash2 := idempotency.HashPayload([]byte(`{"amount":"99.00"}`))
	calls := 0
	fn := func(context.Context, *database.Tx) (idempotency.Response, error) {
		calls++
		return idempotency.Response{Status: 200, Body: "ok"}, nil
	}
	if _, _, err := idempotency.Execute(ctx, db, key, hash1, fn); err != nil {
		t.Fatalf("首次执行: %v", err)
	}
	if _, _, err := idempotency.Execute(ctx, db, key, hash2, fn); !errors.Is(err, idempotency.ErrPayloadMismatch) {
		t.Fatalf("同 key 不同载荷应冲突: %v", err)
	}
	if calls != 1 {
		t.Fatalf("载荷冲突不应执行回调，实际 %d 次", calls)
	}
}

// 回调失败：整个事务回滚（pending 记录不残留），允许同 key 重试并成功。
func TestExecuteCallbackErrorRollsBackAndAllowsRetry(t *testing.T) {
	ctx, db := openIdemDB(t)
	key := "order-1003"
	hash := idempotency.HashPayload([]byte(`{"amount":"5.00"}`))
	failErr := errors.New("db write failed")
	calls := 0
	fn := func(ctx context.Context, tx *database.Tx) (idempotency.Response, error) {
		calls++
		if calls == 1 {
			return idempotency.Response{}, failErr
		}
		return idempotency.Response{Status: 201, Body: `{"ok":true}`}, nil
	}
	if _, _, err := idempotency.Execute(ctx, db, key, hash, fn); !errors.Is(err, failErr) {
		t.Fatalf("首次应返回业务错误: %v", err)
	}
	rows, err := db.Table("idempotency_keys").Where("key", key).Field("key").NoLimit().Get(ctx)
	if err != nil || len(rows) != 0 {
		t.Fatalf("回调失败后幂等记录应随事务回滚: err=%v rows=%v", err, rows)
	}
	resp, replayed, err := idempotency.Execute(ctx, db, key, hash, fn)
	if err != nil || replayed || resp.Status != 201 || calls != 2 {
		t.Fatalf("重试应成功执行: resp=%+v replayed=%v calls=%d err=%v", resp, replayed, calls, err)
	}
}

// 并发同 key 同载荷：唯一键保证仅一个请求执行回调，其余等待后重放响应。
func TestExecuteConcurrentSameKeyOnlyOneExecution(t *testing.T) {
	ctx, db := openIdemDB(t)
	key := "order-1004"
	hash := idempotency.HashPayload([]byte(`{"amount":"1.00"}`))
	var calls atomic.Int32
	fn := func(context.Context, *database.Tx) (idempotency.Response, error) {
		calls.Add(1)
		return idempotency.Response{Status: 201, Body: `{"id":7}`}, nil
	}
	const n = 4
	var wg sync.WaitGroup
	results := make([]idempotency.Response, n)
	errs := make([]error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i], _, errs[i] = idempotency.Execute(ctx, db, key, hash, fn)
		}(i)
	}
	wg.Wait()
	if got := calls.Load(); got != 1 {
		t.Fatalf("并发同 key 只应执行 1 次回调，实际 %d", got)
	}
	for i := 0; i < n; i++ {
		if errs[i] != nil || results[i].Status != 201 || results[i].Body != `{"id":7}` {
			t.Fatalf("并发请求 %d 结果不符: resp=%+v err=%v", i, results[i], errs[i])
		}
	}
}

func TestExecuteValidation(t *testing.T) {
	ctx, db := openIdemDB(t)
	fn := func(context.Context, *database.Tx) (idempotency.Response, error) {
		return idempotency.Response{Status: 200}, nil
	}
	if _, _, err := idempotency.Execute(ctx, db, "", "h", fn); !errors.Is(err, idempotency.ErrKeyRequired) {
		t.Fatalf("空 key 应拒绝: %v", err)
	}
	if _, _, err := idempotency.Execute(ctx, db, "k", "", fn); err == nil {
		t.Fatal("空 requestHash 应拒绝")
	}
	if _, _, err := idempotency.Execute(ctx, db, "k", "h", nil); err == nil {
		t.Fatal("nil fn 应拒绝")
	}
}
