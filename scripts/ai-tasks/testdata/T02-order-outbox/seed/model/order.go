package model

import "github.com/baibanser/risego/v2/orm"

// Order 订单模型；显式表名避免与 SQL 保留字冲突。
type Order struct {
	orm.Model
	Item           string `db:"item"            json:"item"`
	Quantity       int    `db:"quantity"        json:"quantity"`
	Status         string `db:"status"          json:"status"`
	ProcessedCount int    `db:"processed_count" json:"processed_count"`
}

// TableName 显式表名。
func (Order) TableName() string { return "ai_orders" }
