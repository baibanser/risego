package schema_test

import (
	"errors"
	"math"
	"testing"

	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/schema"
)

// schema 仅有 Decimal 数值列；D18/ADR-065：Column.Default 明确拒绝 float。
func TestColumnDefaultRejectsFloat(t *testing.T) {
	for _, v := range []any{float32(1.5), float64(2.5), math.NaN(), math.Inf(1), math.Inf(-1)} {
		func() {
			defer func() {
				r := recover()
				if r == nil {
					t.Fatalf("Column.Default(%T) 应 panic", v)
				}
				err, ok := r.(error)
				if !ok {
					t.Fatalf("panic 值应为 error: %T", r)
				}
				var ee *errs.Error
				if !errors.As(err, &ee) || ee.Code != "invalid_argument" {
					t.Fatalf("应为 invalid_argument *errs.Error: %v", err)
				}
			}()
			b := &schema.Builder{}
			b.Create("t", func(tb *schema.Table) {
				tb.Decimal("amount", 20, 2).Default(v)
			})
		}()
	}
	// 整数与数字字符串仍可用于 Decimal 默认值。
	b := &schema.Builder{}
	b.Create("t", func(tb *schema.Table) {
		tb.Decimal("amount", 20, 2).Default(0)
		tb.Decimal("price", 20, 2).Default("1.25")
	})
	ss := b.Statements()
	if len(ss) != 1 || !contains(ss[0], "DEFAULT 0") || !contains(ss[0], "DEFAULT 1.25") {
		t.Fatalf("整数/数字字符串默认值应保留: %v", ss)
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
