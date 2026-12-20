package session_test

import (
	"context"
	"errors"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/session"
	"github.com/baibanser/risego/v2/session/memory"
)

// RG20-045：Has/Delete/Pull 语义（nil 值、不存在键、脏标记、持久化）。
func TestSessionHasDeletePull(t *testing.T) {
	ctx := context.Background()
	store := memory.New()
	cfg := session.Config{}.WithDefaults()
	now := time.Now().UTC()

	s, err := session.Load(ctx, store, cfg, "", now)
	if err != nil {
		t.Fatal(err)
	}
	if s.Has("missing") {
		t.Fatal("空会话 Has 应为 false")
	}
	s.Delete("missing")
	if s.DataChanged() {
		t.Fatal("Delete 不存在键不应标记变更")
	}
	if v, ok := s.Pull("missing"); ok || v != nil {
		t.Fatalf("Pull 不存在键应 (nil,false): %v %v", v, ok)
	}
	s.Set("nil", nil)
	s.Set("a", "1")
	s.Set("b", 2)
	if !s.Has("nil") || !s.Has("a") || !s.Has("b") {
		t.Fatal("Set 后 Has 应为 true（含 nil 值）")
	}
	if v, ok := s.Get("nil"); !ok || v != nil {
		t.Fatalf("nil 值应可读取: %v %v", v, ok)
	}
	if v, ok := s.Pull("nil"); !ok || v != nil {
		t.Fatalf("Pull nil 值应 (nil,true): %v %v", v, ok)
	}
	if s.Has("nil") {
		t.Fatal("Pull 后 Has 应为 false")
	}
	if !s.DataChanged() {
		t.Fatal("Pull 应标记变更")
	}
	if err := s.Save(ctx, httptest.NewRecorder()); err != nil {
		t.Fatal(err)
	}
	id := s.ID()

	// 重新加载后 Create/Delete/Pull 结果持久化；Delete 不存在键仍不标脏。
	loaded, err := session.Load(ctx, store, cfg, id, now.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Has("nil") || !loaded.Has("a") || !loaded.Has("b") {
		t.Fatalf("持久化后 Has 不符: a=%v b=%v nil=%v", loaded.Has("a"), loaded.Has("b"), loaded.Has("nil"))
	}
	if loaded.DataChanged() {
		t.Fatal("新加载会话 DataChanged 应为 false")
	}
	loaded.Delete("missing")
	if loaded.DataChanged() {
		t.Fatal("Delete 不存在键不应标记变更")
	}
	loaded.Delete("a")
	if loaded.DataChanged() == false || loaded.Has("a") {
		t.Fatal("Delete 已存在键应删除并标记变更")
	}
	if v, ok := loaded.Pull("b"); !ok || v == nil || loaded.Has("b") {
		t.Fatalf("Pull 已存在键应返回非 nil 值并删除: v=%v ok=%v", v, ok)
	}
	if v, ok := loaded.Pull("b"); ok || v != nil {
		t.Fatalf("二次 Pull 应不存在: %v %v", v, ok)
	}
	if err := loaded.Save(ctx, httptest.NewRecorder()); err != nil {
		t.Fatal(err)
	}
	reloaded, err := session.Load(ctx, store, cfg, id, now.Add(2*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.Has("a") || reloaded.Has("b") {
		t.Fatalf("Delete/Pull 应持久化删除: a=%v b=%v", reloaded.Has("a"), reloaded.Has("b"))
	}
}

// RG20-045：Clear 清空用户/Flash 数据并标记变更，保留会话 ID 与 CSRF 令牌。
func TestSessionClearPreservesIDCSRFAndFlash(t *testing.T) {
	ctx := context.Background()
	store := memory.New()
	cfg := session.Config{}.WithDefaults()
	now := time.Now().UTC()

	s, err := session.Load(ctx, store, cfg, "", now)
	if err != nil {
		t.Fatal(err)
	}
	s.Set("user", 1)
	s.Set("role", "admin")
	csrf := s.CSRFToken()
	s.Flash("notice", "saved")
	s.Flash("old_notice", "old")
	if err := s.Save(ctx, httptest.NewRecorder()); err != nil {
		t.Fatal(err)
	}
	id := s.ID()

	// 重新加载会触发 Flash 老化（new → old）；清空后 Flash 与用户数据均不可见。
	loaded, err := session.Load(ctx, store, cfg, id, now.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if loaded.CSRFToken() != csrf {
		t.Fatal("重新加载后 CSRF 令牌应稳定")
	}
	if !loaded.Has("user") || !loaded.Has("role") {
		t.Fatal("测试前置：用户数据应存在")
	}
	loaded.Clear()
	if loaded.Has("user") || loaded.Has("role") {
		t.Fatal("Clear 应清空用户数据")
	}
	if !loaded.DataChanged() {
		t.Fatal("Clear 应标记变更")
	}
	if loaded.ID() != id {
		t.Fatalf("Clear 不应销毁/轮换会话 ID: got %q want %q", loaded.ID(), id)
	}
	if loaded.CSRFToken() != csrf {
		t.Fatal("Clear 不应销毁 CSRF 令牌")
	}
	if _, ok := loaded.GetFlash("notice"); ok {
		t.Fatal("Clear 应清空 Flash 数据")
	}
	if len(loaded.Flashes()) != 0 {
		t.Fatal("Clear 后 Flashes 应为空")
	}
	if err := loaded.Save(ctx, httptest.NewRecorder()); err != nil {
		t.Fatal(err)
	}
	reloaded, err := session.Load(ctx, store, cfg, id, now.Add(2*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.Has("user") || reloaded.Has("role") || len(reloaded.Flashes()) != 0 {
		t.Fatal("Clear 结果应持久化且 Flash 不复活")
	}
	if reloaded.ID() != id || reloaded.CSRFToken() != csrf {
		t.Fatal("Clear 持久化后 ID 与 CSRF 令牌应保持")
	}

	// Destroy 仍销毁会话（不受 Clear 影响）。
	reloaded.Destroy()
	if err := reloaded.Save(ctx, httptest.NewRecorder()); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := store.Load(ctx, id); ok {
		t.Fatal("Destroy 应删除会话")
	}

	// nil 接收者安全 no-op。
	var nilS *session.Session
	nilS.Clear()
	nilS.Delete("x")
	if nilS.Has("x") {
		t.Fatal("nil Session Has 应为 false")
	}
	if v, ok := nilS.Pull("x"); ok || v != nil {
		t.Fatal("nil Session Pull 应 (nil,false)")
	}
}

// RG20-045：CAS 冲突重试合并时 Delete/Clear 的删除键不会从最新快照复活；
// 并发新增键仍按既有合并规则保留。
func TestSessionDeleteClearCASMerge(t *testing.T) {
	ctx := context.Background()
	cfg := session.Config{}.WithDefaults()
	now := time.Now().UTC()

	// Delete + Set 并发：删除 a 不复活；b/并发键保留；本地 c 写入。
	st := &conflictingStore{
		data: &session.Data{Values: map[string]any{"a": "1", "b": "2", "_csrf": "tok"}, CreatedAt: now, LastSeen: now},
		ver:  1, failOnce: true,
	}
	s, err := session.Load(ctx, st, cfg, "sid-del", now)
	if err != nil {
		t.Fatal(err)
	}
	s.Delete("a")
	s.Set("c", "3")
	if err := s.Save(ctx, httptest.NewRecorder()); err != nil {
		t.Fatalf("Delete 冲突合并保存应成功: %v", err)
	}
	got, _, _, _ := st.LoadVersion(ctx, "sid-del")
	if got == nil {
		t.Fatal("会话应存在")
	}
	if got.Values["a"] != nil {
		t.Fatalf("已删除键 a 不应复活: %+v", got.Values)
	}
	for k, want := range map[string]any{"b": "2", "c": "3", "concurrent": "kept", "_csrf": "tok"} {
		if got.Values[k] != want {
			t.Fatalf("合并后键 %s=%v，期望 %v（全部: %+v）", k, got.Values[k], want, got.Values)
		}
	}

	// Clear 并发：已存在用户键 a/b 被移除；并发新增键按合并规则保留；_csrf 保留。
	st2 := &conflictingStore{
		data: &session.Data{Values: map[string]any{"a": "1", "b": "2", "_csrf": "tok"}, CreatedAt: now, LastSeen: now},
		ver:  1, failOnce: true,
	}
	s2, err := session.Load(ctx, st2, cfg, "sid-clear", now)
	if err != nil {
		t.Fatal(err)
	}
	s2.Clear()
	if err := s2.Save(ctx, httptest.NewRecorder()); err != nil {
		t.Fatalf("Clear 冲突合并保存应成功: %v", err)
	}
	got2, _, _, _ := st2.LoadVersion(ctx, "sid-clear")
	if got2 == nil {
		t.Fatal("Clear 后会话应存在")
	}
	if got2.Values["a"] != nil || got2.Values["b"] != nil {
		t.Fatalf("Clear 后旧用户键不应复活: %+v", got2.Values)
	}
	if got2.Values["_csrf"] != "tok" {
		t.Fatalf("Clear 应保留 CSRF 令牌: %+v", got2.Values)
	}
	if got2.Values["concurrent"] != "kept" {
		t.Fatalf("Clear 冲突合并应保留并发新增键（既有合并规则）: %+v", got2.Values)
	}
}

// RG20-043：Session 配置 CookieName/Path/Domain 注入与 __Secure- 安全校验。
func TestSessionConfigCookieInjectionRejected(t *testing.T) {
	cases := []struct {
		name string
		cfg  session.Config
	}{
		{"CookieName CRLF", session.Config{CookieName: "sid\r\nX-Injected: 1", Secure: true, SameSite: "Lax"}},
		{"CookieName 空格", session.Config{CookieName: "bad name", Secure: true, SameSite: "Lax"}},
		{"Path 含分号", session.Config{CookieName: "sid", Secure: true, SameSite: "Lax", Path: "/bad;path"}},
		{"Path 含 CRLF", session.Config{CookieName: "sid", Secure: true, SameSite: "Lax", Path: "/bad\r\n"}},
		{"Domain 非法", session.Config{CookieName: "sid", Secure: true, SameSite: "Lax", Domain: "bad domain"}},
		{"Domain 含 CRLF", session.Config{CookieName: "sid", Secure: true, SameSite: "Lax", Domain: "example.com\r\n"}},
		{"__Secure- 缺 Secure", session.Config{CookieName: "__Secure-sid", Secure: false, SameSite: "Lax", AllowInsecure: true}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.cfg.WithDefaults().Validate(); !errors.Is(err, errs.ErrInvalid) {
				t.Fatalf("应返回 invalid_argument，实际 %v", err)
			}
		})
	}
	// 正常 __Secure- Cookie 仍需 Secure 且通过校验。
	if err := (session.Config{CookieName: "__Secure-sid", Secure: true, SameSite: "Lax"}).WithDefaults().Validate(); err != nil {
		t.Fatalf("合法 __Secure- 配置应通过: %v", err)
	}
}
