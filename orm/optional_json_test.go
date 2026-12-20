package orm_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/orm"
)

type optionalJSONDTO struct {
	Name orm.Optional[string]    `json:"name"`
	Age  orm.Optional[int64]     `json:"age"`
	At   orm.Optional[time.Time] `json:"at"`
}

func TestOptionalJSONThreeState(t *testing.T) {
	var dto optionalJSONDTO
	if err := json.Unmarshal([]byte(`{"name":"alice","age":18}`), &dto); err != nil {
		t.Fatalf("UnmarshalJSON: %v", err)
	}
	name, ok := dto.Name.Get()
	if !ok || name != "alice" || !dto.Name.IsSet() || dto.Name.IsNull() {
		t.Fatalf("name 应为 Some(alice): %+v", dto.Name)
	}
	age, ok := dto.Age.Get()
	if !ok || age != 18 {
		t.Fatalf("age 应为 Some(18): %+v", dto.Age)
	}
	if dto.At.IsSet() || dto.At.IsNull() {
		t.Fatalf("缺键字段应保持 None: %+v", dto.At)
	}

	// 缺键 / 空对象不调用 UnmarshalJSON，保持 None。
	var empty optionalJSONDTO
	if err := json.Unmarshal([]byte(`{}`), &empty); err != nil {
		t.Fatalf("空对象: %v", err)
	}
	if empty.Name.IsSet() || empty.Age.IsSet() || empty.At.IsSet() {
		t.Fatalf("空对象所有字段应为 None: %+v", empty)
	}

	// 显式 null → Null，不当作零值 Some。
	var nullDTO optionalJSONDTO
	if err := json.Unmarshal([]byte(`{"name":null,"age":null}`), &nullDTO); err != nil {
		t.Fatalf("null 解码: %v", err)
	}
	if !nullDTO.Name.IsNull() || !nullDTO.Age.IsNull() {
		t.Fatalf("null 应解码为 Null: %+v", nullDTO)
	}
	if _, ok := nullDTO.Name.Get(); ok {
		t.Fatal("Null 不应返回值")
	}

	// 非法类型报错且不污染状态。
	var bad optionalJSONDTO
	if err := json.Unmarshal([]byte(`{"age":"not-int"}`), &bad); err == nil {
		t.Fatal("非法 JSON 类型应报错")
	}
	if bad.Age.IsSet() {
		t.Fatalf("解码失败不应改变原状态: %+v", bad.Age)
	}

	// time.Time 经自定义 UnmarshalJSON 正常解码。
	var tm optionalJSONDTO
	if err := json.Unmarshal([]byte(`{"at":"2026-12-19T10:00:00Z"}`), &tm); err != nil {
		t.Fatalf("time Optional 解码: %v", err)
	}
	v, ok := tm.At.Get()
	if !ok || v.IsZero() {
		t.Fatalf("time Optional 应为 Some(time): %+v", tm.At)
	}
}

func TestOptionalUnmarshalText(t *testing.T) {
	cases := []struct {
		name  string
		text  string
		check func(*testing.T, orm.Optional[string])
	}{
		{"plain", "hello", func(t *testing.T, o orm.Optional[string]) {
			v, ok := o.Get()
			if !ok || v != "hello" {
				t.Fatalf("plain Some 错误: %+v", o)
			}
		}},
		{"quoted-looking", "true", func(t *testing.T, o orm.Optional[string]) {
			v, ok := o.Get()
			if !ok || v != "true" {
				t.Fatalf("字符串 true 应保持原文: %+v", o)
			}
		}},
		{"empty-string", "", func(t *testing.T, o orm.Optional[string]) {
			v, ok := o.Get()
			if !ok || v != "" {
				t.Fatalf("空串应为 Some(\"\"): %+v", o)
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var o orm.Optional[string]
			if err := o.UnmarshalText([]byte(tc.text)); err != nil {
				t.Fatalf("UnmarshalText: %v", err)
			}
			if !o.IsSet() || o.IsNull() {
				t.Fatalf("文本绑定应为 Some: %+v", o)
			}
			tc.check(t, o)
		})
	}
	var age orm.Optional[int]
	if err := age.UnmarshalText([]byte("42")); err != nil {
		t.Fatalf("int UnmarshalText: %v", err)
	}
	if v, ok := age.Get(); !ok || v != 42 {
		t.Fatalf("int Some 错误: %+v", age)
	}
	var bad orm.Optional[int]
	if err := bad.UnmarshalText([]byte("x")); err == nil {
		t.Fatal("非法 int 文本应报错")
	}
	if bad.IsSet() {
		t.Fatalf("失败后不应改变状态: %+v", bad)
	}
}
