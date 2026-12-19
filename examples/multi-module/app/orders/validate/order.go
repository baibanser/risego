// Package validate 定义 orders 模块请求校验 DTO。
package validate

// CreateOrderRequest 创建订单请求。
type CreateOrderRequest struct {
	ProductID int64 `json:"product_id" form:"product_id" validate:"required,min=1"`
	Quantity  int   `json:"quantity" form:"quantity" validate:"required,min=1"`
}
