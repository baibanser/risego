package memory

import (
	"context"
	"sync"
	"time"

	"github.com/baibanser/risego/session"
)

// Store 内存会话驱动（测试/单实例开发用；生产用 session/redis）。
type Store struct {
	mu      sync.RWMutex
	store   map[string]*session.Data
	expires map[string]time.Time
}

// New 构造内存驱动。
func New() *Store {
	return &Store{store: map[string]*session.Data{}, expires: map[string]time.Time{}}
}

func (s *Store) Load(ctx context.Context, id string) (*session.Data, bool, error) {
	s.mu.RLock()
	d, ok := s.store[id]
	exp, hasExp := s.expires[id]
	s.mu.RUnlock()
	if !ok || (hasExp && time.Now().After(exp)) {
		if ok {
			_ = s.Destroy(ctx, id)
		}
		return nil, false, nil
	}
	cp := *d
	cp.Values = make(map[string]any, len(d.Values))
	for k, v := range d.Values {
		cp.Values[k] = v
	}
	return &cp, true, nil
}

func (s *Store) Save(ctx context.Context, id string, d *session.Data) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := *d
	cp.Values = make(map[string]any, len(d.Values))
	for k, v := range d.Values {
		cp.Values[k] = v
	}
	s.store[id] = &cp
	return nil
}

func (s *Store) Destroy(ctx context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.store, id)
	delete(s.expires, id)
	return nil
}

// SetTTL 设置键过期（由驱动外部控制，如测试双超时）。
func (s *Store) SetTTL(id string, ttl time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expires[id] = time.Now().Add(ttl)
}
