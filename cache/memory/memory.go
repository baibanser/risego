package memory

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"math"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/baibanser/risego/v2/cache"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/internal/cachekey"
)

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func newToken() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// Store 内存缓存驱动（测试/单实例；生产用 cache/redis）。
type Store struct {
	mu         sync.RWMutex
	items      map[string]*memItem
	locks      map[string]*memLock // key → 锁（token + 到期清理计时器）
	expHeap    expiryHeap          // 有限 TTL 条目到期时间小根堆（P-09：增量清理替代全量扫描）
	maxEntries int                 // 显式可选容量上限（0 = 无上限，兼容既有无限默认）
}

// memLock 记录 token、generation 与到期清理计时器（ExtendLock 递增 generation，
// 旧到期回调不得删除已续期锁）。
type memLock struct {
	token string
	gen   uint64
	timer *time.Timer
}

type memItem struct {
	key        string
	val        []byte
	expiresAt  time.Time    // zero = 永久
	heapIdx    int          // expiryHeap 中的下标（仅堆内条目有效；指针校验防陈旧）
	lastAccess atomic.Int64 // 最后访问时间 UnixNano（仅启用 maxEntries 时用于 LRU 淘汰）
}

// expiryHeap 有限 TTL 条目按到期时间排序的小根堆（存储于 Store.expHeap）。
type expiryHeap []*memItem

func heapItemLess(a, b *memItem) bool { return a.expiresAt.Before(b.expiresAt) }

func (s *Store) heapUpLocked(i int) {
	for i > 0 {
		parent := (i - 1) / 2
		if !heapItemLess(s.expHeap[i], s.expHeap[parent]) {
			return
		}
		s.expHeap[i], s.expHeap[parent] = s.expHeap[parent], s.expHeap[i]
		s.expHeap[i].heapIdx = i
		s.expHeap[parent].heapIdx = parent
		i = parent
	}
}

func (s *Store) heapDownLocked(i int) {
	n := len(s.expHeap)
	for {
		left := 2*i + 1
		if left >= n {
			return
		}
		smallest := left
		if right := left + 1; right < n && heapItemLess(s.expHeap[right], s.expHeap[left]) {
			smallest = right
		}
		if !heapItemLess(s.expHeap[smallest], s.expHeap[i]) {
			return
		}
		s.expHeap[i], s.expHeap[smallest] = s.expHeap[smallest], s.expHeap[i]
		s.expHeap[i].heapIdx = i
		s.expHeap[smallest].heapIdx = smallest
		i = smallest
	}
}

func (s *Store) heapPushLocked(it *memItem) {
	it.heapIdx = len(s.expHeap)
	s.expHeap = append(s.expHeap, it)
	s.heapUpLocked(len(s.expHeap) - 1)
}

func (s *Store) heapRemoveLocked(i int) {
	n := len(s.expHeap)
	if i < 0 || i >= n {
		return
	}
	removed := s.expHeap[i]
	removed.heapIdx = -1
	last := s.expHeap[n-1]
	s.expHeap[n-1] = nil
	s.expHeap = s.expHeap[:n-1]
	if i == n-1 {
		return
	}
	s.expHeap[i] = last
	last.heapIdx = i
	s.heapDownLocked(i)
	s.heapUpLocked(i)
}

func (s *Store) heapPopLocked() *memItem {
	if len(s.expHeap) == 0 {
		return nil
	}
	top := s.expHeap[0]
	s.heapRemoveLocked(0)
	return top
}

// Option 内存驱动选项（P-09 增量 API）。
type Option func(*storeOptions)

type storeOptions struct {
	maxEntries int
}

// WithMaxEntries 显式设置内存缓存最大条目数（n <= 0 视为无上限）。
// 仅显式启用时满容量会先清理过期项，再按最久未访问淘汰（含 Forever 键）；
// 默认不设上限以保持既有语义。
func WithMaxEntries(n int) Option {
	return func(o *storeOptions) {
		if n > 0 {
			o.maxEntries = n
		}
	}
}

// NewWithOptions 构造带选项的内存驱动；默认等价于 New()。
func NewWithOptions(opts ...Option) *Store {
	var o storeOptions
	for _, f := range opts {
		if f != nil {
			f(&o)
		}
	}
	return &Store{
		items:      map[string]*memItem{},
		locks:      map[string]*memLock{},
		maxEntries: o.maxEntries,
	}
}

// New 构造内存驱动。
func New() *Store {
	return NewWithOptions()
}

func (s *Store) expired(i *memItem) bool {
	return s.expiredAt(i, time.Now())
}

func (s *Store) expiredAt(i *memItem, now time.Time) bool {
	return i != nil && !i.expiresAt.IsZero() && now.After(i.expiresAt)
}

// noteMutationLocked 每次修改后推进堆顶到期清理（调用方持写锁；摊还 O(log N)）。
func (s *Store) noteMutationLocked() {
	s.expireDueLocked(time.Now())
}

// dropHeapItemLocked 从到期堆移除条目（指针校验确保不误删覆盖后的新条目）。
func (s *Store) dropHeapItemLocked(it *memItem) {
	if it == nil || it.heapIdx < 0 || it.heapIdx >= len(s.expHeap) || s.expHeap[it.heapIdx] != it {
		return
	}
	s.heapRemoveLocked(it.heapIdx)
}

// expireDueLocked 弹出堆顶所有已到期条目并从 map 清理（P-09：不再全量扫描）。
func (s *Store) expireDueLocked(now time.Time) {
	for len(s.expHeap) > 0 {
		top := s.expHeap[0]
		if top.expiresAt.IsZero() || !now.After(top.expiresAt) {
			return
		}
		s.heapPopLocked()
		if cur, ok := s.items[top.key]; ok && cur == top {
			delete(s.items, top.key)
		}
	}
}

// sweepLocked 显式全量过期清理（保留供内部测试/运维显式调用；热路径已改用 expireDueLocked）。
func (s *Store) sweepLocked(now time.Time) {
	for k, i := range s.items {
		if s.expiredAt(i, now) {
			s.dropHeapItemLocked(i)
			delete(s.items, k)
		}
	}
}

func (s *Store) touchItem(i *memItem, now time.Time) {
	if s.maxEntries > 0 {
		i.lastAccess.Store(now.UnixNano())
	}
}

// enforceLimitLocked 在显式 maxEntries 下淘汰最久未访问项（调用方持写锁）。
func (s *Store) enforceLimitLocked() {
	if s.maxEntries <= 0 {
		return
	}
	s.expireDueLocked(time.Now())
	for len(s.items) > s.maxEntries {
		var victimKey string
		var victim *memItem
		oldest := int64(math.MaxInt64)
		for k, it := range s.items {
			la := it.lastAccess.Load()
			if victim == nil || la < oldest {
				victim, victimKey, oldest = it, k, la
			}
		}
		if victim == nil {
			return
		}
		s.dropHeapItemLocked(victim)
		delete(s.items, victimKey)
	}
}

func (s *Store) Get(ctx context.Context, key string) ([]byte, error) {
	if err := cachekey.ValidateDataKey(key); err != nil {
		return nil, err
	}
	now := time.Now()
	s.mu.RLock()
	i, ok := s.items[key]
	if !ok {
		s.mu.RUnlock()
		return nil, errs.ErrMiss
	}
	if !s.expiredAt(i, now) {
		s.touchItem(i, now)
		out := cloneBytes(i.val)
		s.mu.RUnlock()
		return out, nil
	}
	s.mu.RUnlock()
	// 过期：写锁下重新确认同一条目再删除，避免误删并发 Set 写入的新值。
	s.mu.Lock()
	cur, still := s.items[key]
	if still && !s.expired(cur) {
		s.touchItem(cur, now)
		out := cloneBytes(cur.val)
		s.mu.Unlock()
		return out, nil
	}
	if still && cur == i {
		s.dropHeapItemLocked(i)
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
	if err := cachekey.ValidateDataKey(key); err != nil {
		return err
	}
	now := time.Now()
	i := &memItem{key: key, val: append([]byte(nil), val...), heapIdx: -1}
	if ttl != cache.Forever {
		if ttl <= 0 {
			return errs.NewError("invalid_argument", "cache: TTL 必须显式为正数或 cache.Forever")
		}
		i.expiresAt = now.Add(ttl)
	}
	i.lastAccess.Store(now.UnixNano())
	s.mu.Lock()
	defer s.mu.Unlock()
	if old, ok := s.items[key]; ok {
		s.dropHeapItemLocked(old)
	}
	s.items[key] = i
	if !i.expiresAt.IsZero() {
		s.heapPushLocked(i)
	}
	s.noteMutationLocked()
	s.enforceLimitLocked()
	return nil
}

func (s *Store) Delete(ctx context.Context, key string) error {
	if err := cachekey.ValidateDataKey(key); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if old, ok := s.items[key]; ok {
		s.dropHeapItemLocked(old)
		delete(s.items, key)
	}
	s.noteMutationLocked()
	return nil
}

func (s *Store) Exists(ctx context.Context, key string) (bool, error) {
	if err := cachekey.ValidateDataKey(key); err != nil {
		return false, err
	}
	now := time.Now()
	s.mu.RLock()
	i, ok := s.items[key]
	exists := ok && !s.expiredAt(i, now)
	if exists {
		s.touchItem(i, now)
	}
	s.mu.RUnlock()
	return exists, nil
}

func (s *Store) Incr(ctx context.Context, key string, delta int64) (int64, error) {
	if err := cachekey.ValidateDataKey(key); err != nil {
		return 0, err
	}
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	i, ok := s.items[key]
	if ok && s.expired(i) {
		s.dropHeapItemLocked(i)
		ok = false
	}
	if !ok {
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
	if ok && i != nil {
		s.dropHeapItemLocked(i)
	}
	ni := &memItem{key: key, val: []byte(itoa(cur)), expiresAt: expiresAt, heapIdx: -1}
	ni.lastAccess.Store(now.UnixNano())
	s.items[key] = ni
	if !ni.expiresAt.IsZero() {
		s.heapPushLocked(ni)
	}
	s.noteMutationLocked()
	s.enforceLimitLocked()
	return cur, nil
}

func (s *Store) Expire(ctx context.Context, key string, ttl time.Duration) (bool, error) {
	if err := cachekey.ValidateDataKey(key); err != nil {
		return false, err
	}
	if ttl != cache.Forever && ttl <= 0 {
		return false, errs.NewError("invalid_argument", "cache: TTL 非法")
	}
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	i, ok := s.items[key]
	if !ok || s.expired(i) {
		return false, nil
	}
	s.dropHeapItemLocked(i)
	ni := &memItem{key: key, val: i.val, heapIdx: -1} // 替换新条目避免就地修改共享对象（P1-07）
	ni.lastAccess.Store(now.UnixNano())
	if ttl != cache.Forever {
		ni.expiresAt = now.Add(ttl)
	}
	s.items[key] = ni
	if !ni.expiresAt.IsZero() {
		s.heapPushLocked(ni)
	}
	s.noteMutationLocked()
	return true, nil
}

// AcquireLock 单实例互斥（token 校验释放）。
func (s *Store) AcquireLock(ctx context.Context, key string, ttl time.Duration) (string, bool, error) {
	if _, err := cachekey.LockKey(key); err != nil {
		return "", false, err
	}
	if ttl < time.Millisecond {
		return "", false, errs.NewError("invalid_argument", "cache: 锁 TTL 必须为正数且至少 1ms")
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
	if _, err := cachekey.LockKey(key); err != nil {
		return err
	}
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
	if _, err := cachekey.LockKey(key); err != nil {
		return false, err
	}
	if ttl < time.Millisecond {
		return false, errs.NewError("invalid_argument", "cache: 锁 TTL 必须为正数且至少 1ms")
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
