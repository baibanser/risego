package oidc_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/auth/oidc"
)

// v1.7.9：LoginState 生成、绑定 key 单次消费、错误 state/过期/重放拒绝。
func TestLoginStateAndMemoryStore(t *testing.T) {
	ctx := context.Background()
	if _, err := oidc.NewLoginState("/", 0); err == nil {
		t.Fatal("TTL<=0 应报错")
	}
	st, err := oidc.NewLoginState("/after-login", time.Minute)
	if err != nil {
		t.Fatalf("NewLoginState: %v", err)
	}
	if st.State == "" || st.Nonce == "" || st.CodeVerifier == "" || st.CodeChallenge == "" || st.RedirectTo != "/after-login" {
		t.Fatalf("LoginState 字段不完整: %+v", st)
	}
	if !st.Valid(time.Now()) {
		t.Fatal("新生成状态应有效")
	}
	store := oidc.NewMemoryStateStore()
	if err := store.Save(ctx, "sess-1", st); err != nil {
		t.Fatalf("Save: %v", err)
	}
	// 错误 state：消费失败且删除条目。
	if _, ok, err := store.Consume(ctx, "sess-1", "wrong-state"); err != nil || ok {
		t.Fatalf("错误 state 应拒绝: ok=%v err=%v", ok, err)
	}
	if _, ok, _ := store.Consume(ctx, "sess-1", st.State); ok {
		t.Fatal("失败消费后条目应删除，不能重放")
	}
	// 正确消费一次，第二次重放拒绝。
	if err := store.Save(ctx, "sess-1", st); err != nil {
		t.Fatal(err)
	}
	got, ok, err := store.Consume(ctx, "sess-1", st.State)
	if err != nil || !ok || got.Nonce != st.Nonce {
		t.Fatalf("正确消费应成功: ok=%v err=%v got=%+v", ok, err, got)
	}
	if _, ok, _ := store.Consume(ctx, "sess-1", st.State); ok {
		t.Fatal("重复消费应拒绝")
	}
	// 过期状态拒绝（Save 前已过期 / 消费时已过期）。
	expired := st
	expired.ExpiresAt = time.Now().Add(-time.Second)
	if err := store.Save(ctx, "sess-exp", expired); err == nil {
		t.Fatal("过期状态 Save 应拒绝")
	}
	short, err := oidc.NewLoginState("/", time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Save(ctx, "sess-short", short); err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Millisecond)
	if _, ok, _ := store.Consume(ctx, "sess-short", short.State); ok {
		t.Fatal("过期状态 Consume 应拒绝")
	}
	if err := store.Save(ctx, "", st); err == nil {
		t.Fatal("空 key 应拒绝")
	}
	if err := store.Save(ctx, "bad", oidc.LoginState{}); err == nil {
		t.Fatal("空状态应拒绝")
	}
}

func TestAuthCodeURLWithStateAndCallbackGuards(t *testing.T) {
	m := newMockIdP(t)
	p := newProvider(t, m)
	st, err := oidc.NewLoginState("/cb", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	u, err := p.AuthCodeURLWithState(st)
	if err != nil || !strings.Contains(u, "state="+st.State) || !strings.Contains(u, "code_challenge="+st.CodeChallenge) {
		t.Fatalf("AuthCodeURLWithState: %v %s", err, u)
	}
	expired := st
	expired.ExpiresAt = time.Now().Add(-time.Second)
	if _, err := p.AuthCodeURLWithState(expired); err == nil {
		t.Fatal("过期 LoginState 构造 URL 应拒绝")
	}
	if _, _, err := p.Callback(context.Background(), "good-code", "", "n"); err == nil {
		t.Fatal("空 codeVerifier Callback 应拒绝")
	}
	if _, _, err := p.Callback(context.Background(), "good-code", st.CodeVerifier, ""); err == nil {
		t.Fatal("空 nonce Callback 应拒绝")
	}
}
