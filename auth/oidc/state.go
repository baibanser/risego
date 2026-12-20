package oidc

import (
	"context"
	"crypto/subtle"
	"sync"
	"time"

	"github.com/baibanser/risego/v2/errs"
)

// LoginState 一次 OIDC 授权码登录流程的服务器端状态（v1.7.9）：
// state/nonce/code_verifier/code_challenge 与业务重定向目标、过期时间。
// 业务 MUST 将 StateStore 的 key 绑定到浏览器会话（如 session ID 或临时 Cookie），
// 并在回调时以同一 key Consume；state 必须在回调单次消费后才可继续。
type LoginState struct {
	State         string    `json:"state"`
	Nonce         string    `json:"nonce"`
	CodeVerifier  string    `json:"code_verifier"`
	CodeChallenge string    `json:"code_challenge"`
	RedirectTo    string    `json:"redirect_to,omitempty"`
	ExpiresAt     time.Time `json:"expires_at"`
}

// NewLoginState 生成随机 state/nonce/PKCE(S256)，默认 TTL 由调用方显式传入。
func NewLoginState(redirectTo string, ttl time.Duration) (LoginState, error) {
	if ttl <= 0 {
		return LoginState{}, errs.NewError("invalid_argument", "oidc: LoginState TTL 必须 > 0")
	}
	state, err := RandomState()
	if err != nil {
		return LoginState{}, err
	}
	nonce, err := RandomState()
	if err != nil {
		return LoginState{}, err
	}
	verifier, challenge, err := NewPKCE()
	if err != nil {
		return LoginState{}, err
	}
	return LoginState{
		State:         state,
		Nonce:         nonce,
		CodeVerifier:  verifier,
		CodeChallenge: challenge,
		RedirectTo:    redirectTo,
		ExpiresAt:     time.Now().UTC().Add(ttl),
	}, nil
}

// Valid 判断状态字段完整且未过期（now 为 UTC/任意时区均可比较）。
func (s LoginState) Valid(now time.Time) bool {
	return s.State != "" && s.Nonce != "" && s.CodeVerifier != "" && s.CodeChallenge != "" &&
		!s.ExpiresAt.IsZero() && now.Before(s.ExpiresAt)
}

// StateStore 可选登录状态存储接口；生产多实例应使用 Redis/session 等共享实现，
// 以业务会话 key 绑定浏览器，并在回调单次 Consume。
type StateStore interface {
	Save(ctx context.Context, key string, state LoginState) error
	// Consume 按 key 取出并删除状态；state 不匹配、缺失或过期返回 ok=false。
	Consume(ctx context.Context, key, state string) (LoginState, bool, error)
}

// MemoryStateStore 进程内登录状态存储（单实例/测试/开发用；多实例需替换为共享存储）。
type MemoryStateStore struct {
	mu      sync.Mutex
	entries map[string]LoginState
	now     func() time.Time
}

// memoryStateStoreMaxEntries 单实例内存状态容量上限，超出时先清过期再淘汰最早到期项。
const memoryStateStoreMaxEntries = 4096

// NewMemoryStateStore 构造内存登录状态存储。
func NewMemoryStateStore() *MemoryStateStore {
	return &MemoryStateStore{
		entries: map[string]LoginState{},
		now:     func() time.Time { return time.Now().UTC() },
	}
}

// Save 保存登录状态；key 为空或状态已过期返回 invalid_argument。
// 每次保存会清理已过期条目，并在容量达到上限时淘汰最早到期的条目，避免内存无界增长。
func (s *MemoryStateStore) Save(ctx context.Context, key string, state LoginState) error {
	if key == "" {
		return errs.NewError("invalid_argument", "oidc: StateStore key 不能为空")
	}
	now := s.now()
	if !state.Valid(now) {
		return errs.NewError("invalid_argument", "oidc: LoginState 字段不完整或已过期")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.entries == nil {
		s.entries = map[string]LoginState{}
	}
	for k, st := range s.entries {
		if !now.Before(st.ExpiresAt) {
			delete(s.entries, k)
		}
	}
	if _, exists := s.entries[key]; !exists && len(s.entries) >= memoryStateStoreMaxEntries {
		evictKey := ""
		var earliest time.Time
		for k, st := range s.entries {
			if evictKey == "" || st.ExpiresAt.Before(earliest) {
				evictKey, earliest = k, st.ExpiresAt
			}
		}
		if evictKey != "" {
			delete(s.entries, evictKey)
		}
	}
	s.entries[key] = state
	return nil
}

// Consume 单次消费：无论匹配/过期均删除该 key，避免重放与状态残留。
func (s *MemoryStateStore) Consume(ctx context.Context, key, state string) (LoginState, bool, error) {
	if key == "" || state == "" {
		return LoginState{}, false, nil
	}
	s.mu.Lock()
	st, ok := s.entries[key]
	delete(s.entries, key)
	s.mu.Unlock()
	if !ok || !s.now().Before(st.ExpiresAt) {
		return LoginState{}, false, nil
	}
	if subtle.ConstantTimeCompare([]byte(st.State), []byte(state)) != 1 {
		return LoginState{}, false, nil
	}
	return st, true, nil
}

// AuthCodeURLWithState 以 LoginState 构造授权 URL（auth 请求方需先将 state 存入 StateStore 并绑定会话）。
func (p *Provider) AuthCodeURLWithState(st LoginState) (string, error) {
	if !st.Valid(p.cfg.Now()) {
		return "", errs.NewError("invalid_argument", "oidc: LoginState 字段不完整或已过期")
	}
	return p.AuthCodeURL(st.State, st.Nonce, st.CodeChallenge)
}
