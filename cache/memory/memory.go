package memory

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"strconv"
	"sync"
	"time"

	"github.com/baibanser/risego/cache"
	"github.com/baibanser/risego/errs"
)

func parseInt(s string) int64 { n, _ := strconv.ParseInt(s, 10, 64); return n }
func itoa(n int64) string     { return strconv.FormatInt(n, 10) }

func newToken() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// Store 内存缓存驱动（测试/单实例；生产用 cache/redis）。
type Store struct {
	mu    sync.RWMutex
	items map[string]memItem
	locks map[string]*memLock // key → 锁（token + 到期清理计时器）
}

// memLock 记录 token 与到期清理计时器（Q4：ExtendLock 需重置计时器）。
type memLock struct {
	token string
	timer *time.Timer
}

type memItem struct {
	val       []byte
	expiresAt time.Time // zero = 永久
}

// New 构造内存驱动。
func New() *Store {
	return &Store{items: map[string]memItem{}, locks: map[string]*memLock{}}
}

func (s *Store) expired(i memItem) bool {
	return !i.expiresAt.IsZero() && time.Now().After(i.expiresAt)
}

func (s *Store) Get(ctx context.Context, key string) ([]byte, error) {
	s.mu.RLock()
	i, ok := s.items[key]
	s.mu.RUnlock()
	if !ok || s.expired(i) {
		if ok {
			_ = s.Delete(ctx, key)
		}
		return nil, errs.ErrMiss
	}
	out := make([]byte, len(i.val))
	copy(out, i.val)
	return out, nil
}

func (s *Store) Set(ctx context.Context, key string, val []byte, ttl time.Duration) error {
	i := memItem{val: append([]byte(nil), val...)}
	if ttl != cache.Forever {
		if ttl <= 0 {
			return errs.NewError("invalid_argument", "cache: TTL 必须显式为正数或 cache.Forever")
		}
		i.expiresAt = time.Now().Add(ttl)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.items[key] = i
	return nil
}

func (s *Store) Delete(ctx context.Context, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.items, key)
	return nil
}

func (s *Store) Exists(ctx context.Context, key string) (bool, error) {
	s.mu.RLock()
	i, ok := s.items[key]
	s.mu.RUnlock()
	if ok && s.expired(i) {
		ok = false
	}
	return ok, nil
}

func (s *Store) Incr(ctx context.Context, key string, delta int64) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i, ok := s.items[key]
	if !ok || s.expired(i) {
		i = memItem{} // 键不存在/已过期：从 0 起算，新键无 TTL（对齐 Redis）
	}
	var cur int64
	// 内存驱动存储原始字节：约定为整数的十进制文本（与 Redis INCR 语义一致）
	if len(i.val) > 0 {
		cur = parseInt(string(i.val))
	}
	cur += delta
	// 保留既有 TTL（对齐 Redis INCRBY 不改变过期时间；Q3 修复前此处丢 TTL）
	i.val = []byte(itoa(cur))
	s.items[key] = i
	return cur, nil
}

func (s *Store) Expire(ctx context.Context, key string, ttl time.Duration) (bool, error) {
	if ttl != cache.Forever && ttl <= 0 {
		return false, errs.NewError("invalid_argument", "cache: TTL 非法")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	i, ok := s.items[key]
	if !ok || s.expired(i) {
		return false, nil
	}
	if ttl != cache.Forever {
		i.expiresAt = time.Now().Add(ttl)
	} else {
		// Forever → 显式清除过期时间 = 永久（三驱动统一语义；原实现仅
		// 保留旧 TTL，未清除，Q3 修复）
		i.expiresAt = time.Time{}
	}
	s.items[key] = i
	return true, nil
}

// AcquireLock 单实例互斥（token 校验释放）。
func (s *Store) AcquireLock(ctx context.Context, key string, ttl time.Duration) (string, bool, error) {
	if ttl <= 0 {
		return "", false, errs.NewError("invalid_argument", "cache: 锁 TTL 必须为正数")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	token := newToken()
	if _, locked := s.locks[key]; locked {
		return "", false, nil
	}
	l := &memLock{token: token}
	l.timer = time.AfterFunc(ttl, func() { s.expireLock(key, token) })
	s.locks[key] = l
	return token, true, nil
}

// expireLock 到期清理：仅当仍是当前持有者时删除（在 s.mu 持锁下调用）。
func (s *Store) expireLock(key, token string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if cur, ok := s.locks[key]; ok && cur.token == token {
		delete(s.locks, key)
	}
}

// ReleaseLock 语义与 Redis 驱动一致（Q3）：非持有者/锁已过期 → conflict。
func (s *Store) ReleaseLock(ctx context.Context, key, token string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if cur, ok := s.locks[key]; ok && cur.token == token {
		cur.timer.Stop()
		delete(s.locks, key)
		return nil
	}
	return errs.NewError("conflict", "cache: 锁已被他人持有或已过期")
}

// ExtendLock 校验 token 后重置到期计时（Q4，LockExtender）。
func (s *Store) ExtendLock(ctx context.Context, key, token string, ttl time.Duration) (bool, error) {
	if ttl <= 0 {
		return false, errs.NewError("invalid_argument", "cache: 锁 TTL 必须为正数")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	l, ok := s.locks[key]
	if !ok || l.token != token {
		return false, nil
	}
	l.timer.Stop()
	l.timer = time.AfterFunc(ttl, func() { s.expireLock(key, token) })
	return true, nil
}
