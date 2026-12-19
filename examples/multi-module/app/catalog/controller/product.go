// Package controller 处理 catalog 模块 HTTP 输入输出，不写业务/存储逻辑。
package controller

import (
	"github.com/baibanser/risego"
	catalogservice "github.com/baibanser/risego/examples/multi-module/app/catalog/service"
	catalogvalidate "github.com/baibanser/risego/examples/multi-module/app/catalog/validate"
)

// ProductController 商品控制器。
type ProductController struct {
	svc *catalogservice.ProductService
}

// NewProductController 构造商品控制器。
func NewProductController(svc *catalogservice.ProductService) *ProductController {
	return &ProductController{svc: svc}
}

// Index GET /products
func (c *ProductController) Index(ctx *risego.Context) error {
	return ctx.Success("操作成功", map[string]any{"items": c.svc.List(ctx)})
}

// Show GET /products/{id}
func (c *ProductController) Show(ctx *risego.Context) error {
	id, err := ctx.ParamInt64E("id")
	if err != nil {
		return err
	}
	p, err := c.svc.Find(ctx, id)
	if err != nil {
		return err
	}
	return ctx.Success("操作成功", p)
}

// Create POST /products
func (c *ProductController) Create(ctx *risego.Context) error {
	var req catalogvalidate.CreateProductRequest
	if err := ctx.Bind(&req); err != nil {
		return err
	}
	p, err := c.svc.Create(ctx, catalogservice.CreateProductInput{Name: req.Name, Stock: req.Stock})
	if err != nil {
		return err
	}
	return ctx.Created("创建成功", p)
}
