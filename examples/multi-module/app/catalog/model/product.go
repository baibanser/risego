// Package model 定义 catalog 模块的领域模型。
package model

import "github.com/baibanser/risego/v2/orm"

// Product 商品模型（ORM 模型；内存示例路径同样复用该模型）。
type Product struct {
	orm.Model
	Name  string `db:"name" json:"name"`
	Stock int    `db:"stock" json:"stock"`
}

// TableName 显式表名，避免与 orders 等模块同名资源冲突。
func (Product) TableName() string { return "catalog_products" }
