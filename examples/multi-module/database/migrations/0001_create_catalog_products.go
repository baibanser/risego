package migrations

import "github.com/baibanser/risego/v2/schema"

// MigrationCreateCatalogProducts 创建 catalog 模块商品表。
type MigrationCreateCatalogProducts struct{}

func (MigrationCreateCatalogProducts) Name() string { return "0001_create_catalog_products" }

func (MigrationCreateCatalogProducts) Up(b *schema.Builder) error {
	b.Create("catalog_products", func(t *schema.Table) {
		t.BigIncrements("id")
		t.String("name", 64)
		t.Integer("stock")
		t.TimestampsTZ()
		t.SoftDeletesTZ()
	})
	return nil
}

func (MigrationCreateCatalogProducts) Down(b *schema.Builder) error {
	b.DropTable("catalog_products")
	return nil
}
