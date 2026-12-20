package migrations

import (
	"github.com/baibanser/risego/v2/migrate"
	"github.com/baibanser/risego/v2/schema"
)

// CreateOrders 创建订单表。
type CreateOrders struct{}

func (CreateOrders) Name() string { return "0001_create_orders" }

func (CreateOrders) Up(b *schema.Builder) error {
	b.Create("ai_orders", func(t *schema.Table) {
		t.BigIncrements("id")
		t.String("item", 128)
		t.Integer("quantity")
		t.String("status", 32).Default("new")
		t.Integer("processed_count").Default("0")
		t.TimestampsTZ()
		t.SoftDeletesTZ()
	})
	return nil
}

func (CreateOrders) Down(b *schema.Builder) error {
	b.DropTable("ai_orders")
	return nil
}

// All 返回全部迁移。
func All() []migrate.Migration {
	return []migrate.Migration{CreateOrders{}}
}
