package memory

import (
	"testing"
	"time"
)

// 过期确认后若 key 已被并发 Set 替换为新条目，不得删除新值。
func TestDeleteExpiredIfSameKeepsNewValue(t *testing.T) {
	s := New()
	old := &memItem{val: []byte("old"), expiresAt: time.Now().Add(-time.Second)}
	fresh := &memItem{val: []byte("fresh")}
	s.items["k"] = fresh
	s.deleteExpiredIfSameLocked("k", old)
	if s.items["k"] != fresh {
		t.Fatal("旧快照的过期清理误删了并发写入的新值")
	}
	// 同一条目且已过期 → 删除
	s.items["k"] = old
	s.deleteExpiredIfSameLocked("k", old)
	if _, ok := s.items["k"]; ok {
		t.Fatal("同一条目过期应删除")
	}
}

func TestSweepLockedRemovesOnlyExpired(t *testing.T) {
	s := New()
	now := time.Now()
	s.items["expired"] = &memItem{expiresAt: now.Add(-time.Second)}
	s.items["permanent"] = &memItem{}
	s.items["fresh"] = &memItem{expiresAt: now.Add(time.Minute)}
	s.sweepLocked(now)
	if _, ok := s.items["expired"]; ok {
		t.Fatal("过期键应被清扫")
	}
	if _, ok := s.items["permanent"]; !ok {
		t.Fatal("永久键不应被清扫")
	}
	if _, ok := s.items["fresh"]; !ok {
		t.Fatal("未过期键不应被清扫")
	}
}
