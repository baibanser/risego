package database_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
)

type scanFakeRows struct {
	cols []string
	vals [][]any
	i    int
	err  error
}

func (r *scanFakeRows) Next() bool {
	if r.i >= len(r.vals) {
		return false
	}
	r.i++
	return true
}
func (r *scanFakeRows) Columns() []string      { return r.cols }
func (r *scanFakeRows) Values() ([]any, error) { return r.vals[r.i-1], nil }
func (r *scanFakeRows) Scan(dest ...any) error { return nil }
func (r *scanFakeRows) Err() error             { return r.err }
func (r *scanFakeRows) Close()                 {}

type scanRow struct {
	ID      int64     `db:"id"`
	Name    string    `db:"full_name"`
	Small   int       `db:"small"`
	Count   uint      `db:"count"`
	OK      bool      `db:"ok"`
	Amount  float64   `db:"amount"`
	At      time.Time `db:"at"`
	Note    *string   `db:"note"`
	UID     string    `db:"uid"`
	Raw     []byte    `db:"raw"`
	Ignored string    `db:"-"`
}

// R-13：database.Scan[T] 类型化行集映射（int16→int、[]byte→string、UUID、指针、NULL）。
func TestScanTypedRows(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	var uid [16]byte
	for i := range uid {
		uid[i] = byte(i + 1)
	}
	rows := &scanFakeRows{
		cols: []string{"id", "full_name", "small", "count", "ok", "amount", "at", "note", "uid", "raw", "extra"},
		vals: [][]any{
			{int64(1), []byte("alice"), int16(7), int32(3), true, float32(2.5), now, nil, uid, []byte{1, 2}, "ignored-column"},
			{int64(2), "bob", int32(8), int64(4), false, float64(3.5), now, "hi", uid, "bytes", nil},
		},
	}
	got, err := database.Scan[scanRow](rows)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("应返回 2 行，实际 %d", len(got))
	}
	r := got[0]
	if r.ID != 1 || r.Name != "alice" || r.Small != 7 || r.Count != 3 || !r.OK ||
		r.Amount != 2.5 || !r.At.Equal(now) || r.Note != nil ||
		r.UID != "01020304-0506-0708-090a-0b0c0d0e0f10" || string(r.Raw) != "\x01\x02" || r.Ignored != "" {
		t.Fatalf("第一行映射不符: %+v", r)
	}
	if got[1].Note == nil || *got[1].Note != "hi" || string(got[1].Raw) != "bytes" || got[1].Name != "bob" {
		t.Fatalf("第二行映射不符: %+v", got[1])
	}
}

type scanSmall struct {
	Small int8 `db:"small"`
}

func TestScanTypedRowsValidation(t *testing.T) {
	rows := &scanFakeRows{cols: []string{"small"}, vals: [][]any{{int32(300)}}}
	var ee *errs.Error
	if _, err := database.Scan[scanSmall](rows); err == nil || !errors.As(err, &ee) || !errors.Is(err, errs.ErrInternal) || !strings.Contains(err.Error(), `列 "small" 扫描失败`) {
		t.Fatalf("溢出列应返回带列上下文的 internal_error(*errs.Error): %v", err)
	}
	if _, err := database.Scan[scanSmall](nil); err == nil {
		t.Fatal("nil Rows 应报错")
	}
	if _, err := database.QueryAs[scanSmall](context.Background(), nil, "select 1"); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("nil Executor 应报 invalid_argument: %v", err)
	}
}

type scanFakeExec struct{ rows database.Rows }

func (f scanFakeExec) Table(string) *database.QueryBuilder { return database.NewQueryBuilder("x") }
func (f scanFakeExec) Query(context.Context, string, ...any) (database.Rows, error) {
	return f.rows, nil
}
func (f scanFakeExec) Exec(context.Context, string, ...any) (database.Result, error) {
	return nil, nil
}

func TestQueryAsTypedRows(t *testing.T) {
	rows := &scanFakeRows{cols: []string{"small"}, vals: [][]any{{int16(5)}}}
	got, err := database.QueryAs[scanSmall](context.Background(), scanFakeExec{rows: rows}, "select small")
	if err != nil || len(got) != 1 || got[0].Small != 5 {
		t.Fatalf("QueryAs 结果不符: %+v err=%v", got, err)
	}
}

type ScanInner struct {
	Note string `db:"note"`
}

type scanSnakeOuter struct {
	ScanInner
	TotalCount int
}

type scanDup struct {
	A string `db:"x"`
	B string `db:"x"`
}

type scanErrExec struct{ err error }

func (f scanErrExec) Table(string) *database.QueryBuilder { return database.NewQueryBuilder("x") }
func (f scanErrExec) Query(context.Context, string, ...any) (database.Rows, error) {
	return nil, f.err
}
func (f scanErrExec) Exec(context.Context, string, ...any) (database.Result, error) {
	return nil, nil
}

func TestScanErrorsAndEmbeddedSnakeCase(t *testing.T) {
	rows := &scanFakeRows{cols: []string{"total_count", "note"}, vals: [][]any{{int32(9), "n"}}}
	got, err := database.Scan[scanSnakeOuter](rows)
	if err != nil || len(got) != 1 || got[0].TotalCount != 9 || got[0].Note != "n" {
		t.Fatalf("嵌入/蛇形列映射不符: %+v err=%v", got, err)
	}
	if _, err := database.Scan[scanDup](&scanFakeRows{cols: []string{"x"}, vals: [][]any{{"a"}}}); err == nil {
		t.Fatal("重复列映射应报错")
	}
	if _, err := database.Scan[int](&scanFakeRows{cols: []string{"x"}, vals: [][]any{{1}}}); err == nil {
		t.Fatal("非结构体目标应报错")
	}
	if _, err := database.Scan[scanSmall](&scanFakeRows{cols: []string{"a", "b"}, vals: [][]any{{1}}}); err == nil || !strings.Contains(err.Error(), "列数") {
		t.Fatalf("列数不一致应报错: %v", err)
	}
	rowsErr := errors.New("rows err")
	if _, err := database.Scan[scanSmall](&scanFakeRows{err: rowsErr}); err == nil || !errors.Is(err, rowsErr) {
		t.Fatalf("Rows.Err 应传播（保留 cause 链）: %v", err)
	}
	if _, err := database.QueryAs[scanSmall](context.Background(), scanErrExec{err: errors.New("query err")}, "select 1"); err == nil {
		t.Fatal("QueryAs 查询错误应传播")
	}
	if _, err := database.QueryAs[scanSmall](context.Background(), scanFakeExec{}, "select 1"); err == nil {
		t.Fatal("QueryAs 空行集应报错")
	}
}

type scanExtraTypes struct {
	_   string
	F   float32 `db:"f"`
	U16 uint16  `db:"u16"`
	U32 uint32  `db:"u32"`
	U64 uint64  `db:"u64"`
	I8  int8    `db:"i8"`
}

func TestScanFloatUnsignedAndUnexportedField(t *testing.T) {
	rows := &scanFakeRows{cols: []string{"f", "u16", "u32", "u64", "i8"},
		vals: [][]any{{float64(1.5), int16(7), int32(8), int64(9), int16(-3)}}}
	got, err := database.Scan[scanExtraTypes](rows)
	if err != nil || len(got) != 1 || got[0].F != 1.5 || got[0].U16 != 7 || got[0].U32 != 8 || got[0].U64 != 9 || got[0].I8 != -3 {
		t.Fatalf("扩展标量映射不符: %+v err=%v", got, err)
	}
}
