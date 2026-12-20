package errs_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/baibanser/risego/v2/errs"
)

func TestErrorBasic(t *testing.T) {
	e := errs.NewError("user.not_found", "用户不存在", errs.WithStatus(404))
	if e.Error() != "user.not_found: 用户不存在" {
		t.Fatalf("Error() = %q", e.Error())
	}
	if e.Code != "user.not_found" || e.Status != 404 {
		t.Fatalf("code=%q status=%d", e.Code, e.Status)
	}
}

func TestNewErrorInvalidCodePanics(t *testing.T) {
	for _, bad := range []string{"User.NotFound", "user not_found", "user..x", "user.N0t"} {
		func() {
			defer func() {
				if recover() == nil {
					t.Fatalf("NewError(%q) 应 panic", bad)
				}
			}()
			_ = errs.NewError(bad, "x")
		}()
	}
}

func TestIsByCode(t *testing.T) {
	a := errs.NewError("not_found", "中文", errs.WithStatus(404))
	if !errors.Is(a, errs.ErrNotFound) {
		t.Fatal("同业务码应 Is 命中（含中文 message 的实例）")
	}
	if errors.Is(a, errs.ErrConflict) {
		t.Fatal("不同业务码不应命中")
	}
	// 与非 errs 错误比较：不命中
	if errors.Is(a, errors.New("not_found")) {
		t.Fatal("普通 error 不应命中")
	}
}

func TestWrapChain(t *testing.T) {
	cause := errors.New("connection refused")
	w := errs.Wrap(cause, "db.deadlock", "数据库繁忙")
	if !errors.Is(w, errs.ErrDeadlock) {
		t.Fatal("wrap 后应保留业务码语义")
	}
	if !errors.Is(w, cause) {
		t.Fatal("Unwrap 应保留 cause 链")
	}
	var target *errs.Error
	if !errors.As(w, &target) || target.Message != "数据库繁忙" {
		t.Fatal("errors.As 应取回 *errs.Error")
	}
}

func TestWithMetaImmutable(t *testing.T) {
	base := errs.ErrNotFound
	m := base.WithMeta("id", 100)
	if base.Meta != nil {
		t.Fatal("原哨兵不得被修改")
	}
	if m.Meta["id"] != 100 {
		t.Fatal("副本 Meta 丢失")
	}
}

func ExampleError() {
	w := errs.Wrap(fmt.Errorf("connection refused"), "db.deadlock", "数据库繁忙")
	fmt.Println(errors.Is(w, errs.ErrDeadlock))
	// Output: true
}

// v1.7.11 P2-05：非法状态码不得写入 *Error（保持默认或前序合法值）。
func TestWithStatusRejectsInvalid(t *testing.T) {
	e := errs.NewError("x.invalid", "bad", errs.WithStatus(0))
	if e.Status != 500 {
		t.Fatalf("非法状态码应保持默认 500，实际 %d", e.Status)
	}
	e2 := errs.NewError("x.invalid", "bad", errs.WithStatus(422), errs.WithStatus(999))
	if e2.Status != 422 {
		t.Fatalf("非法状态码不应覆盖已有合法状态，实际 %d", e2.Status)
	}
}

// 组件层哨兵语义与文档 06 对齐。
func TestComponentSentinelStatuses(t *testing.T) {
	cases := []struct {
		name   string
		err    *errs.Error
		code   string
		status int
	}{
		{"ErrMiss", errs.ErrMiss, "cache.miss", 404},
		{"ErrUniqueViolation", errs.ErrUniqueViolation, "db.unique_violation", 409},
		{"ErrDeadlock", errs.ErrDeadlock, "db.deadlock", 409},
		{"ErrPayloadTooLarge", errs.ErrPayloadTooLarge, "payload_too_large", 413},
	}
	for _, c := range cases {
		if c.err.Code != c.code || c.err.Status != c.status {
			t.Fatalf("%s = {code:%q status:%d}，期望 {%q %d}", c.name, c.err.Code, c.err.Status, c.code, c.status)
		}
	}
}
