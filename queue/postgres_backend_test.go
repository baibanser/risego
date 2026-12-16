package queue_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/baibanser/risego/database"
	"github.com/baibanser/risego/database/sqlite"
	"github.com/baibanser/risego/errs"
	"github.com/baibanser/risego/metrics"
	"github.com/baibanser/risego/queue"
)

type fakeResult struct{ affected int64 }

func (r fakeResult) RowsAffected() int64 { return r.affected }

type fakeRows struct {
	cols []string
	vals [][]any
	idx  int
	err  error
}

func (r *fakeRows) Next() bool {
	if r.idx < len(r.vals) {
		r.idx++
		return true
	}
	return false
}
func (r *fakeRows) current() []any { return r.vals[r.idx-1] }
func (r *fakeRows) Scan(dest ...any) error {
	cur := r.current()
	for i, d := range dest {
		v := cur[i]
		switch p := d.(type) {
		case *int64:
			switch x := v.(type) {
			case int64:
				*p = x
			case int:
				*p = int64(x)
			}
		case *int:
			switch x := v.(type) {
			case int:
				*p = x
			case int64:
				*p = int(x)
			}
		case *int32:
			switch x := v.(type) {
			case int32:
				*p = x
			case int64:
				*p = int32(x)
			}
		case *float64:
			if x, ok := v.(float64); ok {
				*p = x
			}
		case *bool:
			if x, ok := v.(bool); ok {
				*p = x
			}
		case *string:
			if v != nil {
				*p = v.(string)
			}
		case **string:
			if v == nil {
				*p = nil
			} else {
				s := v.(string)
				*p = &s
			}
		case *any:
			*p = v
		default:
			return errors.New("fakeRows: unsupported scan dest")
		}
	}
	return nil
}
func (r *fakeRows) Err() error             { return r.err }
func (r *fakeRows) Close()                 {}
func (r *fakeRows) Columns() []string      { return r.cols }
func (r *fakeRows) Values() ([]any, error) { return r.current(), nil }

type fakeDB struct {
	execSQL   []string
	execArgs  [][]any
	execErr   error
	affected  int64
	queryFn   func(sql string, args []any) (database.Rows, error)
	querySQL  []string
	queryErrs error
}

func (f *fakeDB) Exec(ctx context.Context, sqlStr string, args ...any) (database.Result, error) {
	f.execSQL = append(f.execSQL, sqlStr)
	f.execArgs = append(f.execArgs, args)
	if f.execErr != nil {
		return nil, f.execErr
	}
	return fakeResult{affected: f.affected}, nil
}
func (f *fakeDB) Query(ctx context.Context, sqlStr string, args ...any) (database.Rows, error) {
	f.querySQL = append(f.querySQL, sqlStr)
	if f.queryErrs != nil {
		return nil, f.queryErrs
	}
	if f.queryFn != nil {
		return f.queryFn(sqlStr, args)
	}
	return &fakeRows{}, nil
}

func newPG(f *fakeDB) *queue.PostgresBackend {
	return queue.NewPostgresBackend(database.NewFromQueryExecer(f))
}

func TestPostgresBackendEnqueueAndDispatchPaths(t *testing.T) {
	ctx := context.Background()
	f := &fakeDB{affected: 1}
	b := newPG(f)
	if err := b.Ensure(ctx); err != nil {
		t.Fatal(err)
	}
	// unique + trace
	if err := b.Enqueue(ctx, queue.EnqueueSpec{
		Name: "mail", Payload: []byte("{}"), RunAt: time.Now(), MaxAttempts: 3,
		Priority: 2, UniqueKey: "u1", TraceID: "t1",
	}); err != nil {
		t.Fatal(err)
	}
	if len(f.execSQL) == 0 || !strings.Contains(f.execSQL[len(f.execSQL)-1], "ON CONFLICT (unique_key)") {
		t.Fatalf("unique enqueue SQL 不符: %v", f.execSQL)
	}
	// 非 unique 走 QueryBuilder.Insert
	if err := b.Enqueue(ctx, queue.EnqueueSpec{Name: "mail", Payload: []byte("{}"), RunAt: time.Now(), MaxAttempts: 1, TraceID: "t2"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(f.execSQL[len(f.execSQL)-1], "INSERT INTO") {
		t.Fatalf("普通 enqueue SQL 不符: %v", f.execSQL)
	}
	// 错误路径
	f.execErr = errors.New("boom")
	if err := b.Enqueue(ctx, queue.EnqueueSpec{Name: "mail", Payload: []byte("{}"), UniqueKey: "u2"}); err == nil {
		t.Fatal("Exec 错误应返回")
	}
	if err := b.Enqueue(ctx, queue.EnqueueSpec{Name: "mail", Payload: []byte("{}")}); err == nil {
		t.Fatal("非 unique Exec 错误应返回")
	}
	f.execErr = nil
	// DispatchDB / Dispatch / WithDispatchMetrics 经 query/exec 路径
	if err := queue.DispatchDB(ctx, database.NewFromQueryExecer(&fakeDB{affected: 1}), &testJob{name: "x"}, queue.Delay(time.Hour), queue.Priority(3), queue.WithTraceID("tr")); err != nil {
		t.Fatalf("DispatchDB: %v", err)
	}
	mt := metrics.New()
	if err := queue.Dispatch(ctx, b, &testJob{name: "y"}, queue.MaxAttempts(2), queue.Unique("uk"), queue.Priority(1), queue.WithDispatchMetrics(mt)); err != nil {
		t.Fatalf("Dispatch: %v", err)
	}
}

type testJob struct{ name string }

func (j *testJob) Name() string                     { return j.name }
func (j *testJob) Handle(ctx context.Context) error { return nil }

func TestPostgresBackendClaimCompleteFailAndRetry(t *testing.T) {
	ctx := context.Background()
	f := &fakeDB{affected: 1}
	f.queryFn = func(sqlStr string, args []any) (database.Rows, error) {
		if strings.Contains(sqlStr, "RETURNING id, name, payload") {
			return &fakeRows{
				cols: []string{"id", "name", "payload", "attempts", "max_attempts", "trace_id", "claim_token"},
				vals: [][]any{{int64(9), "mail", "{}", int64(1), int64(3), "tr-1", "tok-1"}},
			}, nil
		}
		if strings.Contains(sqlStr, "rise_failed_jobs\" ORDER BY") {
			return &fakeRows{
				cols: []string{"id", "name", "payload", "error", "failed_at", "max_attempts", "priority", "trace_id"},
				vals: [][]any{{int64(1), "mail", "{}", "boom", time.Now(), int64(3), int64(2), "tr-1"}},
			}, nil
		}
		if strings.Contains(sqlStr, "COALESCE(EXTRACT") {
			return &fakeRows{cols: []string{"lag"}, vals: [][]any{{12.5}}}, nil
		}
		return &fakeRows{}, nil
	}
	b := newPG(f)
	c, err := b.Claim(ctx, time.Minute)
	if err != nil || c == nil || c.ID != "9" || c.Name != "mail" || c.ClaimToken != "tok-1" || c.TraceID != "tr-1" {
		t.Fatalf("Claim 解析不符: %v %+v", err, c)
	}
	// Complete/CompleteClaimed/RenewLease
	if err := b.Complete(ctx, "9"); err != nil {
		t.Fatal(err)
	}
	if err := b.CompleteClaimed(ctx, *c); err != nil {
		t.Fatal(err)
	}
	if err := b.RenewLease(ctx, *c, time.Minute); err != nil {
		t.Fatal(err)
	}
	// FailClaimed 归档/重排、Fail 旧调用
	if err := b.FailClaimed(ctx, *c, 3, time.Now(), "boom"); err != nil {
		t.Fatal(err)
	}
	if err := b.FailClaimed(ctx, *c, 2, time.Now(), "boom"); err != nil {
		t.Fatal(err)
	}
	if err := b.Fail(ctx, queue.Claimed{ID: "9", MaxAttempts: 3}, 3, time.Now(), "boom"); err != nil {
		t.Fatal(err)
	}
	if err := b.Fail(ctx, queue.Claimed{ID: "9", MaxAttempts: 3}, 1, time.Now(), "boom"); err != nil {
		t.Fatal(err)
	}
	// FailClaimed token 不匹配 → lease lost
	f.affected = 0
	if err := b.CompleteClaimed(ctx, *c); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("CompleteClaimed 0 行应 conflict: %v", err)
	}
	if err := b.RenewLease(ctx, *c, time.Minute); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("RenewLease 0 行应 conflict: %v", err)
	}
	if err := b.FailClaimed(ctx, *c, 3, time.Now(), "boom"); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("FailClaimed 归档 0 行应 conflict: %v", err)
	}
	if err := b.FailClaimed(ctx, *c, 1, time.Now(), "boom"); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("FailClaimed 重排 0 行应 conflict: %v", err)
	}
	if err := b.RenewLease(ctx, queue.Claimed{ID: "1"}, time.Minute); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("空 token 续期应 conflict: %v", err)
	}
	f.affected = 1
	// RequeueExpired / Failed / Lag / RetryFailed(空)
	if _, err := b.RequeueExpired(ctx); err != nil {
		t.Fatalf("RequeueExpired: %v", err)
	}
	failed, err := b.Failed(ctx, 0)
	if err != nil || len(failed) != 1 || failed[0].TraceID != "tr-1" || failed[0].MaxAttempts != 3 {
		t.Fatalf("Failed 列表解析不符: %v %+v", err, failed)
	}
	lag, err := b.Lag(ctx)
	if err != nil || lag != 12.5 {
		t.Fatalf("Lag: %v %v", lag, err)
	}
	if n, err := b.RetryFailed(ctx, nil); err != nil || n != 0 {
		t.Fatalf("空 RetryFailed: %d %v", n, err)
	}
	// RetryFailed 在非 TxStarter 后端返回错误路径
	if _, err := b.RetryFailed(ctx, []string{"1"}); err == nil {
		t.Fatal("无事务后端 RetryFailed 应报错")
	}
	// Claim/Query/Batch 错误与空集
	f.queryFn = nil
	f.queryErrs = errors.New("query down")
	if _, err := b.Claim(ctx, time.Minute); err == nil {
		t.Fatal("Claim Query 错误应返回")
	}
	if _, err := b.Failed(ctx, 10); err == nil {
		t.Fatal("Failed Query 错误应返回")
	}
	if _, err := b.Lag(ctx); err == nil {
		t.Fatal("Lag Query 错误应返回")
	}
	f.queryErrs = nil
	if c2, err := b.Claim(ctx, time.Minute); err != nil || c2 != nil {
		t.Fatalf("空 Claim 应 (nil,nil): %v %+v", err, c2)
	}
	if l2, err := b.Lag(ctx); err != nil || l2 != 0 {
		t.Fatalf("空 Lag 应 0: %v %v", l2, err)
	}
	// Exec 错误路径
	f.execErr = errors.New("exec down")
	if err := b.Complete(ctx, "1"); err == nil {
		t.Fatal("Complete exec 错误应返回")
	}
	if _, err := b.RequeueExpired(ctx); err == nil {
		t.Fatal("RequeueExpired exec 错误应返回")
	}
	if err := b.Fail(ctx, queue.Claimed{ID: "1", MaxAttempts: 3}, 3, time.Now(), "x"); err == nil {
		t.Fatal("Fail 归档 exec 错误应返回")
	}
}

// DispatchTx 守卫与无后端错误分支。
func TestDispatchTxGuardsAndErrors(t *testing.T) {
	ctx := context.Background()
	if err := queue.DispatchTx(ctx, nil, &testJob{name: "x"}); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("nil tx 应 invalid: %v", err)
	}
	if err := queue.DispatchTx(ctx, nil, nil); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("nil tx/job 应 invalid: %v", err)
	}
	// 非 PostgreSQL 事务守卫：使用 sqlite 真实事务。
	db, err := sqlite.Open(t.TempDir() + "/dispatchtx.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	txErr := db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		return queue.DispatchTx(ctx, tx, &testJob{name: "x"})
	})
	if !errors.Is(txErr, errs.ErrInvalid) {
		t.Fatalf("非 PG DispatchTx 应 invalid: %v", txErr)
	}
}
