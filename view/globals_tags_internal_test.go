package view

import "testing"

// P3-4：启用 Globals 时 struct 经 mergeData 转 map 后仍保留 json/db 标签别名。
func TestMergeDataStructKeepsTagAliases(t *testing.T) {
	type User struct {
		UserName string `json:"user_name" db:"user_name"`
		Email    string `json:"email"`
	}
	merged, err := mergeData(map[string]any{"site": "RiseGo"}, User{UserName: "tom", Email: "t@x"})
	if err != nil {
		t.Fatal(err)
	}
	m, ok := merged.(map[string]any)
	if !ok {
		t.Fatalf("mergeData 应返回 map: %T", merged)
	}
	if m["site"] != "RiseGo" {
		t.Fatalf("Globals 丢失: %v", m)
	}
	if got := m["user_name"]; got != "tom" {
		t.Fatalf("json/db 标签别名丢失: %v", m)
	}
	if got := m["UserName"]; got != "tom" {
		t.Fatalf("字段名应保留: %v", m)
	}
	// 显式数据覆盖 Globals 同名键
	merged2, err := mergeData(map[string]any{"site": "global"}, struct {
		Site string `json:"site"`
	}{Site: "explicit"})
	if err != nil {
		t.Fatal(err)
	}
	if got := merged2.(map[string]any)["site"]; got != "explicit" {
		t.Fatalf("显式字段应覆盖 Globals: %v", merged2)
	}
}
