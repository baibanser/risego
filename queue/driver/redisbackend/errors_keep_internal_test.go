package redisbackend

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/baibanser/risego/v2/errs"
)

// TestWrapKeep：补充上下文时保留已标准化 *errs.Error 的 Code/Status，
// 并统一映射 context 取消/超时（ADR-100）。
func TestWrapKeep(t *testing.T) {
	if got := wrapKeep(nil, "ctx"); got != nil {
		t.Fatalf("nil 应返回 nil，得到 %v", got)
	}
	deadline := wrapKeep(fmt.Errorf("driver: %w", context.DeadlineExceeded), "ctx")
	var ee *errs.Error
	if !errors.As(deadline, &ee) || ee.Code != "timeout" || ee.Status != 504 {
		t.Fatalf("deadline 应映射 timeout/504，得到 %v", deadline)
	}
	canceled := wrapKeep(fmt.Errorf("driver: %w", context.Canceled), "ctx")
	if !errors.As(canceled, &ee) || ee.Code != "client_closed" || ee.Status != 499 {
		t.Fatalf("canceled 应映射 client_closed/499，得到 %v", canceled)
	}
	original := errs.NewError("conflict", "冲突", errs.WithStatus(409))
	if got := wrapKeep(original, "ctx"); got != original {
		t.Fatalf("已标准化错误应原样保留，得到 %v", got)
	}
	plain := wrapKeep(errors.New("boom"), "操作失败")
	if !errors.As(plain, &ee) || ee.Code != "internal_error" || ee.Status != 500 {
		t.Fatalf("裸错误应包装为 internal_error/500，得到 %v", plain)
	}
}
