// Package migrations 迁移清单：新增迁移在此追加（编号 %04d 递增，
// 编号可用 rise make:migration 生成）。
package migrations

import "github.com/baibanser/risego/v2/migrate"

// All 返回全部迁移，供 cli.Options.Migrations 注入。
func All() []migrate.Migration {
	return []migrate.Migration{
		MigrationCreateUser{},
		MigrationCreatePost{},
		MigrationAddPostStatus{},
		MigrationCreateComment{},
	}
}
