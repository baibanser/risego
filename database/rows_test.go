package database

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
)

type fakePGXRows struct {
	cols []pgconn.FieldDescription
	vals [][]any
	idx  int
}

func (f *fakePGXRows) Next() bool {
	if f.idx >= len(f.vals) {
		return false
	}
	f.idx++
	return true
}
func (f *fakePGXRows) Scan(dest ...any) error                       { return nil }
func (f *fakePGXRows) Values() ([]any, error)                       { return f.vals[f.idx-1], nil }
func (f *fakePGXRows) RawValues() [][]byte                          { return nil }
func (f *fakePGXRows) FieldDescriptions() []pgconn.FieldDescription { return f.cols }
func (f *fakePGXRows) CommandTag() pgconn.CommandTag                { return pgconn.NewCommandTag("") }
func (f *fakePGXRows) Connection() *pgx.Conn                        { return nil }
func (f *fakePGXRows) Err() error                                   { return errors.New("stop") }
func (f *fakePGXRows) Close()                                       {}
func (f *fakePGXRows) Conn() *pgx.Conn                              { return nil }
func (f *fakePGXRows) TypeMap() *pgtype.Map                         { return nil }

func TestAdaptRows(t *testing.T) {
	if got := AdaptRows(nil); got != nil {
		t.Fatal("nil pgx.Rows 应适配为 nil")
	}
	fr := &fakePGXRows{
		cols: []pgconn.FieldDescription{{Name: "id"}, {Name: "name"}},
		vals: [][]any{{int64(1), "a"}, {int64(2), "b"}},
	}
	r := AdaptRows(fr)
	if cols := r.Columns(); len(cols) != 2 || cols[0] != "id" || cols[1] != "name" {
		t.Fatalf("Columns 不符: %v", cols)
	}
	var rows int
	for r.Next() {
		vals, err := r.Values()
		if err != nil || len(vals) != 2 {
			t.Fatalf("Values: %v %v", vals, err)
		}
		rows++
	}
	if rows != 2 {
		t.Fatalf("行数不符: %d", rows)
	}
	if r.Err() == nil {
		t.Fatal("Err 应透传")
	}
	r.Close()
}

func TestAdaptResult(t *testing.T) {
	if got := AdaptResult(pgconn.NewCommandTag("UPDATE 3")).RowsAffected(); got != 3 {
		t.Fatalf("RowsAffected=%d, want 3", got)
	}
}
