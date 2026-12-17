package memory

import (
	"context"
	"sync"
	"time"

	"github.com/baibanser/risego/errs"
	"github.com/baibanser/risego/session"
)

// Store 内存会话驱动（测试/单实例开发用；生产用 session/redis）。
type Store struct {
	mu       sync.RWMutex
	store    map[string]*session.Data
	versions map[string]int64
	expires  map[string]time.Time
}

// New 构造内存驱动。
func New() *Store {
	return &Store{
		store:    map[string]*session.Data{},
		versions: map[string]int64{},
		expires:  map[string]time.Time{},
	}
}

// cleanupExpiredLocked 清扫过期条目，避免未被访问的过期会话长期占用内存（开发内存驱动）。
func (s *Store) cleanupExpiredLocked(now time.Time) {
	for id, exp := range s.expires {
		if now.After(exp) {
			delete(s.expires, id)
			delete(s.store, id)
			delete(s.versions, id)
		}
	}
}

func copyData(d *session.Data) *session.Data {
	cp := *d
	cp.Values = make(map[string]any, len(d.Values))
	for k, v := range d.Values {
		cp.Values[k] = v
	}
	return &cp
}

func (s *Store) loadLocked(id string, now time.Time) (*session.Data, int64, bool) {
	d, ok := s.store[id]
	if !ok {
		return nil, 0, false
	}
	if exp, hasExp := s.expires[id]; hasExp && now.After(exp) {
		delete(s.store, id)
		delete(s.versions, id)
		delete(s.expires, id)
		return nil, 0, false
	}
	return copyData(d), s.versions[id], true
}

func (s *Store) Load(ctx context.Context, id string) (*session.Data, bool, error) {
	s.mu.Lock()
	now := time.Now()
	s.cleanupExpiredLocked(now)
	d, _, ok := s.loadLocked(id, now)
	s.mu.Unlock()
	if !ok {
		return nil, false, nil
	}
	return d, true, nil
}

// LoadVersion 实现 session.VersionedStore。
func (s *Store) LoadVersion(ctx context.Context, id string) (*session.Data, int64, bool, error) {
	s.mu.Lock()
	now := time.Now()
	s.cleanupExpiredLocked(now)
	d, ver, ok := s.loadLocked(id, now)
	s.mu.Unlock()
	if !ok {
		return nil, 0, false, nil
	}
	return d, ver, true, nil
}

func (s *Store) Save(ctx context.Context, id string, d *session.Data) error {
	_, err := s.SaveVersion(ctx, id, d, -1)
	return err
}

// SaveVersion 实现 session.VersionedStore 的 CAS 写入；expectedVersion < 0 表示强制覆盖（兼容 Save）。
func (s *Store) SaveVersion(ctx context.Context, id string, d *session.Data, expectedVersion int64) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	s.cleanupExpiredLocked(now)
	_, ok := s.store[id]
	curVer := s.versions[id]
	if expectedVersion >= 0 {
		if ok && curVer != expectedVersion {
			return 0, errs.NewError("conflict", "session: 并发更新冲突（版本已变化）", errs.WithStatus(409))
		}
		if !ok && expectedVersion != 0 {
			return 0, errs.NewError("conflict", "session: 并发更新冲突（会话不存在）", errs.WithStatus(409))
		}
	}
	s.store[id] = copyData(d)
	nv := curVer + 1
	if !ok && expectedVersion < 0 {
		nv = 1
	}
	s.versions[id] = nv
	return nv, nil
}

func (s *Store) Destroy(ctx context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cleanupExpiredLocked(time.Now())
	delete(s.store, id)
	delete(s.versions, id)
	delete(s.expires, id)
	return nil
}

// SetTTL 设置键过期（由驱动外部控制，如测试双超时）。
func (s *Store) SetTTL(id string, ttl time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expires[id] = time.Now().Add(ttl)
}
