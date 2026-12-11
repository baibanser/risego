package database_test

import (
	"context"
	"errors"
	"testing"

	"github.com/baibanser/risego/database"
	"github.com/baibanser/risego/errs"
	"github.com/jackc/pgx/v5/pgconn"
)

// wrapDB 错误映射（S 系列语义）：唯一冲突/序列化冲突/死锁专用码，其余 internal_error。
func TestWrapDBMapping(t *testing.T) {
	cases := []struct {
		code     string
		wantIs   error
		wantCode string
	}{
		{"23505", errs.ErrUniqueViolation, "db.unique_violation"},
		{"40001", nil, "db.deadlock"},
		{"40P01", nil, "db.deadlock"},
		{"42P01", nil, "internal_error"}, // 其他 PG 错误 → 兜底
	}
	for _, tc := range cases {
		fq := &fakeQuerier{}
		b := database.NewQueryBuilder("t")
		b.SetQuerierForTest(fq)
		fq.execErr = &pgconn.PgError{Code: tc.code, Message: "pg says"}
		_, err := b.Where("id", 1).Update(context.Background(), map[string]any{"x": 1})
		if err == nil {
			t.Fatalf("code %s 应产生错误", tc.code)
		}
		if tc.wantIs != nil && !errors.Is(err, tc.wantIs) {
			t.Fatalf("code %s: 应映射 %v，实际 %v", tc.code, tc.wantIs, err)
		}
		if te, ok := err.(*errs.Error); ok && te.Code != tc.wantCode {
			t.Fatalf("code %s: 业务码应 %s，实际 %s", tc.code, tc.wantCode, te.Code)
		}
	}
}
