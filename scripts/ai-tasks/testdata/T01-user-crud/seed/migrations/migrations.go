package migrations

import (
	"github.com/baibanser/risego/v2/migrate"
	"github.com/baibanser/risego/v2/schema"
)

// CreateUser 创建 user 表。
type CreateUser struct{}

func (CreateUser) Name() string { return "0001_create_user" }

func (CreateUser) Up(b *schema.Builder) error {
	b.Create("user", func(t *schema.Table) {
		t.BigIncrements("id")
		t.String("username", 32).Unique()
		t.String("email", 128).Unique()
		t.TimestampsTZ()
		t.SoftDeletesTZ()
	})
	return nil
}

func (CreateUser) Down(b *schema.Builder) error {
	b.DropTable("user")
	return nil
}

// All 返回全部迁移。
func All() []migrate.Migration {
	return []migrate.Migration{CreateUser{}}
}
