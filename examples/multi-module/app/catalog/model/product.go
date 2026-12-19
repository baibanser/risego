// Package model 定义 catalog 模块的领域模型。
package model

// Product 商品模型（内存示例模型，不依赖数据库）。
type Product struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Stock int    `json:"stock"`
}
