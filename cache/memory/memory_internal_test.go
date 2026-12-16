package memory

import (
	"context"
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

// v1.7.9：ExtendLock 后旧 generation 的到期回调不得删除已续期锁。
func TestExpireLockIgnoresOldGeneration(t *testing.T) {
	s := New()
	ctx := context.Background()
	token, ok, err := s.AcquireLock(ctx, "k", time.Minute)
	if err != nil || !ok {
		t.Fatalf("AcquireLock: ok=%v err=%v", ok, err)
	}
	cur := s.locks["k"]
	oldGen := cur.gen
	if ok, err := s.ExtendLock(ctx, "k", token, time.Minute); err != nil || !ok {
		t.Fatalf("ExtendLock: ok=%v err=%v", ok, err)
	}
	// 模拟旧 timer 回调晚到：同 token 但旧 generation 必须被忽略。
	s.expireLock("k", token, oldGen)
	if _, exists := s.locks["k"]; !exists {
		t.Fatal("旧 generation 回调误删了已续期锁")
	}
	// 当前 generation 回调仍可正常清理。
	s.expireLock("k", token, s.locks["k"].gen)
	if _, exists := s.locks["k"]; exists {
		t.Fatal("当前 generation 回调应清理锁")
	}
}
