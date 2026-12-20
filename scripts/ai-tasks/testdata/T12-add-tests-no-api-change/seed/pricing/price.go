package pricing

// Subtotal 计算分（整数）小计；负数量按 0 处理。
func Subtotal(unitPrice, qty int) int {
	if unitPrice < 0 || qty <= 0 {
		return 0
	}
	return unitPrice * qty
}

// Discount 按百分比折扣（四舍五入到分）；pct 限制在 0..100。
func Discount(amount, pct int) int {
	if amount <= 0 || pct <= 0 {
		return amount
	}
	if pct > 100 {
		pct = 100
	}
	return amount - (amount*pct+50)/100
}
