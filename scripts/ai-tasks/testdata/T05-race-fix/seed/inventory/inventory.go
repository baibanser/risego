package inventory

// Stock 内存库存；当前实现没有同步保护，读写分离会在并发预占时超卖。
type Stock struct {
	items map[string]int
}

// NewStock 构造库存（复制初始值）。
func NewStock(initial map[string]int) *Stock {
	m := make(map[string]int, len(initial))
	for k, v := range initial {
		m[k] = v
	}
	return &Stock{items: m}
}

// Reserve 预占 qty 件库存；库存不足返回 false。
func (s *Stock) Reserve(item string, qty int) bool {
	if qty <= 0 {
		return false
	}
	if s.items[item] < qty {
		return false
	}
	s.items[item] -= qty
	return true
}

// Available 查询剩余库存。
func (s *Stock) Available(item string) int {
	return s.items[item]
}
