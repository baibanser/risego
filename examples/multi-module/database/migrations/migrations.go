package migrations

import "github.com/baibanser/risego/v2/migrate"

// All 返回 multi-module 示例全部迁移，供 cli.Options.Migrations / 集成测试注入。
func All() []migrate.Migration {
	return []migrate.Migration{
		MigrationCreateCatalogProducts{},
		MigrationCreateMultiOrders{},
	}
}
