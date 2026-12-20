package risego

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/orm"
)

// ---- fillForm 直测（v1.4.0 A1 类型矩阵）----

type bindScalars struct {
	Name   string  `form:"name"`
	Age    int     `form:"age"`
	Count  int64   `form:"count"`
	Size   uint8   `form:"size"`
	Ok     bool    `form:"ok"`
	Score  float64 `form:"score"`
	Unset  string
	SkipMe string `form:"-"`
}

func TestFillFormScalars(t *testing.T) {
	var dst bindScalars
	vs := url.Values{
		"name":  {"alice"},
		"age":   {"30"},
		"count": {"-7"},
		"size":  {"3"},
		"ok":    {"true"},
		"score": {"9.5"},
	}
	if err := fillForm(vs, &dst); err != nil {
		t.Fatalf("fillForm: %v", err)
	}
	if dst.Name != "alice" || dst.Age != 30 || dst.Count != -7 || dst.Size != 3 || !dst.Ok || dst.Score != 9.5 {
		t.Fatalf("标量绑定不符: %+v", dst)
	}
	if dst.Unset != "" || dst.SkipMe != "" {
		t.Fatalf("缺键/跳过字段应保留零值: %+v", dst)
	}
}

type bindTime struct {
	At    time.Time  `form:"at"`
	Until *time.Time `form:"until"`
}

func TestFillFormTime(t *testing.T) {
	valid := "2026-12-12T10:00:00Z"
	var dst bindTime
	if err := fillForm(url.Values{"at": {valid}, "until": {valid}}, &dst); err != nil {
		t.Fatalf("fillForm: %v", err)
	}
	want, _ := time.Parse(time.RFC3339, valid)
	if !dst.At.Equal(want) {
		t.Fatalf("At=%v, want %v", dst.At, want)
	}
	if dst.Until == nil || !dst.Until.Equal(want) {
		t.Fatalf("*time.Time 绑定不符: %v", dst.Until)
	}
	// 非法值 → 报错（非静默）
	for _, bad := range []string{"not-a-time", "2026/12/12 10:00", ""} {
		var d bindTime
		err := fillForm(url.Values{"at": {bad}}, &d)
		if err == nil {
			t.Fatalf("非法时间 %q 应报错", bad)
		}
		if !strings.Contains(err.Error(), "RFC3339") {
			t.Fatalf("错误应提示 RFC3339: %v", err)
		}
	}
}

type bindInner struct {
	City string `form:"city"`
	Zip  int    `form:"zip"`
}

type bindNested struct {
	Inner bindInner
}

type bindNestedTagged struct {
	Tagged bindInner `form:"nope"` // 嵌套 struct 自身带 tag → 无条件报错（fail-fast）
}

func TestFillFormNested(t *testing.T) {
	var dst bindNested
	// 展平递归：内层字段标签匹配顶层 key
	if err := fillForm(url.Values{"city": {"BJ"}, "zip": {"100000"}}, &dst); err != nil {
		t.Fatalf("fillForm: %v", err)
	}
	if dst.Inner.City != "BJ" || dst.Inner.Zip != 100000 {
		t.Fatalf("嵌套展平不符: %+v", dst.Inner)
	}
	// 嵌套字段自身带 tag → 无条件报错（与键是否出现无关，echo 同款语义）
	err := fillForm(url.Values{"nope": {"x"}}, &bindNestedTagged{})
	if err == nil || !strings.Contains(err.Error(), "嵌套结构体不支持") {
		t.Fatalf("嵌套 struct 带 form 标签应报错: %v", err)
	}
	err = fillForm(url.Values{}, &bindNestedTagged{})
	if err == nil || !strings.Contains(err.Error(), "嵌套结构体不支持") {
		t.Fatalf("嵌套 struct 带标签应无条件报错（fail-fast）: %v", err)
	}
}

type bindSlices struct {
	IDs   []int64     `form:"ids"`
	Times []time.Time `form:"ts"`
	Pair  [2]string   `form:"pair"`
}

func TestFillFormSlicesAndArray(t *testing.T) {
	var dst bindSlices
	vs := url.Values{
		"ids":  {"1", "2", "3"},
		"ts":   {"2026-01-01T00:00:00Z", "2026-06-01T00:00:00Z"},
		"pair": {"a", "b"},
	}
	if err := fillForm(vs, &dst); err != nil {
		t.Fatalf("fillForm: %v", err)
	}
	if len(dst.IDs) != 3 || dst.IDs[0] != 1 || dst.IDs[2] != 3 {
		t.Fatalf("切片重复键不符: %v", dst.IDs)
	}
	if len(dst.Times) != 2 || dst.Times[0].IsZero() {
		t.Fatalf("time 切片不符: %v", dst.Times)
	}
	if dst.Pair[0] != "a" || dst.Pair[1] != "b" {
		t.Fatalf("数组不符: %v", dst.Pair)
	}
	// 数组长度不符 → 报错
	err := fillForm(url.Values{"pair": {"a", "b", "c"}}, &dst)
	if err == nil || !strings.Contains(err.Error(), "恰好 2 个值") {
		t.Fatalf("数组长度不符应报错: %v", err)
	}
	// 元素解析失败 → 报错并带字段路径
	err = fillForm(url.Values{"ids": {"1", "x"}}, &dst)
	if err == nil || !strings.Contains(err.Error(), "IDs") {
		t.Fatalf("切片元素解析失败应带字段路径: %v", err)
	}
}

type bindUnsupported struct {
	M map[string]string `form:"m"`
}

func TestFillFormUnsupportedErrors(t *testing.T) {
	var dst bindUnsupported
	err := fillForm(url.Values{"m": {"x"}}, &dst)
	if err == nil || !strings.Contains(err.Error(), "不支持表单绑定") {
		t.Fatalf("map 字段应报错而非静默丢弃: %v", err)
	}
	if !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("绑定错误应为 invalid_argument: %v", err)
	}
}

func TestFillFormScalarErrorUsesFieldPath(t *testing.T) {
	type m struct {
		Age int `form:"age"`
	}
	var dst m
	err := fillForm(url.Values{"age": {"abc"}}, &dst)
	if err == nil {
		t.Fatal("非整数应报错")
	}
	if !strings.Contains(err.Error(), "Age") || strings.Contains(err.Error(), "得到 \"abc\"int") {
		t.Fatalf("错误应含字段路径而非类型名: %v", err)
	}
}

// ---- Bind 端到端：表单/query 路径 + 422 契约 ----

type bindTarget struct {
	Name string    `form:"name"`
	At   time.Time `form:"at"`
	Tags []string  `form:"tags"`
}

func TestBindFormPathEndToEnd(t *testing.T) {
	app := New()
	app.Routes(func(r *Router) {
		r.Post("/bind", func(c *Context) error {
			var dst bindTarget
			if err := c.Bind(&dst); err != nil {
				return err
			}
			if dst.Name != "bob" || len(dst.Tags) != 2 || dst.Tags[1] != "b" || dst.At.IsZero() {
				t.Fatalf("表单绑定不符: %+v", dst)
			}
			return c.NoContent()
		})
	})
	body := strings.NewReader(url.Values{
		"name": {"bob"},
		"at":   {"2026-12-12T08:00:00+08:00"},
		"tags": {"a", "b"},
	}.Encode())
	req := httptest.NewRequest("POST", "/bind", body)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)
	if rec.Code != 204 {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestBindQueryPathEndToEnd(t *testing.T) {
	app := New()
	app.Routes(func(r *Router) {
		r.Get("/q", func(c *Context) error {
			var dst bindTarget
			if err := c.Bind(&dst); err != nil {
				return err
			}
			if dst.Name != "q" {
				t.Fatalf("query 绑定不符: %+v", dst)
			}
			return c.NoContent()
		})
	})
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/q?name=q", nil))
	if rec.Code != 204 {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}

// TestBindInvalidTime422 A1 契约：解析失败 → invalid_argument（422 包络），
// 修复前 errs.Wrap 默认 Status=500。
func TestBindInvalidTime422(t *testing.T) {
	app := New()
	app.Routes(func(r *Router) {
		r.Post("/bind", func(c *Context) error {
			var dst bindTime
			return c.Bind(&dst)
		})
	})
	req := httptest.NewRequest("POST", "/bind", strings.NewReader(url.Values{"at": {"bad"}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)
	if rec.Code != 422 {
		t.Fatalf("非法时间绑定应 422（修复前 500）: %d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "invalid_argument") {
		t.Fatalf("包络 code 应为 invalid_argument: %s", rec.Body.String())
	}
}

// TestBindJSONPathUnaffected JSON 分支回归：encoding/json 自带错误不变。
func TestBindJSONPathUnaffected(t *testing.T) {
	app := New()
	app.Routes(func(r *Router) {
		r.Post("/json", func(c *Context) error {
			var dst bindScalars
			return c.Bind(&dst)
		})
	})
	req := httptest.NewRequest("POST", "/json", strings.NewReader(`{"name":"x","age":"not-int"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)
	if rec.Code != 400 && rec.Code != 422 {
		t.Fatalf("JSON 非法载荷应 400/422: %d", rec.Code)
	}
	if rec.Code == http.StatusInternalServerError {
		t.Fatal("JSON 解析错误不应为 500")
	}
}

// v1.7.7 P2-08：窄整型/浮点绑定越界必须报错，不得静默截断。
func TestFillFormNarrowIntegerOverflow(t *testing.T) {
	type widths struct {
		I8  int8    `form:"i8"`
		I16 int16   `form:"i16"`
		U8  uint8   `form:"u8"`
		F32 float32 `form:"f32"`
	}
	bad := []url.Values{
		{"i8": {"999"}},
		{"i16": {"40000"}},
		{"u8": {"300"}},
		{"u8": {"-1"}},
		{"f32": {"1e40"}},
	}
	for _, vs := range bad {
		var dst widths
		if err := fillForm(vs, &dst); err == nil {
			t.Fatalf("越界值应报错: %v → %+v", vs, dst)
		}
	}
	var ok widths
	if err := fillForm(url.Values{"i8": {"-128"}, "i16": {"32767"}, "u8": {"255"}, "f32": {"3.5"}}, &ok); err != nil {
		t.Fatalf("边界合法值应通过: %v", err)
	}
	if ok.I8 != -128 || ok.I16 != 32767 || ok.U8 != 255 || ok.F32 != 3.5 {
		t.Fatalf("合法边界绑定不符: %+v", ok)
	}
}

type bindOptional struct {
	Name orm.Optional[string]    `form:"name"`
	Age  orm.Optional[int]       `form:"age"`
	At   orm.Optional[time.Time] `form:"at"`
}

func TestFillFormOptionalTextUnmarshaler(t *testing.T) {
	var dst bindOptional
	if err := fillForm(url.Values{
		"name": {"alice"},
		"age":  {"18"},
		"at":   {"2026-12-19T10:00:00Z"},
	}, &dst); err != nil {
		t.Fatalf("Optional 表单绑定: %v", err)
	}
	name, ok := dst.Name.Get()
	if !ok || name != "alice" {
		t.Fatalf("name Optional 错误: %+v", dst.Name)
	}
	age, ok := dst.Age.Get()
	if !ok || age != 18 {
		t.Fatalf("age Optional 错误: %+v", dst.Age)
	}
	at, ok := dst.At.Get()
	if !ok || at.IsZero() {
		t.Fatalf("at Optional 错误: %+v", dst.At)
	}

	var missing bindOptional
	if err := fillForm(url.Values{"name": {"bob"}}, &missing); err != nil {
		t.Fatalf("缺键 PATCH 表单: %v", err)
	}
	if !missing.Name.IsSet() || missing.Age.IsSet() || missing.At.IsSet() {
		t.Fatalf("缺键 Optional 应保持 None: %+v", missing)
	}
	var bad bindOptional
	if err := fillForm(url.Values{"age": {"bad"}}, &bad); err == nil || !strings.Contains(err.Error(), "文本解析失败") {
		t.Fatalf("非法 Optional 文本应报错: %v", err)
	}
}
