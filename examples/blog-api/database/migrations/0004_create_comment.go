package migrations

import "github.com/baibanser/risego/v2/schema"

// MigrationCreateComment 创建 comment 表（post 一对多评论；按 post_id 建索引）。
type MigrationCreateComment struct{}

func (MigrationCreateComment) Name() string { return "0004_create_comment" }

func (MigrationCreateComment) Up(b *schema.Builder) error {
	b.Create("comment", func(t *schema.Table) {
		t.BigIncrements("id")
		t.BigInteger("post_id").Index()
		t.String("author", 64)
		t.Text("body")
		t.TimestampTZNow("created_at")
	})
	b.Raw(`ALTER TABLE "comment" ADD CONSTRAINT "comment_post_id_fkey" FOREIGN KEY ("post_id") REFERENCES "post" ("id") ON DELETE CASCADE`)
	return nil
}

func (MigrationCreateComment) Down(b *schema.Builder) error {
	b.DropTable("comment")
	return nil
}
