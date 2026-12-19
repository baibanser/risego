package orm

import (
	"math"
	"testing"
)

// 回归：驱动整数转换覆盖全部有符号/无符号位宽与溢出拒绝分支。
func TestIntegerConversionHelpers(t *testing.T) {
	const maxInt = int64(math.MaxInt64)
	casesSign := []struct {
		name string
		v    any
		want int64
		ok   bool
	}{
		{"int", int(1), 1, true},
		{"int8", int8(-8), -8, true},
		{"int16", int16(-16), -16, true},
		{"int32", int32(-32), -32, true},
		{"int64", int64(-64), -64, true},
		{"uint", uint(7), 7, true},
		{"uint-max", uint(maxInt), maxInt, true},
		{"uint64", uint64(9), 9, true},
		{"uint8", uint8(8), 8, true},
		{"uint16", uint16(16), 16, true},
		{"uint32", uint32(32), 32, true},
		{"uint-overflow", uint(uint64(maxInt) + 1), 0, false},
		{"uint64-overflow", uint64(math.MaxUint64), 0, false},
		{"string", "7", 0, false},
	}
	for _, tc := range casesSign {
		n, ok := toInt64(tc.v)
		if ok != tc.ok || (ok && n != tc.want) {
			t.Fatalf("toInt64(%s=%T)=%d,%v want %d,%v", tc.name, tc.v, n, ok, tc.want, tc.ok)
		}
	}

	casesUnsigned := []struct {
		name string
		v    any
		want uint64
		ok   bool
	}{
		{"int", int(1), 1, true},
		{"int-negative", int(-1), 0, false},
		{"int8", int8(8), 8, true},
		{"int8-negative", int8(-8), 0, false},
		{"int16", int16(16), 16, true},
		{"int16-negative", int16(-16), 0, false},
		{"int32", int32(32), 32, true},
		{"int32-negative", int32(-32), 0, false},
		{"int64", int64(64), 64, true},
		{"int64-negative", int64(-64), 0, false},
		{"uint", uint(7), 7, true},
		{"uint8", uint8(8), 8, true},
		{"uint16", uint16(16), 16, true},
		{"uint32", uint32(32), 32, true},
		{"uint64", uint64(64), 64, true},
		{"string", "7", 0, false},
	}
	for _, tc := range casesUnsigned {
		u, ok := toUint64(tc.v)
		if ok != tc.ok || (ok && u != tc.want) {
			t.Fatalf("toUint64(%s=%T)=%d,%v want %d,%v", tc.name, tc.v, u, ok, tc.want, tc.ok)
		}
	}
}
