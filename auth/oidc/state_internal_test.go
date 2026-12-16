package oidc

import (
	"context"
	"testing"
	"time"
)

func testState(state string, exp time.Time) LoginState {
	return LoginState{
		State:         state,
		Nonce:         "nonce",
		CodeVerifier:  "verifier",
		CodeChallenge: "challenge",
		ExpiresAt:     exp,
	}
}

// v1.7.11 P2-03：Save 清理过期条目且容量有界，防止内存状态无界增长。
func TestMemoryStateStorePrunesExpired(t *testing.T) {
	now := time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC)
	s := NewMemoryStateStore()
	s.now = func() time.Time { return now }
	ctx := context.Background()
	if err := s.Save(ctx, "expired", testState("s1", now.Add(time.Second))); err != nil {
		t.Fatal(err)
	}
	now = now.Add(2 * time.Second)
	if err := s.Save(ctx, "fresh", testState("s2", now.Add(time.Minute))); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.entries["expired"]; ok {
		t.Fatal("过期条目应在 Save 时清理")
	}
	if len(s.entries) != 1 {
		t.Fatalf("仅应保留 fresh，实际 %d", len(s.entries))
	}
}

func TestMemoryStateStoreCapacityEvictsEarliest(t *testing.T) {
	now := time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC)
	s := NewMemoryStateStore()
	s.now = func() time.Time { return now }
	// 预填满容量：k0 最早到期，k4095 最晚到期。
	s.entries = make(map[string]LoginState, memoryStateStoreMaxEntries)
	for i := 0; i < memoryStateStoreMaxEntries; i++ {
		key := "k" + itoaTest(i)
		s.entries[key] = testState("state", now.Add(time.Minute+time.Duration(i+1)*time.Second))
	}
	ctx := context.Background()
	if err := s.Save(ctx, "new", testState("new", now.Add(time.Hour))); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.entries) != memoryStateStoreMaxEntries {
		t.Fatalf("容量应限制为 %d，实际 %d", memoryStateStoreMaxEntries, len(s.entries))
	}
	if _, ok := s.entries["k0"]; ok {
		t.Fatal("应淘汰最早到期的 k0")
	}
	if _, ok := s.entries["new"]; !ok {
		t.Fatal("新条目应写入")
	}
}

func itoaTest(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
