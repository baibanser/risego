package fieldmap_test

import (
	"database/sql/driver"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/internal/fieldmap"
)

type sameValuer string

func (s sameValuer) Value() (driver.Value, error) { return "converted", nil }

type badValuer struct{}

func (badValuer) Value() (driver.Value, error) { return nil, errors.New("valuer boom") }

type scanRecorder struct{ got string }

func (s *scanRecorder) Scan(v any) error {
	s.got = fmt.Sprint(v)
	return nil
}

type scanFailer struct{}

func (*scanFailer) Scan(any) error { return errors.New("scan boom") }

func setInto(dst any, src any, opt fieldmap.Options) error {
	return fieldmap.SetValue(reflect.ValueOf(dst).Elem(), src, opt)
}

func kindOf(t *testing.T, err error) fieldmap.OpKind {
	t.Helper()
	var oe *fieldmap.OpError
	if !errors.As(err, &oe) {
		t.Fatalf("应返回 *fieldmap.OpError: %v", err)
	}
	return oe.Kind
}

func TestNilAndNotSettable(t *testing.T) {
	p := new(int)
	if err := setInto(&p, nil, fieldmap.Options{}); err != nil || p != nil {
		t.Fatalf("nil -> pointer 应置零: p=%v err=%v", p, err)
	}
	var m map[string]int
	if err := setInto(&m, nil, fieldmap.Options{}); err != nil || m != nil {
		t.Fatalf("nil -> map 应置零: %v %v", m, err)
	}
	var s []int
	if err := setInto(&s, nil, fieldmap.Options{}); err != nil || s != nil {
		t.Fatalf("nil -> slice 应置零: %v %v", s, err)
	}
	var i any = "x"
	if err := setInto(&i, nil, fieldmap.Options{}); err != nil || i != nil {
		t.Fatalf("nil -> interface 应置零: %v %v", i, err)
	}
	n := 7
	if err := setInto(&n, nil, fieldmap.Options{}); err != nil || n != 7 {
		t.Fatalf("nil -> 标量应保持零值不变: n=%d err=%v", n, err)
	}
	unexported := struct{ x int }{1}
	fv := reflect.ValueOf(&unexported).Elem().Field(0)
	err := fieldmap.SetValue(fv, 2, fieldmap.Options{})
	if err == nil || kindOf(t, err) != fieldmap.KindNotSettable {
		t.Fatalf("不可设置字段应返回 KindNotSettable: %v", err)
	}
}

func TestValuerOrderByOptions(t *testing.T) {
	// ORM 默认：同型直赋先于 Valuer。
	dst := sameValuer("direct")
	if err := setInto(&dst, sameValuer("direct"), fieldmap.Options{}); err != nil || dst != "direct" {
		t.Fatalf("同型应先于 Valuer 直赋: dst=%q err=%v", dst, err)
	}
	// raw Scan 策略：Valuer 先执行，再走字符串转换。
	dst2 := sameValuer("direct")
	if err := setInto(&dst2, sameValuer("direct"), fieldmap.Options{ValuerBeforeSameType: true, Assignable: true}); err != nil || dst2 != "converted" {
		t.Fatalf("ValuerBeforeSameType 应调用 Valuer: dst=%q err=%v", dst2, err)
	}
}

func TestValuerAndScannerErrors(t *testing.T) {
	var s string
	err := setInto(&s, badValuer{}, fieldmap.Options{})
	if err == nil || kindOf(t, err) != fieldmap.KindValuer || !strings.Contains(err.Error(), "valuer boom") {
		t.Fatalf("Valuer 错误应保留 cause 与 KindValuer: %v", err)
	}
	var rec scanRecorder
	if err := setInto(&rec, "abc", fieldmap.Options{}); err != nil || rec.got != "abc" {
		t.Fatalf("Scanner 应被调用: got=%q err=%v", rec.got, err)
	}
	var sf scanFailer
	err = setInto(&sf, "abc", fieldmap.Options{})
	if err == nil || kindOf(t, err) != fieldmap.KindScanner || !strings.Contains(err.Error(), "scan boom") {
		t.Fatalf("Scanner 错误应保留 cause 与 KindScanner: %v", err)
	}
}

func TestPointerAndKindConversions(t *testing.T) {
	var p *int
	if err := setInto(&p, int64(42), fieldmap.Options{}); err != nil || p == nil || *p != 42 {
		t.Fatalf("int64 -> *int 应分配并赋值: p=%v err=%v", p, err)
	}
	var i8 int8
	if err := setInto(&i8, int16(300), fieldmap.Options{}); err == nil || kindOf(t, err) != fieldmap.KindConvert {
		t.Fatalf("int16(300) -> int8 应溢出失败: err=%v", err)
	}
	var u uint
	if err := setInto(&u, int64(-1), fieldmap.Options{}); err == nil || kindOf(t, err) != fieldmap.KindConvert {
		t.Fatalf("负数 -> uint 应失败: err=%v", err)
	}
	var i64 int64
	if err := setInto(&i64, uint64(1)<<63, fieldmap.Options{}); err == nil || kindOf(t, err) != fieldmap.KindConvert {
		t.Fatalf("uint64>max -> int64 应失败: err=%v", err)
	}
	var str string
	if err := setInto(&str, []byte("hi"), fieldmap.Options{}); err != nil || str != "hi" {
		t.Fatalf("[]byte -> string: %q %v", str, err)
	}
	uuid := [16]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}
	if err := setInto(&str, uuid, fieldmap.Options{}); err != nil || str != "01020304-0506-0708-090a-0b0c0d0e0f10" {
		t.Fatalf("UUID [16]byte -> string: %q %v", str, err)
	}
	var b bool
	if err := setInto(&b, true, fieldmap.Options{}); err != nil || !b {
		t.Fatalf("bool: %v %v", b, err)
	}
	type myTime time.Time
	tm := time.Date(2026, 12, 19, 1, 2, 3, 0, time.UTC)
	var mt myTime
	if err := setInto(&mt, tm, fieldmap.Options{}); err != nil || time.Time(mt) != tm {
		t.Fatalf("struct ConvertibleTo: %v %v", mt, err)
	}
	var bs []byte
	if err := setInto(&bs, "bytes", fieldmap.Options{}); err != nil || string(bs) != "bytes" {
		t.Fatalf("string -> []byte: %q %v", bs, err)
	}
}

func TestFloatAndEmptyInterfaceOptions(t *testing.T) {
	var f64 float64
	// 同型直赋属于 ORM 基础语义；跨 float 位宽转换需要 AllowFloat。
	if err := setInto(&f64, float64(1.5), fieldmap.Options{}); err != nil || f64 != 1.5 {
		t.Fatalf("同型 float 直赋应通过: %v %v", f64, err)
	}
	if err := setInto(&f64, float32(1.5), fieldmap.Options{}); err == nil || kindOf(t, err) != fieldmap.KindConvert {
		t.Fatalf("ORM 策略不应接受 float target 转换: err=%v", err)
	}
	if err := setInto(&f64, float32(1.5), fieldmap.Options{AllowFloat: true}); err != nil || f64 != 1.5 {
		t.Fatalf("AllowFloat 应接受 float32: %v %v", f64, err)
	}
	var anyDst any
	if err := setInto(&anyDst, "x", fieldmap.Options{}); err == nil || kindOf(t, err) != fieldmap.KindConvert {
		t.Fatalf("ORM 策略不应写入空接口: err=%v", err)
	}
	if err := setInto(&anyDst, "x", fieldmap.Options{AllowEmptyInterface: true}); err != nil || anyDst != "x" {
		t.Fatalf("AllowEmptyInterface 应接受任意值: %v %v", anyDst, err)
	}
	var nc interface{ Foo() }
	if err := setInto(&nc, "x", fieldmap.Options{AllowEmptyInterface: true}); err == nil || kindOf(t, err) != fieldmap.KindConvert {
		t.Fatalf("非空接口不应被赋值: err=%v", err)
	}
}

func TestIntHelpers(t *testing.T) {
	if n, ok := fieldmap.ToInt64(uint64(1)<<63 - 1); !ok || n != 1<<63-1 {
		t.Fatalf("ToInt64 边界失败: %d %v", n, ok)
	}
	if _, ok := fieldmap.ToInt64(uint64(1) << 63); ok {
		t.Fatal("ToInt64 应拒绝 > max int64")
	}
	if _, ok := fieldmap.ToInt64("12"); ok {
		t.Fatal("ToInt64 应拒绝字符串")
	}
	if _, ok := fieldmap.ToUint64(int64(-1)); ok {
		t.Fatal("ToUint64 应拒绝负数")
	}
	if u, ok := fieldmap.ToUint64(uint32(9)); !ok || u != 9 {
		t.Fatalf("ToUint64 正常值: %d %v", u, ok)
	}
}

func TestSliceElementConversion(t *testing.T) {
	var strs []string
	if err := setInto(&strs, []any{"a", "b,c", ""}, fieldmap.Options{}); err != nil || fmt.Sprint(strs) != "[a b,c ]" {
		t.Fatalf("[]any -> []string 失败: %#v err=%v", strs, err)
	}
	var i32 []int32
	if err := setInto(&i32, []any{int64(1), int(2), int32(3)}, fieldmap.Options{}); err != nil || fmt.Sprint(i32) != "[1 2 3]" {
		t.Fatalf("[]any -> []int32 失败: %#v err=%v", i32, err)
	}
	var i64 []int64
	if err := setInto(&i64, []int32{4, 5}, fieldmap.Options{}); err != nil || fmt.Sprint(i64) != "[4 5]" {
		t.Fatalf("[]int32 -> []int64 失败: %#v err=%v", i64, err)
	}
	var arr []string
	if err := setInto(&arr, [2]string{"x", "y"}, fieldmap.Options{}); err != nil || fmt.Sprint(arr) != "[x y]" {
		t.Fatalf("数组 -> []string 失败: %#v err=%v", arr, err)
	}
	// 元素转换失败必须整体报 KindConvert，不留下部分写入。
	orig := []int8{9}
	if err := setInto(&orig, []any{int64(1), int64(128)}, fieldmap.Options{}); err == nil || kindOf(t, err) != fieldmap.KindConvert {
		t.Fatalf("元素溢出应 KindConvert: %v", err)
	}
	if len(orig) != 1 || orig[0] != 9 {
		t.Fatalf("失败时不应部分写入: %#v", orig)
	}
	var bad []int
	if err := setInto(&bad, map[string]int{"a": 1}, fieldmap.Options{}); err == nil || kindOf(t, err) != fieldmap.KindConvert {
		t.Fatalf("非数组源到 slice 应 KindConvert: %v", err)
	}
}
