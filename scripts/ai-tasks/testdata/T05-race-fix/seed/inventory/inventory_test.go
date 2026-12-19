package inventory

import "testing"

func TestReserveSerial(t *testing.T) {
	s := NewStock(map[string]int{"book": 5})
	if s.Available("book") != 5 {
		t.Fatal("初始库存应为 5")
	}
	if !s.Reserve("book", 2) {
		t.Fatal("库存足够时预占应成功")
	}
	if s.Available("book") != 3 {
		t.Fatalf("预占后库存应为 3，实际 %d", s.Available("book"))
	}
	if s.Reserve("book", 4) {
		t.Fatal("库存不足时预占应失败")
	}
	if s.Available("book") != 3 {
		t.Fatalf("失败预占不应扣减库存，实际 %d", s.Available("book"))
	}
	if s.Reserve("book", 0) || s.Reserve("book", -1) {
		t.Fatal("非正数量不应预占成功")
	}
}
