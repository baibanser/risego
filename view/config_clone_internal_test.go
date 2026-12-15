package view

import (
	"reflect"
	"testing"
)

type cloneDummy struct{ X int }

func TestCloneGlobalsValueBranches(t *testing.T) {
	if got := cloneGlobalsValue(nil, 8, new(int)); got != nil {
		t.Fatalf("nil 应保持 nil: %v", got)
	}
	// 标量/结构体/指针/函数原样返回
	ptr := &cloneDummy{X: 1}
	fn := func() {}
	for _, v := range []any{1, "s", cloneDummy{X: 2}, ptr} {
		if got := cloneGlobalsValue(v, 8, new(int)); !reflect.DeepEqual(got, v) {
			t.Fatalf("非容器应原样返回: %#v -> %#v", v, got)
		}
	}
	if got := cloneGlobalsValue(fn, 8, new(int)); reflect.ValueOf(got).Pointer() != reflect.ValueOf(fn).Pointer() {
		t.Fatal("函数应原样返回")
	}
	// 深度/预算耗尽直接返回原值
	budget := 10
	if got := cloneGlobalsValue(map[string]any{"a": 1}, 0, &budget); got == nil {
		t.Fatal("depth<=0 应返回原值")
	}
	zeroBudget := 0
	if got := cloneGlobalsValue([]any{1}, 8, &zeroBudget); got == nil {
		t.Fatal("budget<=0 应返回原值")
	}
	// map[string]any 嵌套 + nil 元素
	nested := map[string]any{
		"m":   map[string]any{"k": "v"},
		"ls":  []any{1, nil, map[string]any{"x": "y"}},
		"s":   []string{"a", "b"},
		"ms":  map[string]string{"k": "v"},
		"nil": nil,
	}
	b := 1000
	cp := cloneGlobalsValue(nested, 16, &b)
	cm, ok := cp.(map[string]any)
	if !ok {
		t.Fatalf("应返回 map[string]any: %T", cp)
	}
	nested["m"].(map[string]any)["k"] = "changed"
	if cm["m"].(map[string]any)["k"] != "v" {
		t.Fatal("嵌套 map 未深拷贝")
	}
	// 非字符串键 map 原样返回
	intMap := map[int]string{1: "a"}
	if got := cloneGlobalsValue(intMap, 8, new(int)); !reflect.DeepEqual(got, intMap) {
		t.Fatalf("非字符串键 map 应原样返回: %v", got)
	}
	// nil slice 原样返回
	var nilSlice []any
	if got := cloneGlobalsValue(nilSlice, 8, new(int)); got == nil || !reflect.ValueOf(got).IsNil() {
		t.Fatalf("typed nil slice 应保留为 nil: %v", got)
	}
	// 数组复制
	arr := [2]any{map[string]any{"a": "b"}, 3}
	b = 1000
	gotArr, ok := cloneGlobalsValue(arr, 8, &b).([2]any)
	if !ok {
		t.Fatalf("数组类型不符: %T", gotArr)
	}
	arr[0].(map[string]any)["a"] = "changed"
	if gotArr[0].(map[string]any)["a"] != "b" {
		t.Fatal("数组内 map 未深拷贝")
	}
	// 预算耗尽发生在遍历中途：返回原值
	midMap := map[string]any{"a": 1, "b": 2, "c": 3}
	b = 2
	if got := cloneGlobalsValue(midMap, 8, &b); got == nil {
		t.Fatal("预算耗尽应返回容器原值而非 nil")
	}
	midSlice := []any{1, 2, 3, 4}
	b = 2
	if got := cloneGlobalsValue(midSlice, 8, &b); got == nil {
		t.Fatal("切片预算耗尽应返回容器原值")
	}
	midArr := [3]int{1, 2, 3}
	b = 2
	if got := cloneGlobalsValue(midArr, 8, &b); got == nil {
		t.Fatal("数组预算耗尽应返回容器原值")
	}
	// map[string]any 中 nil 值触发类型补零分支
	nilMap := map[string]any{"empty": nil}
	b = 100
	if got := cloneGlobalsValue(nilMap, 8, &b); got == nil {
		t.Fatal("含 nil 的 map 应可复制")
	}
}
