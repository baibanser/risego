package database

import (
	"context"
	"errors"
	"testing"

	"github.com/baibanser/risego/v2/errs"
)

type scanErrRows struct{ err error }

func (s *scanErrRows) Next() bool             { return true }
func (s *scanErrRows) Scan(...any) error      { return s.err }
func (s *scanErrRows) Err() error             { return nil }
func (s *scanErrRows) Close()                 {}
func (s *scanErrRows) Columns() []string      { return []string{"c"} }
func (s *scanErrRows) Values() ([]any, error) { return nil, s.err }

func TestObservedRowsRecordsScanErrorInObservation(t *testing.T) {
	_, obs := startQueryObservation(context.Background(), "query", "t", "SELECT 1", nil, nil, 0)
	rows := wrapObservedRows(&scanErrRows{err: errors.New("scan boom")}, obs).(*observedRows)
	if !rows.Next() {
		t.Fatal("Next 应返回 true")
	}
	var v any
	if err := rows.Scan(&v); err == nil {
		t.Fatal("Scan 应返回错误")
	}
	if _, err := rows.Values(); err == nil {
		t.Fatal("Values 应返回错误")
	}
	rows.Close()
	if rows.Err() != nil {
		t.Fatalf("行迭代无错误时 Err 应为 nil，实际: %v", rows.Err())
	}
	if obs.finalErr == nil {
		t.Fatal("Scan/Values 错误应记入查询观测")
	}
	var ee *errs.Error
	if !errors.As(obs.finalErr, &ee) {
		t.Fatalf("观测记录应为 *errs.Error，实际 %T", obs.finalErr)
	}
}
