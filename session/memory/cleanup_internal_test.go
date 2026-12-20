package memory

import (
	"context"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/session"
)

// 过期间条目（含未被访问的）应由惰性清扫删除，避免内存持续增长。
func TestExpiredEntriesSwept(t *testing.T) {
	ctx := context.Background()
	s := New()
	oldSweepOps := sweepEveryOps
	sweepEveryOps = 1
	defer func() { sweepEveryOps = oldSweepOps }()
	now := time.Now().UTC()
	if _, err := s.SaveVersion(ctx, "a", &session.Data{Values: map[string]any{}, CreatedAt: now, LastSeen: now}, -1); err != nil {
		t.Fatal(err)
	}
	s.SetTTL("a", time.Millisecond)
	// 触发一次清扫基线（a 尚未过期）
	if _, err := s.SaveVersion(ctx, "b", &session.Data{Values: map[string]any{}, CreatedAt: now, LastSeen: now}, -1); err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Millisecond)
	// 保存 c 触发清扫：a 应被删除
	if _, err := s.SaveVersion(ctx, "c", &session.Data{Values: map[string]any{}, CreatedAt: now, LastSeen: now}, -1); err != nil {
		t.Fatal(err)
	}
	s.mu.RLock()
	_, hasA := s.store["a"]
	_, verA := s.versions["a"]
	_, expA := s.expires["a"]
	s.mu.RUnlock()
	if hasA || verA || expA {
		t.Fatalf("过期条目 a 应被清扫: store=%v ver=%v exp=%v", hasA, verA, expA)
	}
	// 读取过期键应清理并返回 miss
	if _, err := s.SaveVersion(ctx, "d", &session.Data{Values: map[string]any{}, CreatedAt: now, LastSeen: now}, -1); err != nil {
		t.Fatal(err)
	}
	s.SetTTL("d", time.Millisecond)
	time.Sleep(5 * time.Millisecond)
	if _, ok, err := s.Load(ctx, "d"); err != nil || ok {
		t.Fatalf("过期键读取应 miss: ok=%v err=%v", ok, err)
	}
	s.mu.RLock()
	_, hasD := s.store["d"]
	s.mu.RUnlock()
	if hasD {
		t.Fatal("读取过期键后应删除")
	}
}
