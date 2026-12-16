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

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func newToken() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// Store 内存缓存驱动（测试/单实例；生产用 cache/redis）。
type Store struct {
	mu    sync.RWMutex
	items map[string]*memItem
	locks map[string]*memLock // key → 锁（token + 到期清理计时器）
	ops   int                 // 写入/修改计数（摊还过期清扫）
}

// memLock 记录 token、generation 与到期清理计时器（ExtendLock 递增 generation，
// 旧到期回调不得删除已续期锁）。
type memLock struct {
	token string
	gen   uint64
	timer *time.Timer
}

type memItem struct {
	val       []byte
	expiresAt time.Time // zero = 永久
}

// sweepEvery 每 N 次修改做一次全量过期清扫（摊还 O(1)/操作，无常驻 goroutine）。
const sweepEvery = 256

// New 构造内存驱动。
func New() *Store {
	return &Store{items: map[string]*memItem{}, locks: map[string]*memLock{}}
}

func (s *Store) expired(i *memItem) bool {
	return s.expiredAt(i, time.Now())
}

func (s *Store) expiredAt(i *memItem, now time.Time) bool {
	return i != nil && !i.expiresAt.IsZero() && now.After(i.expiresAt)
}

// noteMutationLocked 记录修改并在到达阈值时清扫过期键（调用方持写锁）。
func (s *Store) noteMutationLocked() {
	s.ops++
	if s.ops%sweepEvery == 0 {
		s.sweepLocked(time.Now())
	}
}

func (s *Store) sweepLocked(now time.Time) {
	for k, i := range s.items {
		if s.expiredAt(i, now) {
			delete(s.items, k)
		}
	}
}

func (s *Store) Get(ctx context.Context, key string) ([]byte, error) {
	now := time.Now()
	s.mu.RLock()
	i, ok := s.items[key]
	if !ok {
		s.mu.RUnlock()
		return nil, errs.ErrMiss
	}
	if !s.expiredAt(i, now) {
		out := cloneBytes(i.val)
		s.mu.RUnlock()
		return out, nil
	}
	s.mu.RUnlock()
	// 过期：写锁下重新确认同一条目再删除，避免误删并发 Set 写入的新值。
	s.mu.Lock()
	cur, still := s.items[key]
	if still && !s.expired(cur) {
		out := cloneBytes(cur.val)
		s.mu.Unlock()
		return out, nil
	}
	if still && cur == i {
		s.deleteExpiredIfSameLocked(key, i)
	}
	s.noteMutationLocked()
	s.mu.Unlock()
	return nil, errs.ErrMiss
}

// deleteExpiredIfSameLocked 仅当 key 仍指向 seen 且已过期时删除，避免误删新值。
func (s *Store) deleteExpiredIfSameLocked(key string, seen *memItem) {
	cur, ok := s.items[key]
	if ok && cur == seen && s.expired(cur) {
		delete(s.items, key)
	}
}

func cloneBytes(b []byte) []byte {
	if len(b) == 0 {
		return []byte{}
	}
	out := make([]byte, len(b))
	copy(out, b)
	return out
}

func (s *Store) Set(ctx context.Context, key string, val []byte, ttl time.Duration) error {
	i := &memItem{val: append([]byte(nil), val...)}
	if ttl != cache.Forever {
		if ttl <= 0 {
			return errs.NewError("invalid_argument", "cache: TTL 必须显式为正数或 cache.Forever")
		}
		i.expiresAt = time.Now().Add(ttl)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.items[key] = i
	s.noteMutationLocked()
	return nil
}

func (s *Store) Delete(ctx context.Context, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.items, key)
	s.noteMutationLocked()
	return nil
}

func (s *Store) Exists(ctx context.Context, key string) (bool, error) {
	now := time.Now()
	s.mu.RLock()
	i, ok := s.items[key]
	exists := ok && !s.expiredAt(i, now)
	s.mu.RUnlock()
	return exists, nil
}

func (s *Store) Incr(ctx context.Context, key string, delta int64) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i, ok := s.items[key]
	if !ok || s.expired(i) {
		i = nil // 键不存在/已过期：从 0 起算，新键无 TTL（对齐 Redis）
	}
	var cur int64
	var expiresAt time.Time
	// 内存驱动存储原始字节：约定为整数的十进制文本（与 Redis INCR 语义一致）
	if i != nil {
		expiresAt = i.expiresAt
		if len(i.val) > 0 {
			n, err := strconv.ParseInt(string(i.val), 10, 64)
			if err != nil {
				return 0, errs.NewError("invalid_argument",
					"cache: Incr 存量值不是十进制整数（对齐 Redis INCR 报错）")
			}
			cur = n
		}
	}
	cur += delta
	// 替换新条目而非就地修改共享对象（v1.7.7 P1-07 并发安全）；
	// 保留既有 TTL（对齐 Redis INCRBY 不改变过期时间）。
	s.items[key] = &memItem{val: []byte(itoa(cur)), expiresAt: expiresAt}
	s.noteMutationLocked()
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
	ni := &memItem{val: i.val} // 替换新条目避免就地修改共享对象（P1-07）
	if ttl != cache.Forever {
		ni.expiresAt = time.Now().Add(ttl)
	}
	s.items[key] = ni
	s.noteMutationLocked()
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
	gen := l.gen
	l.timer = time.AfterFunc(ttl, func() { s.expireLock(key, token, gen) })
	s.locks[key] = l
	return token, true, nil
}

// expireLock 到期清理：仅当仍是当前持有者且 generation 未变化时删除。
func (s *Store) expireLock(key, token string, gen uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if cur, ok := s.locks[key]; ok && cur.token == token && cur.gen == gen {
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
	l.gen++
	gen := l.gen
	l.timer = time.AfterFunc(ttl, func() { s.expireLock(key, token, gen) })
	return true, nil
}
