// Package service 实现 orders 模块业务逻辑（默认内存仓储；NewOrderServiceWithDB 使用 ORM）。
package service

import (
	"context"
	"sort"
	"sync"
	"time"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
	ordersmodel "github.com/baibanser/risego/v2/examples/multi-module/app/orders/model"
	"github.com/baibanser/risego/v2/orm"
)

// Catalog 定义 orders 依赖的商品目录接口（由 bootstrap 注入 catalog 服务实现，
// 模块之间因此不直接 import 对方的 service/controller 实现包）。
type Catalog interface {
	ProductName(ctx context.Context, id int64) (string, error)
}

// CreateOrderInput 订单创建输入。
type CreateOrderInput struct {
	ProductID int64
	Quantity  int
}

// OrderService 订单服务：内存与 ORM 两种存储实现。
type OrderService struct {
	mu      sync.RWMutex
	catalog Catalog
	nextID  int64
	items   map[int64]ordersmodel.Order
	repo    *orm.Repository[ordersmodel.Order]
}

// NewOrderService 构造订单服务（内存仓储）。
func NewOrderService(catalog Catalog) *OrderService {
	return &OrderService{catalog: catalog, nextID: 1, items: map[int64]ordersmodel.Order{}}
}

// NewOrderServiceWithDB 使用 PostgreSQL + 泛型 ORM 仓储。
func NewOrderServiceWithDB(db *database.DB, catalog Catalog) *OrderService {
	if db == nil {
		return NewOrderService(catalog)
	}
	return &OrderService{catalog: catalog, repo: orm.New[ordersmodel.Order](db)}
}

// List 返回全部订单（按 ID 升序）。
func (s *OrderService) List(ctx context.Context) ([]ordersmodel.Order, error) {
	if s.repo != nil {
		return s.repo.Query(ctx).OrderBy("id", orm.Asc).Limit(100).Get(ctx)
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]ordersmodel.Order, 0, len(s.items))
	for _, o := range s.items {
		out = append(out, o)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// Find 按主键查询；未命中返回 errs.ErrNotFound。
func (s *OrderService) Find(ctx context.Context, id int64) (*ordersmodel.Order, error) {
	if s.repo != nil {
		return s.repo.Find(ctx, id)
	}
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
	name, err := s.catalog.ProductName(ctx, in.ProductID)
	if err != nil {
		return nil, err
	}
	if s.repo != nil {
		o := &ordersmodel.Order{ProductID: in.ProductID, ProductName: name, Quantity: in.Quantity}
		if err := s.repo.Create(ctx, o); err != nil {
			return nil, err
		}
		return o, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	o := ordersmodel.Order{
		ProductID:   in.ProductID,
		ProductName: name,
		Quantity:    in.Quantity,
	}
	o.ID = s.nextID
	o.CreatedAt = time.Now().UTC()
	s.nextID++
	s.items[o.ID] = o
	return &o, nil
}
