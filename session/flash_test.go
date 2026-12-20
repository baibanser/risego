package session_test

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/session"
	"github.com/baibanser/risego/v2/session/memory"
)

func TestFlashLifecycle(t *testing.T) {
	ctx := context.Background()
	store := memory.New()
	cfg := session.Config{}.WithDefaults()
	base := time.Now().UTC()

	// 请求 1：写入 Flash
	s1, err := session.Load(ctx, store, cfg, "", base)
	if err != nil {
		t.Fatal(err)
	}
	s1.Flash("notice", "saved")
	if v, ok := s1.GetFlash("notice"); !ok || v != "saved" {
		t.Fatalf("同一请求应可读到自己写入的 Flash: %v %v", v, ok)
	}
	if err := s1.Save(ctx, httptest.NewRecorder()); err != nil {
		t.Fatalf("Save 1: %v", err)
	}
	id := s1.ID()

	// 请求 2：可见，并在 Save 后失效
	s2, err := session.Load(ctx, store, cfg, id, base.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if v, ok := s2.GetFlash("notice"); !ok || v != "saved" {
		t.Fatalf("下一请求应可见 Flash: %v %v", v, ok)
	}
	if all := s2.Flashes(); len(all) != 1 || all["notice"] != "saved" {
		t.Fatalf("Flashes 内容不符: %v", all)
	}
	s2.Flash("notice2", "next")
	if err := s2.Save(ctx, httptest.NewRecorder()); err != nil {
		t.Fatalf("Save 2: %v", err)
	}

	// 请求 3：旧 Flash 失效，新 Flash 可见
	s3, err := session.Load(ctx, store, cfg, id, base.Add(2*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s3.GetFlash("notice"); ok {
		t.Fatal("Flash 应只在下一次请求可见")
	}
	if v, ok := s3.GetFlash("notice2"); !ok || v != "next" {
		t.Fatalf("新 Flash 应在下一请求可见: %v %v", v, ok)
	}
	if err := s3.Save(ctx, httptest.NewRecorder()); err != nil {
		t.Fatalf("Save 3: %v", err)
	}
	s4, err := session.Load(ctx, store, cfg, id, base.Add(3*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s4.GetFlash("notice2"); ok {
		t.Fatal("Flash 在第二请求后应失效")
	}
	if len(s4.Flashes()) != 0 {
		t.Fatalf("Flashes 应为空: %v", s4.Flashes())
	}
}
