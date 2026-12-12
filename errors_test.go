package risego_test

import (
	"errors"
	"testing"

	"github.com/baibanser/risego"
	"github.com/baibanser/risego/errs"
)

// TestSentinelReexportIdentity 根包哨兵与 errs 哨兵必须是同一实例
// （re-export 而非拷贝），errors.Is 互通（ADR-001，文档 03 §6）。
func TestSentinelReexportIdentity(t *testing.T) {
	pairs := map[error]error{
		risego.ErrInvalid:      errs.ErrInvalid,
		risego.ErrNotFound:     errs.ErrNotFound,
		risego.ErrUnauthorized: errs.ErrUnauthorized,
		risego.ErrForbidden:    errs.ErrForbidden,
		risego.ErrConflict:     errs.ErrConflict,
		risego.ErrRateLimited:  errs.ErrRateLimited,
		risego.ErrTimeout:      errs.ErrTimeout,
		risego.ErrInternal:     errs.ErrInternal,
	}
	for rootSentinel, errsSentinel := range pairs {
		if rootSentinel != errsSentinel {
			t.Fatalf("%v 与 errs 哨兵不是同一实例", rootSentinel)
		}
		if !errors.Is(rootSentinel, errsSentinel) {
			t.Fatalf("errors.Is(%v, errs 同名哨兵) 不互通", rootSentinel)
		}
	}
}

// TestNewErrorWrapDelegate 根包 NewError/Wrap 委托 errs，行为一致。
func TestNewErrorWrapDelegate(t *testing.T) {
	e := risego.NewError("invalid_argument", "bad", errs.WithStatus(422))
	if e.Code != "invalid_argument" || e.Message != "bad" || e.Status != 422 {
		t.Fatalf("NewError 委托不符: %+v", e)
	}
	w := risego.Wrap(errors.New("io"), "internal_error", "读失败")
	if !errors.Is(w, errs.ErrInternal) {
		t.Fatal("Wrap 未映射 internal_error 哨兵")
	}
	var target *errs.Error
	if !errors.As(w, &target) || target.Message != "读失败" {
		t.Fatal("Wrap 结果类型/消息不符")
	}
}
