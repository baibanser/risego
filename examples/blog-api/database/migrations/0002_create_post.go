package migrations

import "github.com/baibanser/risego/v2/schema"

// MigrationCreatePost 创建 post 表（summary 由 post.summarize 异步任务回填）。
type MigrationCreatePost struct{}

func (MigrationCreatePost) Name() string { return "0002_create_post" }

func (MigrationCreatePost) Up(b *schema.Builder) error {
	b.Create("post", func(t *schema.Table) {
		t.BigIncrements("id")
		t.BigInteger("user_id")
		t.String("title", 128)
		t.Text("body")
		t.Text("summary").Default("")
		t.TimestampsTZ()
		t.SoftDeletesTZ()
	})
	return nil
}

func (MigrationCreatePost) Down(b *schema.Builder) error {
	b.DropTable("post")
	return nil
}
