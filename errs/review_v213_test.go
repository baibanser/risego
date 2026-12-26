package errs_test

import (
	"testing"

	"github.com/baibanser/risego/v2/errs"
)

// U-01：已知框架通用码未显式 WithStatus 时使用统一默认 HTTP 状态。
func TestReviewV213DefaultStatusByKnownCode(t *testing.T) {
	cases := map[string]int{
		"invalid_argument": 422,
		"unauthorized":     401,
		"forbidden":        403,
		"not_found":        404,
		"conflict":         409,
		"rate_limited":     429,
		"timeout":          504,
		"internal_error":   500,
		"client_closed":    499,
	}
	for code, want := range cases {
		e := errs.NewError(code, "x")
		if e.Status != want {
			t.Fatalf("NewError(%q).Status=%d，期望 %d", code, e.Status, want)
		}
	}
	if e := errs.NewError("user.not_registered", "x"); e.Status != 500 {
		t.Fatalf("未知业务码默认应为 500，实际 %d", e.Status)
	}
	if e := errs.NewError("conflict", "x", errs.WithStatus(418)); e.Status != 418 {
		t.Fatalf("显式 WithStatus 应可覆盖默认值，实际 %d", e.Status)
	}
}
