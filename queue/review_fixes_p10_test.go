package queue_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/queue"
)

// 回归 P-10：PG RetryFailed 单语句 CTE 批量重投，保留元数据、重复/缺失 ID 只移动一次。
func TestPGRetryFailedBatchCTE(t *testing.T) {
	ctx, db := openQueueTestDB(t)
	b := queue.NewPostgresBackend(db)

	insertFailed := func(name string, prio, max int, trace string) string {
		t.Helper()
		rows, err := db.Query(ctx, `INSERT INTO "rise_failed_jobs"
  (name, payload, error, max_attempts, priority, trace_id)
VALUES ($1, $2, 'boom', $3, $4, $5) RETURNING id::text`, name, `{"k":1}`, max, prio, trace)
		if err != nil {
			t.Fatalf("insert failed: %v", err)
		}
		defer rows.Close()
		if !rows.Next() {
			t.Fatal("无返回 id")
		}
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	id1 := insertFailed("batch_a", 7, 9, "tr-a")
	id2 := insertFailed("batch_b", 2, 5, "tr-b")

	n, err := b.RetryFailed(ctx, []string{id1, id2, id1, "999999"})
	if err != nil || n != 2 {
		t.Fatalf("RetryFailed = %d, %v; want 2", n, err)
	}
	if nf, err := db.Table("rise_failed_jobs").Count(ctx); err != nil || nf != 0 {
		t.Fatalf("失败表应清空: %d %v", nf, err)
	}
	rows, err := db.Query(ctx, `SELECT name, max_attempts, priority, trace_id FROM "rise_jobs" ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	got := map[string][3]string{}
	for rows.Next() {
		var name, trace string
		var max, prio int
		if err := rows.Scan(&name, &max, &prio, &trace); err != nil {
			t.Fatal(err)
		}
		got[name] = [3]string{strconv.Itoa(max), strconv.Itoa(prio), trace}
	}
	if got["batch_a"] != [3]string{"9", "7", "tr-a"} || got["batch_b"] != [3]string{"5", "2", "tr-b"} {
		t.Fatalf("重投元数据未保留: %#v", got)
	}
	if _, err := b.RetryFailed(ctx, []string{"not-a-number"}); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("非法 ID 应 invalid_argument: %v", err)
	}
}

// 回归 P-10：PG ClaimBatch 一次认领多条并保持优先级，剩余任务可由 Claim 继续认领。
func TestPGClaimBatchPriority(t *testing.T) {
	ctx, db := openQueueTestDB(t)
	b := queue.NewPostgresBackend(db)
	for _, it := range []struct {
		name string
		prio int
	}{{"low", 1}, {"high", 9}, {"mid", 5}} {
		if err := b.Enqueue(ctx, queue.EnqueueSpec{
			Name: it.name, Payload: []byte(`{}`), RunAt: time.Now().UTC().Add(-time.Second),
			MaxAttempts: 1, Priority: it.prio,
		}); err != nil {
			t.Fatal(err)
		}
	}
	items, err := b.ClaimBatch(ctx, time.Minute, 2)
	if err != nil || len(items) != 2 {
		t.Fatalf("ClaimBatch = %d, %v", len(items), err)
	}
	names := map[string]bool{items[0].Name: true, items[1].Name: true}
	if !names["high"] || !names["mid"] || names["low"] {
		t.Fatalf("批量认领应按优先级取 high/mid: %+v", items)
	}
	c, err := b.Claim(ctx, time.Minute)
	if err != nil || c == nil || c.Name != "low" {
		t.Fatalf("剩余任务应由 Claim 领取: %+v %v", c, err)
	}
}

type batchFakeBackend struct {
	*fakeBackend
	batchCalls atomic.Int32
}

func (b *batchFakeBackend) ClaimBatch(ctx context.Context, lease time.Duration, limit int) ([]queue.Claimed, error) {
	b.batchCalls.Add(1)
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.claimSeq) == 0 || limit <= 0 {
		return nil, nil
	}
	n := min(limit, len(b.claimSeq))
	out := make([]queue.Claimed, n)
	for i := 0; i < n; i++ {
		out[i] = *b.claimSeq[i]
	}
	b.claimSeq = b.claimSeq[n:]
	return out, nil
}

// 回归 P-10：Worker 对 BatchClaimer 批量认领并全部处理/完成。
func TestWorkerBatchClaim(t *testing.T) {
	fb := &fakeBackend{}
	setScript(fb, []*queue.Claimed{
		{ID: "b1", Name: "okjob", Payload: []byte("{}"), MaxAttempts: 1},
		{ID: "b2", Name: "okjob", Payload: []byte("{}"), MaxAttempts: 1},
		{ID: "b3", Name: "okjob", Payload: []byte("{}"), MaxAttempts: 1},
	})
	b := &batchFakeBackend{fakeBackend: fb}
	var ran atomic.Int32
	w := queue.NewWorker(b, queue.HandlerRegistry{
		"okjob": func([]byte) (queue.Job, error) { return batchCountingJob{n: &ran}, nil },
	}, queue.WithConcurrency(3), queue.WithPollInterval(5*time.Millisecond), queue.WithLease(time.Second),
		queue.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))))
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := w.RunOnce(ctx); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if ran.Load() != 3 {
		t.Fatalf("应处理 3 条批量认领任务，实际 %d", ran.Load())
	}
	if b.batchCalls.Load() == 0 {
		t.Fatal("应走 ClaimBatch 路径")
	}
	complete, failed := fb.snapshot()
	if len(complete) != 3 || len(failed) != 0 {
		t.Fatalf("批量认领完成结果异常: complete=%v failed=%v", complete, failed)
	}
}

type batchCountingJob struct{ n *atomic.Int32 }

func (j batchCountingJob) Name() string { return "okjob" }
func (j batchCountingJob) Handle(context.Context) error {
	j.n.Add(1)
	return nil
}
