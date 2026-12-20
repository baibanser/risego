package catalog

import (
	"github.com/baibanser/risego/v2/paginate"
)

type Item struct {
	ID       int    `json:"id"`
	Name     string `json:"name"`
	Category string `json:"category"`
	Price    int    `json:"price"`
}

type Query struct {
	Keyword  string
	Category string
	Sort     string // "id" | "name" | "price"；空默认 "id"
	Desc     bool
	Page     int
	PerPage  int
}

// List 过滤（名称不区分大小写包含 + 分类精确）、排序（空排序默认 id 升序，同值按 id 升序）并分页。
// Page/PerPage 必须 >=1 且 PerPage<=100，否则返回 invalid_argument；
// Page 超出末页返回空 Items（非 nil）且 Total/Page/PerPage 正确。
func List(items []Item, q Query) (*paginate.Result[Item], error) {
	return &paginate.Result[Item]{}, nil
}
