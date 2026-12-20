package pgrecorder_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/schedule"
	"github.com/baibanser/risego/v2/schedule/pgrecorder"
)

type fakeExec struct {
	sql  string
	args []any
	err  error
}

func (f *fakeExec) Exec(ctx context.Context, sql string, args ...any) (database.Result, error) {
	f.sql = sql
	f.args = append([]any(nil), args...)
	return nil, f.err
}

func TestEnsureTableNilExec(t *testing.T) {
	if err := pgrecorder.EnsureTable(context.Background(), nil); err == nil {
		t.Fatal("nil exec 应返回错误")
	}
}

func TestRecordArgsAndNilGuard(t *testing.T) {
	fe := &fakeExec{}
	rec := pgrecorder.New(fe)
	rec.Record(context.Background(), schedule.RunRecord{
		Task: "t1", StartedAt: time.Unix(100, 0).UTC(), Duration: 1500 * time.Millisecond,
		Err: errors.New("boom"), Skipped: false,
	})
	if len(fe.args) != 5 || fe.args[0] != "t1" || fe.args[2] != int64(1500) || fe.args[3] != "boom" || fe.args[4] != false {
		t.Fatalf("Record 参数不符: %#v", fe.args)
	}
	rec.Record(context.Background(), schedule.RunRecord{Task: "skipped", StartedAt: time.Unix(100, 0).UTC(), Skipped: true})
	if fe.args[3] != nil || fe.args[4] != true {
		t.Fatalf("skipped 记录参数不符: %#v", fe.args)
	}
	// 写入失败与未初始化 exec 不 panic
	fe.err = errors.New("db down")
	rec.Record(context.Background(), schedule.RunRecord{Task: "fail-write"})
	pgrecorder.New(nil).Record(context.Background(), schedule.RunRecord{Task: "nil-exec"})
}
