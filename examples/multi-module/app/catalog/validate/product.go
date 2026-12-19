// Package validate 定义 catalog 模块请求校验 DTO。
package validate

// CreateProductRequest 创建商品请求。
type CreateProductRequest struct {
	Name  string `json:"name" form:"name" validate:"required,min=2,max=64"`
	Stock int    `json:"stock" form:"stock" validate:"min=0"`
}
