package orm_test

import (
	"context"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/orm"
)

type mappingProbe struct {
	ID  int64  `db:"id"`
	I   int    `db:"i"`
	I8  int8   `db:"i8"`
	I16 int16  `db:"i16"`
	I32 int32  `db:"i32"`
	I64 int64  `db:"i64"`
	U   uint   `db:"u"`
	U8  uint8  `db:"u8"`
	U16 uint16 `db:"u16"`
	U32 uint32 `db:"u32"`
	U64 uint64 `db:"u64"`
}

func (mappingProbe) TableName() string { return "mapping_probe" }

func findProbe(t *testing.T, col string, val any) (*mappingProbe, error) {
	t.Helper()
	fe := &fakeExec{queryFn: func(string, []any) (database.Rows, error) {
		return rowsOf([]string{"id", col}, [][]any{{int64(1), val}}), nil
	}}
	return orm.New[mappingProbe](fe).Find(context.Background(), 1)
}

// R-01：pgx 的 int2(int16)/int4(int32)/int8(int64) 驱动值必须安全映射到各类 Go 整数字段。
func TestMappingIntegerConversionMatrix(t *testing.T) {
	cases := []struct {
		name string
		col  string
		val  any
		got  func(*mappingProbe) bool
		want string
	}{
		{name: "int<-int16", col: "i", val: int16(7), got: func(m *mappingProbe) bool { return m.I == 7 }},
		{name: "int8<-int16", col: "i8", val: int16(-8), got: func(m *mappingProbe) bool { return m.I8 == -8 }},
		{name: "int16<-int32", col: "i16", val: int32(-1600), got: func(m *mappingProbe) bool { return m.I16 == -1600 }},
		{name: "int32<-int64", col: "i32", val: int64(32), got: func(m *mappingProbe) bool { return m.I32 == 32 }},
		{name: "int64<-int32", col: "i64", val: int32(64), got: func(m *mappingProbe) bool { return m.I64 == 64 }},
		{name: "uint<-int16", col: "u", val: int16(9), got: func(m *mappingProbe) bool { return m.U == 9 }},
		{name: "uint8<-int64", col: "u8", val: int64(8), got: func(m *mappingProbe) bool { return m.U8 == 8 }},
		{name: "uint16<-int32", col: "u16", val: int32(16), got: func(m *mappingProbe) bool { return m.U16 == 16 }},
		{name: "uint32<-int64", col: "u32", val: int64(32), got: func(m *mappingProbe) bool { return m.U32 == 32 }},
		{name: "uint64<-int64", col: "u64", val: int64(64), got: func(m *mappingProbe) bool { return m.U64 == 64 }},
		{name: "int<-uint16", col: "i", val: uint16(11), got: func(m *mappingProbe) bool { return m.I == 11 }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := findProbe(t, tc.col, tc.val)
			if err != nil {
				t.Fatalf("映射失败: %v", err)
			}
			if got == nil || !tc.got(got) {
				t.Fatalf("映射结果不符: %+v", got)
			}
		})
	}
}

func TestMappingIntegerRejectsInvalidValues(t *testing.T) {
	cases := []struct {
		name    string
		col     string
		val     any
		wantCol string
	}{
		{name: "negative-to-uint", col: "u", val: int16(-1), wantCol: `"u"`},
		{name: "overflow-int8", col: "i8", val: int16(300), wantCol: `"i8"`},
		{name: "overflow-uint8", col: "u8", val: int32(300), wantCol: `"u8"`},
		{name: "overflow-int64-from-uint64", col: "i64", val: uint64(1 << 63), wantCol: `"i64"`},
		{name: "string-to-int", col: "i", val: "7", wantCol: `"i"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := findProbe(t, tc.col, tc.val)
			if err == nil {
				t.Fatalf("非法整数映射应失败，实际结果 %+v", got)
			}
			if !strings.Contains(err.Error(), "列 "+tc.wantCol+" 映射失败") {
				t.Fatalf("错误应带列上下文 %s，实际 %v", tc.wantCol, err)
			}
		})
	}
}
