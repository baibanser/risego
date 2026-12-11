// Package paginate 提供分页结果结构（文档 04 §6）。
package paginate

// Result 分页结果。Paginate 执行 count + data 两条 SQL，
// 不保证同一快照强一致（文档 04 §6，必须在使用文档声明）。
type Result[T any] struct {
	Items   []T
	Total   int64
	Page    int
	PerPage int
}

// LastPage 总页数（向上取整；Total=0 时为 1）。
func (r *Result[T]) LastPage() int {
	if r.PerPage <= 0 {
		return 1
	}
	p := (r.Total + int64(r.PerPage) - 1) / int64(r.PerPage)
	if p < 1 {
		return 1
	}
	return int(p)
}

// CursorResult keyset 分页结果（文档 04 §6，v1.1.x P1）：
// 不执行 count，通过 NextCursor 探测是否还有更多数据。
type CursorResult[T any] struct {
	Items      []T
	NextCursor string // 最后一项的主键 base64 编码；"" = 无更多
	HasMore    bool
}
