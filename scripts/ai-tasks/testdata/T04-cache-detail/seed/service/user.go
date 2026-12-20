package service

import (
	"context"

	"github.com/baibanser/risego/v2/cache"
)

// User 用户详情数据。
type User struct {
	ID   int64
	Name string
}

// Backend 数据访问抽象（可替换为 ORM 仓储）。
type Backend interface {
	Find(ctx context.Context, id int64) (User, error)
	Update(ctx context.Context, id int64, name string) (User, error)
	Delete(ctx context.Context, id int64) error
}

// Service 用户详情服务；当前实现每次直接访问 Backend，未接缓存。
type Service struct {
	backend Backend
	cache   cache.Store
}

// New 构造服务。
func New(backend Backend, store cache.Store) *Service {
	return &Service{backend: backend, cache: store}
}

// Get 查询用户详情。
func (s *Service) Get(ctx context.Context, id int64) (User, error) {
	return s.backend.Find(ctx, id)
}

// Update 更新用户名称。
func (s *Service) Update(ctx context.Context, id int64, name string) (User, error) {
	return s.backend.Update(ctx, id, name)
}

// Delete 删除用户。
func (s *Service) Delete(ctx context.Context, id int64) error {
	return s.backend.Delete(ctx, id)
}
