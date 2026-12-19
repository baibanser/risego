// Package service 实现 catalog 模块业务逻辑（内存仓储示例，不依赖数据库）。
package service

import (
	"context"
	"sort"
	"sync"

	"github.com/baibanser/risego/errs"
	catalogmodel "github.com/baibanser/risego/examples/multi-module/app/catalog/model"
)

// CreateProductInput 商品创建输入。
type CreateProductInput struct {
	Name  string
	Stock int
}

// ProductService 商品服务。
type ProductService struct {
	mu     sync.RWMutex
	nextID int64
	items  map[int64]catalogmodel.Product
}

// NewProductService 构造空商品服务（nextID 从 1 开始）。
func NewProductService() *ProductService {
	return &ProductService{nextID: 1, items: map[int64]catalogmodel.Product{}}
}

// List 返回全部商品（按 ID 升序）。
func (s *ProductService) List(_ context.Context) []catalogmodel.Product {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]catalogmodel.Product, 0, len(s.items))
	for _, p := range s.items {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Find 按主键查询；未命中返回 errs.ErrNotFound。
func (s *ProductService) Find(_ context.Context, id int64) (*catalogmodel.Product, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	p, ok := s.items[id]
	if !ok {
		return nil, errs.ErrNotFound
	}
	return &p, nil
}

// Create 创建商品。
func (s *ProductService) Create(_ context.Context, in CreateProductInput) (*catalogmodel.Product, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := catalogmodel.Product{ID: s.nextID, Name: in.Name, Stock: in.Stock}
	s.nextID++
	s.items[p.ID] = p
	return &p, nil
}

// ProductName 供 orders 模块通过接口协作查询商品名称。
func (s *ProductService) ProductName(_ context.Context, id int64) (string, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	p, ok := s.items[id]
	if !ok {
		return "", false
	}
	return p.Name, true
}
