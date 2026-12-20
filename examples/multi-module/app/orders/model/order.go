// Package model 定义 orders 模块的领域模型。
package model

import "github.com/baibanser/risego/v2/orm"

// Order 订单模型（ORM 模型；内存示例路径同样复用该模型）。
type Order struct {
	orm.Model
	ProductID   int64  `db:"product_id" json:"product_id"`
	ProductName string `db:"product_name" json:"product_name"`
	Quantity    int    `db:"quantity" json:"quantity"`
}

// TableName 显式表名，避免 order 关键字与跨模块同名表冲突。
func (Order) TableName() string { return "multi_orders" }
