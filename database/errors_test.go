package database_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
	"github.com/jackc/pgx/v5/pgconn"
)

// wrapDB 错误映射（S 系列语义）：唯一冲突/序列化冲突/死锁专用码，其余 internal_error。
func TestWrapDBMapping(t *testing.T) {
	cases := []struct {
		code       string
		wantIs     error
		wantCode   string
		wantStatus int
	}{
		{"23505", errs.ErrUniqueViolation, "db.unique_violation", 409},
		{"40001", nil, "db.deadlock", 409},
		{"40P01", nil, "db.deadlock", 409},
		{"42P01", nil, "internal_error", 500}, // 其他 PG 错误 → 兜底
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
		if te, ok := err.(*errs.Error); ok {
			if te.Code != tc.wantCode {
				t.Fatalf("code %s: 业务码应 %s，实际 %s", tc.code, tc.wantCode, te.Code)
			}
			if te.Status != tc.wantStatus {
				t.Fatalf("code %s: HTTP 状态应 %d，实际 %d", tc.code, tc.wantStatus, te.Status)
			}
		}
	}
}

// v1.7.11 P1-01：上下文超时/取消失败必须先于泛化 internal_error 映射。
func TestWrapDBContextErrors(t *testing.T) {
	// DeadlineExceeded → timeout（504），且原因链保留。
	fq := &fakeQuerier{execErr: context.DeadlineExceeded}
	b := database.NewQueryBuilder("t")
	b.SetQuerierForTest(fq)
	_, err := b.Where("id", 1).Update(context.Background(), map[string]any{"x": 1})
	if !errors.Is(err, errs.ErrTimeout) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("超时应映射 errs.ErrTimeout 且保留 DeadlineExceeded: %v", err)
	}
	var ee *errs.Error
	if !errors.As(err, &ee) || ee.Code != "timeout" || ee.Status != 504 {
		t.Fatalf("超时错误类型/状态不符: %#v", err)
	}
	// 已包装的上下文超时同样归一化为 timeout。
	if got := database.WrapError(fmt.Errorf("query: %w", context.DeadlineExceeded)); !errors.Is(got, errs.ErrTimeout) {
		t.Fatalf("包装后的 DeadlineExceeded 应归一化为 timeout: %v", got)
	}

	// Canceled → 保留取消语义（供 HTTP 层映射 499），不降级为 internal_error。
	fq2 := &fakeQuerier{execErr: context.Canceled}
	b2 := database.NewQueryBuilder("t")
	b2.SetQuerierForTest(fq2)
	_, err = b2.Where("id", 1).Update(context.Background(), map[string]any{"x": 1})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("取消应保留 context.Canceled: %v", err)
	}
	if errors.Is(err, errs.ErrInternal) {
		t.Fatalf("取消不得映射为 internal_error: %v", err)
	}
	var ce *errs.Error
	if !errors.As(err, &ce) || ce.Code != "client_closed" || ce.Status != 499 {
		t.Fatalf("取消应包装为 *errs.Error(client_closed,499): %#v", err)
	}
}
