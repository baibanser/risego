package idempotency_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/idempotency"
	"github.com/baibanser/risego/v2/internal/testpg"
)

func openIdemDB(t *testing.T) (context.Context, *database.DB) {
	t.Helper()
	ctx := context.Background()
	pool, err := database.Open(ctx, database.Options{DSN: testpg.DSN(t)})
	if err != nil {
		t.Fatalf("打开测试库失败: %v", err)
	}
	db := database.New(pool)
	t.Cleanup(db.Close)
	return ctx, db
}

func mustEnsure(t *testing.T, ctx context.Context, db *database.DB, opts ...idempotency.Option) {
	t.Helper()
	if err := idempotency.EnsureTable(ctx, db, opts...); err != nil {
		t.Fatalf("EnsureTable: %v", err)
	}
}

func errCode(err error) string {
	var e *errs.Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

func countRows(t *testing.T, ctx context.Context, db *database.DB, sqlStr string, args ...any) int64 {
	t.Helper()
	rows, err := db.Query(ctx, sqlStr, args...)
	if err != nil {
		t.Fatalf("count query: %v", err)
	}
	defer rows.Close()
	if !rows.Next() {
		t.Fatalf("count query 无行: %s", sqlStr)
	}
	var n int64
	if err := rows.Scan(&n); err != nil {
		t.Fatalf("count scan: %v", err)
	}
	return n
}

func TestOfflineValidationAndHash(t *testing.T) {
	a := idempotency.HashRequest([]byte("ab"), []byte("c"))
	b := idempotency.HashRequest([]byte("a"), []byte("bc"))
	if len(a) != 64 || a == b || a != idempotency.HashRequest([]byte("ab"), []byte("c")) {
		t.Fatalf("HashRequest 长度前缀/稳定性不符: %q %q", a, b)
	}
	if a == idempotency.HashRequest([]byte("ab"), []byte("c"), nil) {
		t.Fatal("空分段应参与哈希")
	}

	ctx := context.Background()
	if err := idempotency.EnsureTable(ctx, nil); errCode(err) != "invalid_argument" {
		t.Fatalf("nil db EnsureTable: %v", err)
	}
	if _, err := idempotency.Run(ctx, nil, "k", "h", func(context.Context, *database.Tx) (idempotency.Result, error) {
		return idempotency.Result{}, nil
	}); errCode(err) != "invalid_argument" {
		t.Fatalf("nil db Run: %v", err)
	}
	if _, err := idempotency.RunTx(ctx, nil, "k", "h", nil); errCode(err) != "invalid_argument" {
		t.Fatalf("nil tx RunTx: %v", err)
	}
	if _, err := idempotency.Cleanup(ctx, nil, time.Hour); errCode(err) != "invalid_argument" {
		t.Fatalf("nil db Cleanup: %v", err)
	}
	// 通过真实 DB 覆盖其余参数校验（isolated schema）
	ctx, db := openIdemDB(t)
	if err := idempotency.EnsureTable(ctx, db, idempotency.WithTable("bad;table")); errCode(err) != "invalid_argument" {
		t.Fatalf("非法表名: %v", err)
	}
	if _, err := idempotency.Run(ctx, db, "k", "h", func(context.Context, *database.Tx) (idempotency.Result, error) {
		return idempotency.Result{}, nil
	}, idempotency.WithTable("bad;table")); errCode(err) != "invalid_argument" {
		t.Fatalf("非法表名 Run: %v", err)
	}
	mustEnsure(t, ctx, db)
	cb := func(context.Context, *database.Tx) (idempotency.Result, error) {
		t.Fatal("参数校验失败时不应执行回调")
		return idempotency.Result{}, nil
	}
	for _, tc := range []struct {
		name string
		fn   func() (idempotency.Result, error)
	}{
		{"empty-key", func() (idempotency.Result, error) { return idempotency.Run(ctx, db, "", "h", cb) }},
		{"long-key", func() (idempotency.Result, error) {
			return idempotency.Run(ctx, db, strings.Repeat("k", 513), "h", cb)
		}},
		{"empty-hash", func() (idempotency.Result, error) { return idempotency.Run(ctx, db, "k", "", cb) }},
		{"long-hash", func() (idempotency.Result, error) {
			return idempotency.Run(ctx, db, "k", strings.Repeat("h", 129), cb)
		}},
		{"long-scope", func() (idempotency.Result, error) {
			return idempotency.Run(ctx, db, "k", "h", cb, idempotency.WithScope(strings.Repeat("s", 129)))
		}},
		{"nil-fn", func() (idempotency.Result, error) { return idempotency.Run(ctx, db, "k", "h", nil) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := tc.fn(); errCode(err) != "invalid_argument" {
				t.Fatalf("应 invalid_argument: %v", err)
			}
		})
	}
	if _, err := idempotency.Cleanup(ctx, db, 0); errCode(err) != "invalid_argument" {
		t.Fatalf("olderThan<=0 应 invalid: %v", err)
	}
	if _, err := idempotency.Run(ctx, db, "short", "h", func(context.Context, *database.Tx) (idempotency.Result, error) {
		return idempotency.Result{Status: 99}, nil
	}); errCode(err) != "invalid_argument" {
		t.Fatalf("非法状态码应 invalid: %v", err)
	}
	if n := countRows(t, ctx, db, `SELECT count(*) FROM "rise_idempotency_keys"`); n != 0 {
		t.Fatalf("非法状态码事务应回滚记录: %d", n)
	}
}

func TestRunReplayScopeMismatchAndBinaryBody(t *testing.T) {
	ctx, db := openIdemDB(t)
	mustEnsure(t, ctx, db)
	if _, err := db.Raw(ctx, `CREATE TABLE "idem_orders" (id INT PRIMARY KEY, note TEXT NOT NULL)`); err != nil {
		t.Fatalf("create orders: %v", err)
	}
	hash := idempotency.HashRequest([]byte(`{"amount":"12.00"}`))
	var calls int32
	fn := func(c context.Context, tx *database.Tx) (idempotency.Result, error) {
		n := atomic.AddInt32(&calls, 1)
		if _, err := tx.Exec(c, `INSERT INTO "idem_orders" (id, note) VALUES ($1, $2)`, int64(n), "created"); err != nil {
			return idempotency.Result{}, err
		}
		return idempotency.Result{Status: 201, Body: []byte{0, 1, 2, 0xff, 'x'}}, nil
	}
	res, err := idempotency.Run(ctx, db, "order-1", hash, fn)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Replayed || res.Status != 201 || len(res.Body) != 5 || res.Body[3] != 0xff {
		t.Fatalf("首次结果不符: %+v", res)
	}
	// 同 key 同 hash 重放
	replayed, err := idempotency.Run(ctx, db, "order-1", hash, fn)
	if err != nil || !replayed.Replayed || replayed.Status != 201 || string(replayed.Body) != string(res.Body) {
		t.Fatalf("重放结果不符: %+v err=%v", replayed, err)
	}
	if atomic.LoadInt32(&calls) != 1 || countRows(t, ctx, db, `SELECT count(*) FROM "idem_orders"`) != 1 {
		t.Fatalf("重放不得重复执行回调/业务写: calls=%d orders=%d", calls, countRows(t, ctx, db, `SELECT count(*) FROM "idem_orders"`))
	}
	// 同 key 不同 hash 冲突
	otherHash := idempotency.HashRequest([]byte(`{"amount":"99.00"}`))
	if _, err := idempotency.Run(ctx, db, "order-1", otherHash, fn); !errors.Is(err, idempotency.ErrPayloadMismatch) || errCode(err) != "conflict" {
		t.Fatalf("载荷哈希冲突应 ErrPayloadMismatch/conflict: %v", err)
	}
	if atomic.LoadInt32(&calls) != 1 {
		t.Fatalf("冲突不应执行回调: calls=%d", calls)
	}

	// scope 隔离：同 key/hash 不同 scope 各自执行一次
	for _, scope := range []string{"tenant-a", "tenant-b"} {
		r, err := idempotency.Run(ctx, db, "order-1", hash, fn, idempotency.WithScope(scope))
		if err != nil || r.Replayed {
			t.Fatalf("scope %s 首次应独立执行: %+v err=%v", scope, r, err)
		}
		r2, err := idempotency.Run(ctx, db, "order-1", hash, fn, idempotency.WithScope(scope))
		if err != nil || !r2.Replayed || r2.Status != 201 {
			t.Fatalf("scope %s 重放失败: %+v err=%v", scope, r2, err)
		}
	}
	if atomic.LoadInt32(&calls) != 3 {
		t.Fatalf("三个 scope 应各执行一次: calls=%d", calls)
	}

	// 手动遗留 processing 记录应返回 ErrProcessing
	if _, err := db.Raw(ctx, `INSERT INTO "rise_idempotency_keys" (scope, key, request_hash, state) VALUES ('', 'proc-1', $1, 'processing')`, hash); err != nil {
		t.Fatalf("insert processing: %v", err)
	}
	if _, err := idempotency.Run(ctx, db, "proc-1", hash, fn); !errors.Is(err, idempotency.ErrProcessing) || errCode(err) != "conflict" {
		t.Fatalf("processing 记录应 ErrProcessing/conflict: %v", err)
	}
}

func TestRunRollbackRetryRunTxAndValidation(t *testing.T) {
	ctx, db := openIdemDB(t)
	mustEnsure(t, ctx, db)
	if _, err := db.Raw(ctx, `CREATE TABLE "idem_orders" (id INT PRIMARY KEY, note TEXT NOT NULL)`); err != nil {
		t.Fatalf("create orders: %v", err)
	}
	hash := idempotency.HashRequest([]byte("payload"))
	// 回调先业务写再报错：Run 事务整体回滚，幂等记录不残留，重试成功
	var calls int32
	failFn := func(c context.Context, tx *database.Tx) (idempotency.Result, error) {
		if _, err := tx.Exec(c, `INSERT INTO "idem_orders" (id, note) VALUES (1, 'attempt')`); err != nil {
			return idempotency.Result{}, err
		}
		if atomic.AddInt32(&calls, 1) == 1 {
			return idempotency.Result{}, errors.New("simulated failure")
		}
		return idempotency.Result{Status: 200, Body: []byte("ok")}, nil
	}
	if _, err := idempotency.Run(ctx, db, "retry-1", hash, failFn); err == nil || !strings.Contains(err.Error(), "simulated failure") {
		t.Fatalf("回调失败应传播: %v", err)
	}
	if countRows(t, ctx, db, `SELECT count(*) FROM "idem_orders"`) != 0 ||
		countRows(t, ctx, db, `SELECT count(*) FROM "rise_idempotency_keys"`) != 0 {
		t.Fatal("回调失败应回滚业务写与幂等记录")
	}
	res, err := idempotency.Run(ctx, db, "retry-1", hash, failFn)
	if err != nil || res.Replayed || res.Status != 200 || string(res.Body) != "ok" {
		t.Fatalf("重试应成功: %+v err=%v", res, err)
	}
	if countRows(t, ctx, db, `SELECT count(*) FROM "idem_orders"`) != 1 ||
		countRows(t, ctx, db, `SELECT count(*) FROM "rise_idempotency_keys"`) != 1 {
		t.Fatal("重试成功后应各保留 1 行")
	}

	// RunTx 在调用方事务内执行；重放不重复执行
	var txCalls int32
	runTxFn := func(c context.Context, tx *database.Tx) (idempotency.Result, error) {
		atomic.AddInt32(&txCalls, 1)
		if _, err := tx.Exec(c, `INSERT INTO "idem_orders" (id, note) VALUES (2, 'run-tx')`); err != nil {
			return idempotency.Result{}, err
		}
		return idempotency.Result{Status: 202, Body: []byte("accepted")}, nil
	}
	var rtRes idempotency.Result
	if err := db.Transaction(ctx, func(txCtx context.Context, tx *database.Tx) error {
		var rerr error
		rtRes, rerr = idempotency.RunTx(txCtx, tx, "tx-1", hash, runTxFn)
		return rerr
	}); err != nil {
		t.Fatalf("RunTx: %v", err)
	}
	if rtRes.Replayed || rtRes.Status != 202 {
		t.Fatalf("RunTx 结果不符: %+v", rtRes)
	}
	if err := db.Transaction(ctx, func(txCtx context.Context, tx *database.Tx) error {
		var rerr error
		rtRes, rerr = idempotency.RunTx(txCtx, tx, "tx-1", hash, runTxFn)
		return rerr
	}); err != nil || !rtRes.Replayed || atomic.LoadInt32(&txCalls) != 1 {
		t.Fatalf("RunTx 重放应成功且回调一次: %+v calls=%d err=%v", rtRes, txCalls, err)
	}
	// RunTx 回调失败且调用方返回错误 → 回滚
	if err := db.Transaction(ctx, func(txCtx context.Context, tx *database.Tx) error {
		_, rerr := idempotency.RunTx(txCtx, tx, "tx-fail", hash, func(c context.Context, tx *database.Tx) (idempotency.Result, error) {
			_, _ = tx.Exec(c, `INSERT INTO "idem_orders" (id, note) VALUES (3, 'fail')`)
			return idempotency.Result{}, errors.New("tx fail")
		})
		return rerr
	}); err == nil {
		t.Fatal("RunTx 回调失败应返回错误")
	}
	if countRows(t, ctx, db, `SELECT count(*) FROM "idem_orders"`) != 2 ||
		countRows(t, ctx, db, `SELECT count(*) FROM "rise_idempotency_keys" WHERE key = 'tx-fail'`) != 0 {
		t.Fatal("RunTx 失败应回滚业务写与幂等记录")
	}
}

func TestRunConcurrentSameKey(t *testing.T) {
	ctx, db := openIdemDB(t)
	mustEnsure(t, ctx, db)
	hash := idempotency.HashRequest([]byte("concurrent"))
	var calls int32
	start := make(chan struct{})
	const n = 8
	var wg sync.WaitGroup
	results := make([]idempotency.Result, n)
	errsCh := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			res, err := idempotency.Run(ctx, db, "concurrent-1", hash, func(context.Context, *database.Tx) (idempotency.Result, error) {
				atomic.AddInt32(&calls, 1)
				time.Sleep(20 * time.Millisecond)
				return idempotency.Result{Status: 201, Body: []byte("created")}, nil
			})
			if err != nil {
				errsCh <- err
				return
			}
			results[idx] = res
		}(i)
	}
	close(start)
	wg.Wait()
	close(errsCh)
	for err := range errsCh {
		t.Fatalf("并发 Run 失败: %v", err)
	}
	if atomic.LoadInt32(&calls) != 1 {
		t.Fatalf("并发同 key 仅应执行一次: calls=%d", calls)
	}
	var replayed int
	for _, r := range results {
		if r.Status != 201 || string(r.Body) != "created" {
			t.Fatalf("并发结果不符: %+v", r)
		}
		if r.Replayed {
			replayed++
		}
	}
	if replayed != n-1 {
		t.Fatalf("应恰好 n-1 个重放: replayed=%d", replayed)
	}
}

func TestCleanupScopesLimitAndCustomTable(t *testing.T) {
	ctx, db := openIdemDB(t)
	mustEnsure(t, ctx, db)
	// 旧记录 1005 行（scope=bulk）用于验证单次 1000 行上限；另留旧记录 scope=keep 与新记录
	if _, err := db.Raw(ctx, `INSERT INTO "rise_idempotency_keys" (scope, key, request_hash, state, response_status, response_body, created_at, updated_at)
SELECT 'bulk', 'k' || g, 'h', 'completed', 0, ''::bytea, now() - interval '2 hours', now() - interval '2 hours'
FROM generate_series(1, 1005) g`); err != nil {
		t.Fatalf("insert old rows: %v", err)
	}
	if _, err := db.Raw(ctx, `INSERT INTO "rise_idempotency_keys" (scope, key, request_hash, state, updated_at) VALUES ('keep', 'old-keep', 'h', 'completed', now() - interval '2 hours')`); err != nil {
		t.Fatalf("insert keep: %v", err)
	}
	if _, err := db.Raw(ctx, `INSERT INTO "rise_idempotency_keys" (scope, key, request_hash, state, updated_at) VALUES ('bulk', 'fresh', 'h', 'completed', now())`); err != nil {
		t.Fatalf("insert fresh: %v", err)
	}
	n, err := idempotency.Cleanup(ctx, db, time.Hour, idempotency.WithScope("bulk"))
	if err != nil || n != 1000 {
		t.Fatalf("首次清理应删 1000 行: n=%d err=%v", n, err)
	}
	n, err = idempotency.Cleanup(ctx, db, time.Hour, idempotency.WithScope("bulk"))
	if err != nil || n != 5 {
		t.Fatalf("二次清理应删剩余 5 行: n=%d err=%v", n, err)
	}
	if countRows(t, ctx, db, `SELECT count(*) FROM "rise_idempotency_keys" WHERE scope = 'bulk' AND key = 'fresh'`) != 1 {
		t.Fatal("新记录不应被清理")
	}
	if countRows(t, ctx, db, `SELECT count(*) FROM "rise_idempotency_keys" WHERE scope = 'keep' AND key = 'old-keep'`) != 1 {
		t.Fatal("scope 过滤不应清理其他 scope")
	}
	n, err = idempotency.Cleanup(ctx, db, time.Hour)
	if err != nil || n != 1 {
		t.Fatalf("全 scope 清理应删 1 行: n=%d err=%v", n, err)
	}

	// 自定义表名与重复 EnsureTable 幂等
	custom := []idempotency.Option{idempotency.WithTable("custom_idem_keys")}
	mustEnsure(t, ctx, db, custom...)
	mustEnsure(t, ctx, db, custom...)
	res, err := idempotency.Run(ctx, db, "ck", idempotency.HashRequest([]byte("x")), func(context.Context, *database.Tx) (idempotency.Result, error) {
		return idempotency.Result{Status: 0, Body: nil}, nil
	}, custom...)
	if err != nil || res.Status != 200 || res.Body == nil || len(res.Body) != 0 {
		t.Fatalf("自定义表/默认状态码不符: %+v err=%v", res, err)
	}
	if n := countRows(t, ctx, db, `SELECT count(*) FROM "custom_idem_keys" WHERE key = 'ck'`); n != 1 {
		t.Fatalf("自定义表记录缺失: %d", n)
	}
}
