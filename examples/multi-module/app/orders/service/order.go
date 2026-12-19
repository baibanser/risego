// Package service 实现 orders 模块业务逻辑（内存仓储示例，不依赖数据库）。
package service

import (
	"context"
	"sort"
	"sync"
	"time"

	"github.com/baibanser/risego/errs"
	ordersmodel "github.com/baibanser/risego/examples/multi-module/app/orders/model"
)

// Catalog 定义 orders 依赖的商品目录接口（由 bootstrap 注入 catalog 服务实现，
// 模块之间因此不直接 import 对方的 service/controller 实现包）。
type Catalog interface {
	ProductName(ctx context.Context, id int64) (string, bool)
}

// CreateOrderInput 订单创建输入。
type CreateOrderInput struct {
	ProductID int64
	Quantity  int
}

// OrderService 订单服务。
type OrderService struct {
	mu      sync.RWMutex
	catalog Catalog
	nextID  int64
	items   map[int64]ordersmodel.Order
}

// NewOrderService 构造订单服务。
func NewOrderService(catalog Catalog) *OrderService {
	return &OrderService{catalog: catalog, nextID: 1, items: map[int64]ordersmodel.Order{}}
}

// List 返回全部订单（按 ID 升序）。
func (s *OrderService) List(_ context.Context) []ordersmodel.Order {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]ordersmodel.Order, 0, len(s.items))
	for _, o := range s.items {
		out = append(out, o)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Find 按主键查询；未命中返回 errs.ErrNotFound。
func (s *OrderService) Find(_ context.Context, id int64) (*ordersmodel.Order, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	o, ok := s.items[id]
	if !ok {
		return nil, errs.ErrNotFound
	}
	return &o, nil
}

// Create 创建订单；商品不存在返回 errs.ErrNotFound。
func (s *OrderService) Create(ctx context.Context, in CreateOrderInput) (*ordersmodel.Order, error) {
	if s.catalog == nil {
		return nil, errs.NewError("internal_error", "orders: 未注入 Catalog 依赖")
	}
	name, ok := s.catalog.ProductName(ctx, in.ProductID)
	if !ok {
		return nil, errs.ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	o := ordersmodel.Order{
		ID:          s.nextID,
		ProductID:   in.ProductID,
		ProductName: name,
		Quantity:    in.Quantity,
		CreatedAt:   time.Now().UTC(),
	}
	s.nextID++
	s.items[o.ID] = o
	return &o, nil
}
