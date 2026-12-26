package idempotency_test

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
	exampleidem "github.com/baibanser/risego/v2/examples/idempotency"
	fidem "github.com/baibanser/risego/v2/idempotency"
	"github.com/baibanser/risego/v2/internal/testpg"
)

func openExampleDB(t *testing.T) (context.Context, *database.DB) {
	t.Helper()
	ctx := context.Background()
	pool, err := database.Open(ctx, database.Options{DSN: testpg.DSN(t)})
	if err != nil {
		t.Fatalf("打开测试库失败: %v", err)
	}
	db := database.New(pool)
	t.Cleanup(db.Close)
	if err := exampleidem.EnsureSchema(ctx, db); err != nil {
		t.Fatalf("EnsureSchema: %v", err)
	}
	return ctx, db
}

func countRows(t *testing.T, ctx context.Context, db *database.DB, table string) int64 {
	t.Helper()
	rows, err := db.Query(ctx, `SELECT count(*) FROM "`+table+`"`)
	if err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	defer rows.Close()
	if !rows.Next() {
		t.Fatalf("count %s 无结果", table)
	}
	var n int64
	if err := rows.Scan(&n); err != nil {
		t.Fatalf("scan count %s: %v", table, err)
	}
	return n
}

func orderID(t *testing.T, body []byte) int64 {
	t.Helper()
	var out struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal(body, &out); err != nil || out.ID == 0 {
		t.Fatalf("解析订单响应失败: %v body=%s", err, body)
	}
	return out.ID
}

// 同 key 同载荷重复请求：只写入一次订单，后续请求重放首次响应。
func TestCreateOrderReplay(t *testing.T) {
	ctx, db := openExampleDB(t)
	req := exampleidem.CreateOrderRequest{SKU: "book", Quantity: 2}
	first, err := exampleidem.CreateOrder(ctx, db, "order-1", req)
	if err != nil || first.Replayed || first.Status != 201 {
		t.Fatalf("首次执行结果不符: %+v err=%v", first, err)
	}
	replayed, err := exampleidem.CreateOrder(ctx, db, "order-1", req)
	if err != nil || !replayed.Replayed || replayed.Status != first.Status || string(replayed.Body) != string(first.Body) {
		t.Fatalf("重复请求应重放响应: %+v err=%v", replayed, err)
	}
	if n := countRows(t, ctx, db, "example_orders"); n != 1 {
		t.Fatalf("重放不应重复写订单，实际 %d", n)
	}
	if n := countRows(t, ctx, db, "rise_idempotency_keys"); n != 1 {
		t.Fatalf("幂等记录应为 1 条，实际 %d", n)
	}
	if orderID(t, first.Body) != orderID(t, replayed.Body) {
		t.Fatalf("重放响应订单 ID 应一致: %s vs %s", first.Body, replayed.Body)
	}
}

// 同 key 不同载荷：返回 ErrPayloadMismatch（409 conflict），不重复写订单。
func TestCreateOrderPayloadMismatch(t *testing.T) {
	ctx, db := openExampleDB(t)
	if _, err := exampleidem.CreateOrder(ctx, db, "order-2", exampleidem.CreateOrderRequest{SKU: "book", Quantity: 1}); err != nil {
		t.Fatalf("首次执行: %v", err)
	}
	_, err := exampleidem.CreateOrder(ctx, db, "order-2", exampleidem.CreateOrderRequest{SKU: "book", Quantity: 9})
	if !errors.Is(err, fidem.ErrPayloadMismatch) {
		t.Fatalf("同 key 不同载荷应 ErrPayloadMismatch，实际: %v", err)
	}
	var ee *errs.Error
	if !errors.As(err, &ee) || ee.Status != 409 {
		t.Fatalf("载荷冲突应为 conflict/409，实际: %v", err)
	}
	if n := countRows(t, ctx, db, "example_orders"); n != 1 {
		t.Fatalf("载荷冲突不应写入新订单，实际 %d", n)
	}
}

// 业务校验失败：事务整体回滚（幂等记录不残留），同一 key 修正后重试成功。
func TestCreateOrderRollbackAndRetry(t *testing.T) {
	ctx, db := openExampleDB(t)
	bad := exampleidem.CreateOrderRequest{SKU: "book", Quantity: 0}
	if _, err := exampleidem.CreateOrder(ctx, db, "order-3", bad); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("非法请求应返回 ErrInvalid，实际: %v", err)
	}
	if n := countRows(t, ctx, db, "rise_idempotency_keys"); n != 0 {
		t.Fatalf("失败后幂等记录应随事务回滚，实际 %d", n)
	}
	ok := exampleidem.CreateOrderRequest{SKU: "book", Quantity: 3}
	res, err := exampleidem.CreateOrder(ctx, db, "order-3", ok)
	if err != nil || res.Replayed || res.Status != 201 {
		t.Fatalf("修正后同 key 重试应成功: %+v err=%v", res, err)
	}
	if n := countRows(t, ctx, db, "example_orders"); n != 1 {
		t.Fatalf("重试后订单数应为 1，实际 %d", n)
	}
}

// 并发同 key：唯一键保证仅一个请求执行回调写订单，其余等待后重放同一响应。
func TestCreateOrderConcurrentSameKeyOnlyOnce(t *testing.T) {
	ctx, db := openExampleDB(t)
	req := exampleidem.CreateOrderRequest{SKU: "pen", Quantity: 1}
	const n = 4
	results := make([]fidem.Result, n)
	errsList := make([]error, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i], errsList[i] = exampleidem.CreateOrder(ctx, db, "order-4", req)
		}(i)
	}
	wg.Wait()
	if got := countRows(t, ctx, db, "example_orders"); got != 1 {
		t.Fatalf("并发同 key 只应写 1 条订单，实际 %d", got)
	}
	var body string
	replayedCount := 0
	for i := 0; i < n; i++ {
		if errsList[i] != nil || results[i].Status != 201 {
			t.Fatalf("并发请求 %d 失败: %+v err=%v", i, results[i], errsList[i])
		}
		if i == 0 {
			body = string(results[i].Body)
		} else if string(results[i].Body) != body {
			t.Fatalf("并发响应体应一致: %s vs %s", results[i].Body, body)
		}
		if results[i].Replayed {
			replayedCount++
		}
	}
	if replayedCount == 0 {
		t.Fatal("并发请求应至少有一个重放响应")
	}
}

// WithScope 隔离租户/用户维度：同 key 不同 scope 互不干扰；RunTx/Run 共享同一幂等状态机。
func TestCreateOrderScopeAndRunTx(t *testing.T) {
	ctx, db := openExampleDB(t)
	req := exampleidem.CreateOrderRequest{SKU: "cup", Quantity: 5}

	first, err := exampleidem.CreateOrder(ctx, db, "order-5", req, fidem.WithScope("tenant-a"))
	if err != nil || first.Replayed {
		t.Fatalf("scope A 首次应执行: %+v err=%v", first, err)
	}
	again, err := exampleidem.CreateOrder(ctx, db, "order-5", req, fidem.WithScope("tenant-a"))
	if err != nil || !again.Replayed || string(again.Body) != string(first.Body) {
		t.Fatalf("scope A 重放失败: %+v err=%v", again, err)
	}
	other, err := exampleidem.CreateOrder(ctx, db, "order-5", req, fidem.WithScope("tenant-b"))
	if err != nil || other.Replayed || orderID(t, other.Body) == orderID(t, first.Body) {
		t.Fatalf("scope B 应独立执行并写入新订单: %+v err=%v", other, err)
	}

	// 在调用方事务内使用 RunTx 组合幂等与业务写。
	txKey := "order-6"
	err = db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		res, err := exampleidem.CreateOrderTx(ctx, tx, txKey, req)
		if err != nil {
			return err
		}
		if res.Replayed || res.Status != 201 {
			t.Fatalf("RunTx 首次应执行: %+v", res)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("RunTx 事务失败: %v", err)
	}
	if _, err := exampleidem.CreateOrderTx(ctx, nil, txKey, req); err == nil {
		t.Fatal("nil tx 应返回 invalid_argument")
	}
	var replayedTx fidem.Result
	err = db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		var err error
		replayedTx, err = exampleidem.CreateOrderTx(ctx, tx, txKey, req)
		return err
	})
	if err != nil || !replayedTx.Replayed || replayedTx.Status != 201 {
		t.Fatalf("RunTx 重放失败: %+v err=%v", replayedTx, err)
	}

	// Cleanup 清理过期记录（保留最近更新记录）。
	time.Sleep(5 * time.Millisecond)
	deleted, err := exampleidem.CleanupExpired(ctx, db, time.Millisecond)
	if err != nil || deleted == 0 {
		t.Fatalf("CleanupExpired: deleted=%d err=%v", deleted, err)
	}
	if n := countRows(t, ctx, db, "rise_idempotency_keys"); n != 0 {
		t.Fatalf("清理后幂等记录应为 0，实际 %d", n)
	}
}
