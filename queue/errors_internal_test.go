package queue

import (
	"context"
	"errors"
	"testing"

	"github.com/baibanser/risego/v2/errs"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestWrapDBErrorMapping(t *testing.T) {
	if wrapDB(nil) != nil {
		t.Fatal("nil 应返回 nil")
	}
	if err := wrapDB(&pgconn.PgError{Code: "23505"}); !errors.Is(err, errs.ErrUniqueViolation) {
		t.Fatalf("23505 应映射 unique_violation: %v", err)
	}
	for _, code := range []string{"40001", "40P01"} {
		if err := wrapDB(&pgconn.PgError{Code: code}); !errors.Is(err, errs.ErrDeadlock) {
			t.Fatalf("%s 应映射 deadlock: %v", code, err)
		}
	}
	if err := wrapDB(errors.New("boom")); err == nil || !errors.Is(err, errs.ErrInternal) {
		t.Fatalf("普通错误应映射 internal_error: %v", err)
	}
}

// 回归 B-13：队列错误映射对齐 database（超时/取消/已包装错误透传）。
func TestWrapDBContextAndPassthrough(t *testing.T) {
	if err := wrapDB(context.DeadlineExceeded); !errors.Is(err, errs.ErrTimeout) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("DeadlineExceeded 应映射 timeout 并保留原因: %v", err)
	}
	cerr := wrapDB(context.Canceled)
	var ce *errs.Error
	if !errors.As(cerr, &ce) || ce.Code != "client_closed" || ce.Status != 499 || !errors.Is(cerr, context.Canceled) {
		t.Fatalf("Canceled 应包装为 client_closed(499) 并保留原因: %#v", cerr)
	}
	inner := errs.NewError("conflict", "lease lost")
	if got := wrapDB(inner); got != inner {
		t.Fatalf("已包装 *errs.Error 应原样透传: %#v", got)
	}
}
