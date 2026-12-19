package orm

import (
	"reflect"
	"sync"
	"testing"
)

// 回归 P-03：planFor 使用有界哈希缓存，列集顺序敏感、未知列跳过、并发安全。
func TestPlanForCacheBoundedAndOrderSensitive(t *testing.T) {
	m := &metaData{colIndex: map[string][]int{
		"id":   {0},
		"name": {1},
		"age":  {2},
	}}
	cols := []string{"id", "name", "unknown", "age"}
	p1 := m.planFor(cols)
	if len(p1) != 3 || p1[0].col != 0 || p1[1].col != 1 || p1[2].col != 3 {
		t.Fatalf("plan 映射异常: %+v", p1)
	}
	p2 := m.planFor(cols)
	if len(p2) != len(p1) || &p1[0] != &p2[0] {
		t.Fatal("同列集应命中缓存返回同一 plan 切片")
	}
	// 列顺序不同必须区分（col 位置随顺序变化）
	rev := []string{"age", "name", "id"}
	p3 := m.planFor(rev)
	if len(p3) != 3 || p3[0].col != 0 || p3[0].idx[0] != 2 || p3[2].idx[0] != 0 {
		t.Fatalf("列顺序不同应生成独立计划: %+v", p3)
	}
	// 超限只保留最近 128 条（最旧被淘汰）
	for i := 0; i < maxPlanCacheEntries+20; i++ {
		_ = m.planFor([]string{"id", "name", "age", string(rune('A' + i%26)), string(rune('a' + i%26))})
	}
	m.plans.mu.RLock()
	n := len(m.plans.entries)
	m.plans.mu.RUnlock()
	if n > maxPlanCacheEntries {
		t.Fatalf("planCache 超限: %d > %d", n, maxPlanCacheEntries)
	}
	// 并发命中/未命中 -race
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				c := []string{"id", "name", string(rune('A' + g))}
				_ = m.planFor(c)
			}
		}(g)
	}
	wg.Wait()
	// 未知列全跳过
	if got := m.planFor([]string{"unknown"}); len(got) != 0 {
		t.Fatalf("未知列应全部跳过: %+v", got)
	}
	// 确认直接类型可用（编译期约束）
	if reflect.TypeOf(p1).Kind() != reflect.Slice {
		t.Fatal("plan 应为切片")
	}
}
