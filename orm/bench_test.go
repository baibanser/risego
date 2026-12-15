package orm

import (
	"testing"
	"time"
)

// benchRow 20 字段模型（总纲 §13.3 预算：单行映射 < 2µs，< 8 allocs）。
type benchRow struct {
	Model
	F01 string    `db:"f01"`
	F02 string    `db:"f02"`
	F03 string    `db:"f03"`
	F04 string    `db:"f04"`
	F05 int64     `db:"f05"`
	F06 int64     `db:"f06"`
	F07 int64     `db:"f07"`
	F08 int64     `db:"f08"`
	F09 bool      `db:"f09"`
	F10 bool      `db:"f10"`
	F11 time.Time `db:"f11"`
	F12 time.Time `db:"f12"`
	F13 string    `db:"f13"`
	F14 string    `db:"f14"`
	F15 string    `db:"f15"`
	F16 string    `db:"f16"`
	F17 int64     `db:"f17"`
	F18 int64     `db:"f18"`
	F19 string    `db:"f19"`
	F20 string    `db:"f20"`
}

// benchRows database.Rows 测试实现（内部包）。
type benchRows struct {
	cols []string
	data [][]any
	i    int
}

func (r *benchRows) Next() bool {
	if r.i >= len(r.data) {
		return false
	}
	r.i++
	return true
}
func (r *benchRows) Scan(dest ...any) error { return nil }
func (r *benchRows) Values() ([]any, error) { return r.data[r.i-1], nil }
func (r *benchRows) Columns() []string      { return r.cols }
func (r *benchRows) Err() error             { return nil }
func (r *benchRows) Close()                 {}

// BenchmarkORMMapRow 映射基准（v0.6.0 退出标准：<2µs，<8 allocs）。
func BenchmarkORMMapRow(b *testing.B) {
	meta, err := parseMeta[benchRow](metaOptions{})
	if err != nil {
		b.Fatal(err)
	}
	names := []string{"id", "created_at", "updated_at",
		"f01", "f02", "f03", "f04", "f05", "f06", "f07", "f08", "f09", "f10",
		"f11", "f12", "f13", "f14", "f15", "f16", "f17", "f18", "f19", "f20"}
	now := time.Now()
	data := [][]any{{
		int64(1), now, now,
		"a", "b", "c", "d",
		int64(1), int64(2), int64(3), int64(4),
		true, false,
		now, now,
		"e", "f", "g", "h",
		int64(5), int64(6), "i", "j",
	}}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rows := &benchRows{cols: names, data: data}
		if _, err := mapRows[benchRow](rows, meta); err != nil {
			b.Fatal(err)
		}
	}
}
