package database_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
)

type reviewMetrics struct {
	mu   sync.Mutex
	durs []time.Duration
}

func (m *reviewMetrics) ObserveDBQuery(_ string, _ string, d time.Duration) {
	m.mu.Lock()
	m.durs = append(m.durs, d)
	m.mu.Unlock()
}

func (m *reviewMetrics) snapshot() []time.Duration {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]time.Duration, len(m.durs))
	copy(out, m.durs)
	return out
}

func (m *reviewMetrics) reset() {
	m.mu.Lock()
	m.durs = nil
	m.mu.Unlock()
}

func assertErrsError(t *testing.T, name string, err error) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s: 期望错误，实际 nil", name)
	}
	var ee *errs.Error
	if !errors.As(err, &ee) {
		t.Fatalf("%s: 期望 *errs.Error，实际 %T: %v", name, err, err)
	}
}

func TestReviewObservedAndCompoundErrorsAreErrsError(t *testing.T) {
	ctx, db := openTestDB(t)
	_, err := db.QueryObserved(ctx, "missing_t", `SELECT * FROM missing_t`)
	assertErrsError(t, "DB.QueryObserved", err)
	_, err = db.ExecObserved(ctx, "missing_t", `UPDATE missing_t SET id = 1`)
	assertErrsError(t, "DB.ExecObserved", err)

	var qErr, eErr error
	_ = db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		_, qErr = tx.QueryObserved(ctx, "missing_t", `SELECT * FROM missing_t`)
		_, eErr = tx.ExecObserved(ctx, "missing_t", `UPDATE missing_t SET id = 1`)
		return qErr // 错误后事务已 aborted，返回错误触发回滚即可
	})
	assertErrsError(t, "Tx.QueryObserved", qErr)
	assertErrsError(t, "Tx.ExecObserved", eErr)

	branch := db.Table("missing_compound").Field("id").Limit(1)
	_, err = branch.Union(db.Table("missing_compound").Field("id").Limit(1)).Query(ctx)
	assertErrsError(t, "CompoundQuery.Query", err)
}

func TestReviewRowIterationErrorsAndDurationObserved(t *testing.T) {
	m := &reviewMetrics{}
	ctx, db := openTestDB(t, database.WithMetrics(m))
	if _, err := db.Raw(ctx, `CREATE TABLE review_iter_uniq (
  id SERIAL PRIMARY KEY,
  code TEXT NOT NULL UNIQUE
)`); err != nil {
		t.Fatalf("建表: %v", err)
	}
	if _, err := db.Raw(ctx, `INSERT INTO review_iter_uniq (code) VALUES ('dup')`); err != nil {
		t.Fatalf("预置数据: %v", err)
	}
	m.reset()
	rows, err := db.QueryObserved(ctx, "review_iter_uniq",
		`INSERT INTO review_iter_uniq (code) VALUES ('dup') RETURNING id`)
	if err != nil {
		t.Fatalf("QueryObserved 在行迭代前不应返回约束错误: %v", err)
	}
	defer rows.Close()
	if len(m.snapshot()) != 0 {
		t.Fatalf("行未迭代/Close 前不应提前上报观测: %v", m.snapshot())
	}
	if rows.Next() {
		t.Fatal("唯一冲突时 Next 不应返回行")
	}
	iterErr := rows.Err()
	assertErrsError(t, "Rows.Err", iterErr)
	if !errors.Is(iterErr, errs.ErrUniqueViolation) {
		t.Fatalf("行迭代唯一冲突应映射 ErrUniqueViolation: %v", iterErr)
	}
	if len(m.snapshot()) != 1 {
		t.Fatalf("行迭代收尾应恰好上报一次指标: %v", m.snapshot())
	}
	rows.Close()
	if len(m.snapshot()) != 1 {
		t.Fatalf("Close 后不应重复上报: %v", m.snapshot())
	}

	// 查询耗时需包含行消费时间（pg_sleep 在 Next 阶段等待）。
	m2 := &reviewMetrics{}
	ctx2, db2 := openTestDB(t, database.WithMetrics(m2))
	rows2, err := db2.QueryObserved(ctx2, "sleep", `SELECT pg_sleep($1)`, 0.08)
	if err != nil {
		t.Fatalf("QueryObserved sleep: %v", err)
	}
	defer rows2.Close()
	if len(m2.snapshot()) != 0 {
		t.Fatalf("sleep 查询在迭代前不应上报指标: %v", m2.snapshot())
	}
	for rows2.Next() {
	}
	if err := rows2.Err(); err != nil {
		t.Fatalf("sleep Err: %v", err)
	}
	rows2.Close()
	durs := m2.snapshot()
	if len(durs) != 1 || durs[0] < 50*time.Millisecond {
		t.Fatalf("查询耗时未包含行迭代阶段: %v", durs)
	}
}
