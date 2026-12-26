package queue_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/internal/testpg"
	"github.com/baibanser/risego/v2/queue"
	"github.com/jackc/pgx/v5"
)

// Q-01：多连接并发 RequeueExpired 不得重复归档毒任务，也不得对单次租约过期
// 多次累加 attempts。
func TestReviewV213ConcurrentRequeueExpired(t *testing.T) {
	ctx := context.Background()
	dsn := testpg.DSN(t)
	pool, err := database.Open(ctx, database.Options{DSN: dsn, MaxConns: 32})
	if err != nil {
		t.Fatal(err)
	}
	db := database.New(pool)
	t.Cleanup(db.Close)
	if err := queue.EnsureTables(ctx, db); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 40; i++ {
		att := 0
		if i < 20 {
			att = 4
		}
		if _, err := db.Raw(ctx, `INSERT INTO "rise_jobs" (name, payload, status, attempts, max_attempts, lease_until)
VALUES ('job', '{}', 'running', $1, 5, now() - interval '10 minutes')`, att); err != nil {
			t.Fatal(err)
		}
	}
	blocker, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	btx, err := blocker.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := btx.Exec(ctx, `SELECT id FROM "rise_jobs" FOR UPDATE`); err != nil {
		_ = btx.Rollback(ctx)
		t.Fatal(err)
	}
	const workers = 8
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, _ = queue.NewPostgresBackend(db).RequeueExpired(ctx)
		}()
	}
	close(start)
	time.Sleep(200 * time.Millisecond)
	_ = btx.Commit(ctx)
	_ = blocker.Close(ctx)
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		t.Fatal("workers timeout")
	}
	rows, err := db.QueryRaw(ctx, `SELECT COUNT(*) AS n FROM "rise_failed_jobs"`)
	if err != nil {
		t.Fatal(err)
	}
	if n, _ := rows[0]["n"].(int64); n != 20 {
		t.Fatalf("并发 RequeueExpired 后失败归档行数=%d，期望 20（重复归档）", n)
	}
	rows, err = db.QueryRaw(ctx, `SELECT COALESCE(MAX(attempts), 0) AS m FROM "rise_jobs"`)
	if err != nil {
		t.Fatal(err)
	}
	if m, _ := rows[0]["m"].(int32); m != 1 {
		if m64, _ := rows[0]["m"].(int64); m64 != 1 {
			t.Fatalf("并发 RequeueExpired 后普通任务 attempts 最大值=%v，期望 1", rows[0]["m"])
		}
	}
}

// P3-B：RequeueExpired 的 WITH 写语句 op 标签不得记为 select，且携带表名标签。
func TestReviewV213RequeueExpiredMetrics(t *testing.T) {
	ctx, db := openQueueTestDB(t)
	m := &v213Metrics{}
	dbm := database.New(db.Pool(), database.WithMetrics(m))
	b := queue.NewPostgresBackend(dbm)
	if _, err := b.RequeueExpired(ctx); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.entries) != 1 || m.entries[0] != "rise_jobs|update" {
		t.Fatalf("RequeueExpired 指标标签=%v，期望 [rise_jobs|update]", m.entries)
	}
}

type v213Metrics struct {
	mu      sync.Mutex
	entries []string
}

func (m *v213Metrics) ObserveDBQuery(table, op string, _ time.Duration) {
	m.mu.Lock()
	m.entries = append(m.entries, table+"|"+op)
	m.mu.Unlock()
}
