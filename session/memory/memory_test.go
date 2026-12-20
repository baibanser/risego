package memory_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/session"
	"github.com/baibanser/risego/v2/session/memory"
)

// v1.7.0（ADR-025）：Memory VersionedStore CAS 与过期/销毁语义。
func TestMemoryVersionedStore(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()
	s := memory.New()
	if _, ver, ok, err := s.LoadVersion(ctx, "missing"); err != nil || ok || ver != 0 {
		t.Fatalf("missing LoadVersion: ok=%v ver=%d err=%v", ok, ver, err)
	}
	d := &session.Data{Values: map[string]any{"k": "v1"}, CreatedAt: now, LastSeen: now}
	if _, err := s.SaveVersion(ctx, "absent", d, 1); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("不存在键 expected!=0 应 conflict: %v", err)
	}
	v, err := s.SaveVersion(ctx, "id1", d, 0)
	if err != nil || v != 1 {
		t.Fatalf("首次 SaveVersion=%d,%v", v, err)
	}
	got, ver, ok, err := s.LoadVersion(ctx, "id1")
	if err != nil || !ok || ver != 1 || got.Values["k"] != "v1" {
		t.Fatalf("LoadVersion: ok=%v ver=%d err=%v data=%v", ok, ver, err, got)
	}
	if _, err := s.SaveVersion(ctx, "id1", d, 0); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("旧版本应 conflict: %v", err)
	}
	// 旧 Save 强制覆盖并递增版本
	d.Values["k"] = "v2"
	if err := s.Save(ctx, "id1", d); err != nil {
		t.Fatal(err)
	}
	got, ver, _, _ = s.LoadVersion(ctx, "id1")
	if ver != 2 || got.Values["k"] != "v2" {
		t.Fatalf("legacy Save 后版本/值不符: ver=%d data=%v", ver, got)
	}
	// TTL 过期与销毁
	if err := s.Save(ctx, "id2", d); err != nil {
		t.Fatal(err)
	}
	s.SetTTL("id2", time.Millisecond)
	time.Sleep(5 * time.Millisecond)
	if _, ok, _ := s.Load(ctx, "id2"); ok {
		t.Fatal("TTL 过期后 Load 应 false")
	}
	if err := s.Destroy(ctx, "id1"); err != nil {
		t.Fatal(err)
	}
	if _, _, ok, _ := s.LoadVersion(ctx, "id1"); ok {
		t.Fatal("Destroy 后 LoadVersion 应 false")
	}
}
