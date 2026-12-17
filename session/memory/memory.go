package memory

import (
	"context"
	"runtime"
	"sync"
	"time"
	"weak"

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

// 清扫节流状态保存在包内 weak map（不改变导出 Store 结构布局，符合 1.x API 冻结）。
type memState struct {
	mu        sync.Mutex
	lastSweep time.Time
	ops       uint64
}

var (
	memStateMu sync.Mutex
	memStates  = map[weak.Pointer[Store]]*memState{}
)

// sweepEveryOps 测试可调（同一包测试覆盖为 1）；默认每 64 次写操作或每分钟清扫一次。
var sweepEveryOps uint64 = 64

func memStateOf(s *Store) *memState {
	wp := weak.Make(s)
	memStateMu.Lock()
	defer memStateMu.Unlock()
	st := memStates[wp]
	if st == nil {
		st = &memState{}
		memStates[wp] = st
		runtime.AddCleanup(s, func(p weak.Pointer[Store]) {
			memStateMu.Lock()
			delete(memStates, p)
			memStateMu.Unlock()
		}, wp)
	}
	return st
}

// sweepExpiredLocked 清扫过期条目（按操作次数/时间节流），避免未被访问的过期会话长期占用内存。
func (s *Store) sweepExpiredLocked(now time.Time) {
	if len(s.expires) == 0 {
		return
	}
	st := memStateOf(s)
	st.mu.Lock()
	st.ops++
	due := st.ops%sweepEveryOps == 0 || st.lastSweep.IsZero() || now.Sub(st.lastSweep) >= time.Minute
	if due {
		st.lastSweep = now
	}
	st.mu.Unlock()
	if !due {
		return
	}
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
		// 保留 Flash 嵌套 map 深拷贝，避免并发会话共享同一 map 产生数据竞争/污染。
		if k == "_risego_flash_new" || k == "_risego_flash_old" {
			if m, ok := v.(map[string]any); ok {
				cloned := make(map[string]any, len(m))
				for fk, fv := range m {
					cloned[fk] = fv
				}
				cp.Values[k] = cloned
				continue
			}
		}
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
		return nil, 0, false
	}
	return copyData(d), s.versions[id], true
}

func (s *Store) Load(ctx context.Context, id string) (*session.Data, bool, error) {
	d, _, ok := s.loadAndCleanup(id)
	if !ok {
		return nil, false, nil
	}
	return d, true, nil
}

// LoadVersion 实现 session.VersionedStore。
func (s *Store) LoadVersion(ctx context.Context, id string) (*session.Data, int64, bool, error) {
	d, ver, ok := s.loadAndCleanup(id)
	if !ok {
		return nil, 0, false, nil
	}
	return d, ver, true, nil
}

// loadAndCleanup 读路径用 RLock 快路径；仅命中过期键时升级写锁删除该键。
func (s *Store) loadAndCleanup(id string) (*session.Data, int64, bool) {
	now := time.Now()
	s.mu.RLock()
	d, ver, ok := s.loadLocked(id, now)
	_, hasExp := s.expires[id]
	s.mu.RUnlock()
	if ok {
		return d, ver, true
	}
	if hasExp {
		s.mu.Lock()
		if exp, exists := s.expires[id]; exists && now.After(exp) {
			delete(s.expires, id)
			delete(s.store, id)
			delete(s.versions, id)
		}
		s.mu.Unlock()
	}
	return nil, 0, false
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
	s.sweepExpiredLocked(now)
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
	s.sweepExpiredLocked(time.Now())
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
