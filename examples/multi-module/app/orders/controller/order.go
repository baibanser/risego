// Package controller 处理 orders 模块 HTTP 输入输出，不写业务/存储逻辑。
package controller

import (
	"github.com/baibanser/risego"
	ordersservice "github.com/baibanser/risego/examples/multi-module/app/orders/service"
	ordersvalidate "github.com/baibanser/risego/examples/multi-module/app/orders/validate"
)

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
	return ctx.Success("操作成功", map[string]any{"items": c.svc.List(ctx)})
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
	return ctx.Success("操作成功", o)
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
	return ctx.Created("创建成功", o)
}
