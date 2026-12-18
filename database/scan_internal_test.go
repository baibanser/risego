package database

import (
	"database/sql/driver"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

type scanValOK struct{}

func (scanValOK) Value() (driver.Value, error) { return int64(9), nil }

type scanValNil struct{}

func (scanValNil) Value() (driver.Value, error) { return nil, nil }

type scanValErr struct{}

func (scanValErr) Value() (driver.Value, error) { return nil, errors.New("val fail") }

type scanMoney struct{ v string }

func (m *scanMoney) Scan(src any) error {
	s, ok := src.(string)
	if !ok {
		return errors.New("bad src")
	}
	m.v = s
	return nil
}

type scanMoneyFail struct{}

func (*scanMoneyFail) Scan(any) error { return errors.New("scan fail") }

type myTime time.Time

type scanStringer interface{ String() string }

func TestScanHelperConversions(t *testing.T) {
	intCases := []struct {
		in   any
		want int64
		ok   bool
	}{
		{int(1), 1, true}, {int8(-2), -2, true}, {int16(3), 3, true}, {int32(-4), -4, true},
		{int64(5), 5, true}, {uint(6), 6, true}, {uint8(7), 7, true}, {uint16(8), 8, true},
		{uint32(9), 9, true}, {uint64(10), 10, true}, {uint64(1 << 63), 0, false}, {"x", 0, false},
	}
	for _, tc := range intCases {
		if got, ok := scanToInt64(tc.in); got != tc.want || ok != tc.ok {
			t.Fatalf("scanToInt64(%T %v)=%d,%v want %d,%v", tc.in, tc.in, got, ok, tc.want, tc.ok)
		}
	}
	uintCases := []struct {
		in   any
		want uint64
		ok   bool
	}{
		{int(1), 1, true}, {int8(-1), 0, false}, {int16(2), 2, true}, {int16(-2), 0, false},
		{int32(3), 3, true}, {int32(-3), 0, false}, {int64(4), 4, true}, {int64(-4), 0, false},
		{uint(5), 5, true}, {uint8(6), 6, true}, {uint16(7), 7, true}, {uint32(8), 8, true},
		{uint64(9), 9, true}, {"x", 0, false},
	}
	for _, tc := range uintCases {
		if got, ok := scanToUint64(tc.in); got != tc.want || ok != tc.ok {
			t.Fatalf("scanToUint64(%T %v)=%d,%v want %d,%v", tc.in, tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

func TestSetScanValueBranches(t *testing.T) {
	setErr := func(dst any, v any) error {
		return setScanValue(reflect.ValueOf(dst).Elem(), v)
	}
	mustOK := func(name string, dst any, v any) {
		t.Helper()
		if err := setErr(dst, v); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	mustErr := func(name string, dst any, v any) {
		t.Helper()
		if err := setErr(dst, v); err == nil {
			t.Fatalf("%s: 应报错", name)
		}
	}

	if err := setScanValue(reflect.ValueOf(1), 2); err == nil {
		t.Fatal("不可设置字段应报错")
	}
	var nilInt int
	mustOK("nil int", &nilInt, nil)
	var nilPtr *string
	mustOK("nil ptr", &nilPtr, nil)
	var nilSlice []byte
	mustOK("nil slice", &nilSlice, nil)
	var nilMap map[string]int
	mustOK("nil map", &nilMap, nil)
	var nilAny any
	mustOK("nil interface", &nilAny, nil)

	var i64 int64
	mustOK("valuer ok", &i64, scanValOK{})
	if i64 != 9 {
		t.Fatalf("valuer int=%d", i64)
	}
	var valNilTarget *string
	mustOK("valuer nil", &valNilTarget, scanValNil{})
	if valNilTarget != nil {
		t.Fatal("valuer nil 应置 nil")
	}
	mustErr("valuer err", &i64, scanValErr{})

	var ptrInt *int
	mustOK("ptr int", &ptrInt, int16(7))
	if ptrInt == nil || *ptrInt != 7 {
		t.Fatalf("ptr int=%v", ptrInt)
	}
	var ptrStr *string
	mustOK("ptr string", &ptrStr, "hi")
	if ptrStr == nil || *ptrStr != "hi" {
		t.Fatalf("ptr string=%v", ptrStr)
	}
	var money scanMoney
	mustOK("scanner", &money, "12.5")
	if money.v != "12.5" {
		t.Fatalf("scanner=%q", money.v)
	}
	var moneyFail scanMoneyFail
	mustErr("scanner fail", &moneyFail, "x")

	var s string
	mustOK("string []byte", &s, []byte("abc"))
	if s != "abc" {
		t.Fatalf("string=%q", s)
	}
	var uid string
	mustOK("string uuid", &uid, [16]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16})
	if uid != "01020304-0506-0708-090a-0b0c0d0e0f10" {
		t.Fatalf("uuid=%q", uid)
	}
	mustErr("string invalid", &s, 123)
	var b bool
	mustOK("bool", &b, true)
	mustErr("bool invalid", &b, "true")
	var small int8
	mustOK("int8", &small, int16(7))
	if small != 7 {
		t.Fatalf("int8=%d", small)
	}
	mustErr("int8 overflow", &small, int16(300))
	var un uint
	mustOK("uint", &un, int16(8))
	if un != 8 {
		t.Fatalf("uint=%d", un)
	}
	mustErr("uint negative", &un, int16(-1))
	var u8 uint8
	mustErr("uint8 overflow", &u8, int32(300))
	var f64 float64
	mustOK("float64", &f64, float32(2.5))
	mustErr("float invalid", &f64, "2.5")
	var tm myTime
	now := time.Now()
	mustOK("struct convertible", &tm, now)
	var at time.Time
	mustOK("struct assignable", &at, now)
	mustErr("struct invalid", &at, "now")
	var raw []byte
	mustOK("slice bytes", &raw, "xy")
	if string(raw) != "xy" {
		t.Fatalf("raw=%q", raw)
	}
	var ints []int
	mustErr("slice unsupported", &ints, "not-slice")
	var anyVal any
	mustOK("interface any", &anyVal, int32(5))
	var str scanStringer
	mustErr("interface non-empty", &str, "x")

	// 多值可赋值直接命中（AssignableTo）
	var same []byte
	mustOK("bytes assignable", &same, []byte{1, 2})
	// int 不可直接赋值但可转换：覆盖 SetInt 路径外分支
	var i8 int8
	mustErr("int8 invalid", &i8, "x")
	// 嵌套指针 / nil slice assign
	var anySlice []byte
	mustOK("slice string", &anySlice, "z")
	// 覆盖 scanFieldByIndex 指针嵌入路径（见 TestScanFieldByIndexEmbedded）
	type ptrOuter struct{ *ScanEmbedded }
	var po ptrOuter
	mustOK("ptr embedded nil", &po, nil)
	_ = po
}

func TestScanPlanErrorsAndDeepEmbedding(t *testing.T) {
	if _, err := scanPlanOf(reflect.TypeOf(0)); err == nil || !strings.Contains(err.Error(), "结构体") {
		t.Fatalf("非结构体应报错: %v", err)
	}
	type dup struct {
		A string `db:"x"`
		B string `db:"x"`
	}
	if _, err := scanPlanOf(reflect.TypeOf(dup{})); err == nil || !strings.Contains(err.Error(), "重复") {
		t.Fatalf("重复列应报错: %v", err)
	}
	type lvl3 struct {
		C int `db:"c"`
	}
	type lvl2 struct{ lvl3 }
	type lvl1 struct{ lvl2 }
	type top struct{ lvl1 }
	m, err := scanPlanOf(reflect.TypeOf(top{}))
	if err != nil {
		t.Fatalf("scanPlanOf: %v", err)
	}
	if _, ok := m["c"]; ok {
		t.Fatalf("超过嵌入深度上限的列不应登记: %v", m)
	}
}

type ScanEmbedded struct {
	V int `db:"v"`
}

func TestScanFieldByIndexEmbedded(t *testing.T) {
	type outer struct {
		*ScanEmbedded
	}
	var o outer
	fv := scanFieldByIndex(reflect.ValueOf(&o).Elem(), []int{0, 0})
	if err := setScanValue(fv, int16(5)); err != nil || o.ScanEmbedded == nil || o.V != 5 {
		t.Fatalf("嵌入指针字段分配/赋值失败: embedded=%+v err=%v", o.ScanEmbedded, err)
	}
}
