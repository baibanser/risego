// Package service 实现 catalog 模块业务逻辑（默认内存仓储；NewProductServiceWithDB 使用 ORM）。
package service

import (
	"context"
	"sort"
	"sync"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
	catalogmodel "github.com/baibanser/risego/v2/examples/multi-module/app/catalog/model"
	"github.com/baibanser/risego/v2/orm"
)

// CreateProductInput 商品创建输入。
type CreateProductInput struct {
	Name  string
	Stock int
}

// ProductService 商品服务：内存与 ORM 两种存储实现（默认内存，便于无 PG 快速测试）。
type ProductService struct {
	mu     sync.RWMutex
	nextID int64
	items  map[int64]catalogmodel.Product
	repo   *orm.Repository[catalogmodel.Product]
}

// NewProductService 构造空商品服务（内存仓储，nextID 从 1 开始）。
func NewProductService() *ProductService {
	return &ProductService{nextID: 1, items: map[int64]catalogmodel.Product{}}
}

// NewProductServiceWithDB 使用 PostgreSQL + 泛型 ORM 仓储。
func NewProductServiceWithDB(db *database.DB) *ProductService {
	if db == nil {
		return NewProductService()
	}
	return &ProductService{repo: orm.New[catalogmodel.Product](db)}
}

// List 返回全部商品（按 ID 升序）。
func (s *ProductService) List(ctx context.Context) ([]catalogmodel.Product, error) {
	if s.repo != nil {
		return s.repo.Query(ctx).OrderBy("id", orm.Asc).Limit(100).Get(ctx)
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]catalogmodel.Product, 0, len(s.items))
	for _, p := range s.items {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// Find 按主键查询；未命中返回 errs.ErrNotFound。
func (s *ProductService) Find(ctx context.Context, id int64) (*catalogmodel.Product, error) {
	if s.repo != nil {
		return s.repo.Find(ctx, id)
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	p, ok := s.items[id]
	if !ok {
		return nil, errs.ErrNotFound
	}
	return &p, nil
}

// Create 创建商品。
func (s *ProductService) Create(ctx context.Context, in CreateProductInput) (*catalogmodel.Product, error) {
	if s.repo != nil {
		p := &catalogmodel.Product{Name: in.Name, Stock: in.Stock}
		if err := s.repo.Create(ctx, p); err != nil {
			return nil, err
		}
		return p, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p := catalogmodel.Product{Name: in.Name, Stock: in.Stock}
	p.ID = s.nextID
	s.nextID++
	s.items[p.ID] = p
	return &p, nil
}

// ProductName 供 orders 模块通过接口协作查询商品名称；不存在返回 errs.ErrNotFound。
func (s *ProductService) ProductName(ctx context.Context, id int64) (string, error) {
	if s.repo != nil {
		p, err := s.repo.Find(ctx, id)
		if err != nil {
			return "", err
		}
		return p.Name, nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	p, ok := s.items[id]
	if !ok {
		return "", errs.ErrNotFound
	}
	return p.Name, nil
}
