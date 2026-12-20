// Package controller 处理 orders 模块 HTTP 输入输出，不写业务/存储逻辑。
package controller

import (
	"time"

	"github.com/baibanser/risego/v2"
	ordersmodel "github.com/baibanser/risego/v2/examples/multi-module/app/orders/model"
	ordersservice "github.com/baibanser/risego/v2/examples/multi-module/app/orders/service"
	ordersvalidate "github.com/baibanser/risego/v2/examples/multi-module/app/orders/validate"
)

type orderResponse struct {
	ID          int64     `json:"id"`
	ProductID   int64     `json:"product_id"`
	ProductName string    `json:"product_name"`
	Quantity    int       `json:"quantity"`
	CreatedAt   time.Time `json:"created_at"`
}

func toOrderResponse(m *ordersmodel.Order) orderResponse {
	return orderResponse{
		ID:          m.ID,
		ProductID:   m.ProductID,
		ProductName: m.ProductName,
		Quantity:    m.Quantity,
		CreatedAt:   m.CreatedAt,
	}
}

// OrderController 订单控制器。
type OrderController struct {
	svc *ordersservice.OrderService
}

// NewOrderController 构造订单控制器。
func NewOrderController(svc *ordersservice.OrderService) *OrderController {
	return &OrderController{svc: svc}
}

// Index GET /orders
func (c *OrderController) Index(ctx *risego.Context) error {
	items, err := c.svc.List(ctx)
	if err != nil {
		return err
	}
	out := make([]orderResponse, 0, len(items))
	for i := range items {
		out = append(out, toOrderResponse(&items[i]))
	}
	return ctx.Success("操作成功", map[string]any{"items": out})
}

// Show GET /orders/{id}
func (c *OrderController) Show(ctx *risego.Context) error {
	id, err := ctx.ParamInt64E("id")
	if err != nil {
		return err
	}
	o, err := c.svc.Find(ctx, id)
	if err != nil {
		return err
	}
	return ctx.Success("操作成功", toOrderResponse(o))
}

// Create POST /orders
func (c *OrderController) Create(ctx *risego.Context) error {
	var req ordersvalidate.CreateOrderRequest
	if err := ctx.Bind(&req); err != nil {
		return err
	}
	o, err := c.svc.Create(ctx, ordersservice.CreateOrderInput{ProductID: req.ProductID, Quantity: req.Quantity})
	if err != nil {
		return err
	}
	return ctx.Created("创建成功", toOrderResponse(o))
}
