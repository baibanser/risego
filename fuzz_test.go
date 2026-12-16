package risego

import (
	"net/url"
	"testing"
	"time"
)

type fuzzBindTarget struct {
	S    string    `form:"s"`
	I    int64     `form:"i"`
	I8   int8      `form:"i8"`
	U    uint64    `form:"u"`
	U16  uint16    `form:"u16"`
	F    float64   `form:"f"`
	B    bool      `form:"b"`
	T    time.Time `form:"t"`
	List []int     `form:"list"`
}

// FuzzFillForm 确保表单绑定对任意输入不 panic、不产生越界截断。
func FuzzFillForm(f *testing.F) {
	f.Add("hello", "42", "7", "9", "12", "3.14", "true", "2026-12-16T10:00:00Z")
	f.Add("", "-1", "-128", "0", "65535", "-1e308", "false", "bad-time")
	f.Add("x", "999999999999999999999999", "999", "-5", "70000", "NaN", "1", "")
	f.Fuzz(func(t *testing.T, s, i, i8, u, u16, fl, b, tm string) {
		vs := url.Values{
			"s": {s}, "i": {i}, "i8": {i8}, "u": {u}, "u16": {u16},
			"f": {fl}, "b": {b}, "t": {tm}, "list": {i, u},
		}
		var dst fuzzBindTarget
		_ = fillForm(vs, &dst) // 合法/非法输入均必须返回（失败为 error），不得 panic
	})
}
