package migrations

import (
	"github.com/baibanser/risego/v2/migrate"
	"github.com/baibanser/risego/v2/schema"
)

// CreateUsers 创建作者表。
type CreateUsers struct{}

func (CreateUsers) Name() string { return "0001_create_users" }

func (CreateUsers) Up(b *schema.Builder) error {
	b.Create("ai_users", func(t *schema.Table) {
		t.BigIncrements("id")
		t.String("username", 64).Unique()
		t.TimestampsTZ()
		t.SoftDeletesTZ()
	})
	return nil
}

func (CreateUsers) Down(b *schema.Builder) error {
	b.DropTable("ai_users")
	return nil
}

// CreatePosts 创建文章表。
type CreatePosts struct{}

func (CreatePosts) Name() string { return "0002_create_posts" }

func (CreatePosts) Up(b *schema.Builder) error {
	b.Create("ai_posts", func(t *schema.Table) {
		t.BigIncrements("id")
		t.BigInteger("user_id")
		t.String("title", 128)
		t.TimestampsTZ()
		t.SoftDeletesTZ()
	})
	return nil
}

func (CreatePosts) Down(b *schema.Builder) error {
	b.DropTable("ai_posts")
	return nil
}

// CreateComments 创建评论表。
type CreateComments struct{}

func (CreateComments) Name() string { return "0003_create_comments" }

func (CreateComments) Up(b *schema.Builder) error {
	b.Create("ai_comments", func(t *schema.Table) {
		t.BigIncrements("id")
		t.BigInteger("post_id")
		t.Text("body")
		t.TimestampsTZ()
		t.SoftDeletesTZ()
	})
	return nil
}

func (CreateComments) Down(b *schema.Builder) error {
	b.DropTable("ai_comments")
	return nil
}

// All 返回全部迁移。
func All() []migrate.Migration {
	return []migrate.Migration{CreateUsers{}, CreatePosts{}, CreateComments{}}
}
