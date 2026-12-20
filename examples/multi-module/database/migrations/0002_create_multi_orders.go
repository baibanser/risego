package migrations

import "github.com/baibanser/risego/v2/schema"

// MigrationCreateMultiOrders 创建 orders 模块订单表（商品名快照，不跨模块建外键）。
type MigrationCreateMultiOrders struct{}

func (MigrationCreateMultiOrders) Name() string { return "0002_create_multi_orders" }

func (MigrationCreateMultiOrders) Up(b *schema.Builder) error {
	b.Create("multi_orders", func(t *schema.Table) {
		t.BigIncrements("id")
		t.BigInteger("product_id")
		t.String("product_name", 64)
		t.Integer("quantity")
		t.TimestampsTZ()
		t.SoftDeletesTZ()
	})
	return nil
}

func (MigrationCreateMultiOrders) Down(b *schema.Builder) error {
	b.DropTable("multi_orders")
	return nil
}
