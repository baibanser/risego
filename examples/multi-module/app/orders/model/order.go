// Package model 定义 orders 模块的领域模型。
package model

import "time"

// Order 订单模型（内存示例模型，不依赖数据库）。
type Order struct {
	ID          int64     `json:"id"`
	ProductID   int64     `json:"product_id"`
	ProductName string    `json:"product_name"`
	Quantity    int       `json:"quantity"`
	CreatedAt   time.Time `json:"created_at"`
}
