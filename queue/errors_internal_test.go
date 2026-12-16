package queue

import (
	"errors"
	"testing"

	"github.com/baibanser/risego/errs"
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
