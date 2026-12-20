package migrations

import "github.com/baibanser/risego/v2/schema"

// MigrationAddPostStatus 为 post 增加状态列（1=已发布，0=草稿），默认 1 兼容存量数据。
type MigrationAddPostStatus struct{}

func (MigrationAddPostStatus) Name() string { return "0003_add_post_status" }

func (MigrationAddPostStatus) Up(b *schema.Builder) error {
	b.AddColumn("post", `"status" INTEGER NOT NULL DEFAULT 1`)
	return nil
}

func (MigrationAddPostStatus) Down(b *schema.Builder) error {
	b.Raw(`ALTER TABLE "post" DROP COLUMN IF EXISTS "status"`)
	return nil
}
