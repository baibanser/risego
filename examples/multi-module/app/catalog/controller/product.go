// Package controller 处理 catalog 模块 HTTP 输入输出，不写业务/存储逻辑。
package controller

import (
	"github.com/baibanser/risego/v2"
	catalogmodel "github.com/baibanser/risego/v2/examples/multi-module/app/catalog/model"
	catalogservice "github.com/baibanser/risego/v2/examples/multi-module/app/catalog/service"
	catalogvalidate "github.com/baibanser/risego/v2/examples/multi-module/app/catalog/validate"
)

type productResponse struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Stock int    `json:"stock"`
}

func toProductResponse(m *catalogmodel.Product) productResponse {
	return productResponse{ID: m.ID, Name: m.Name, Stock: m.Stock}
}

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
	items, err := c.svc.List(ctx)
	if err != nil {
		return err
	}
	out := make([]productResponse, 0, len(items))
	for i := range items {
		out = append(out, toProductResponse(&items[i]))
	}
	return ctx.Success("操作成功", map[string]any{"items": out})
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
	return ctx.Success("操作成功", toProductResponse(p))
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
	return ctx.Created("创建成功", toProductResponse(p))
}
