package migrations

import "github.com/baibanser/risego/v2/schema"

// MigrationCreateUser 创建 user 表（D20：snake_case 单数表名）。
type MigrationCreateUser struct{}

func (MigrationCreateUser) Name() string { return "0001_create_user" }

func (MigrationCreateUser) Up(b *schema.Builder) error {
	b.Create("user", func(t *schema.Table) {
		t.BigIncrements("id")
		t.String("username", 32).Unique()
		t.String("email", 128).Unique()
		t.TimestampsTZ()
		t.SoftDeletesTZ()
	})
	return nil
}

func (MigrationCreateUser) Down(b *schema.Builder) error {
	b.DropTable("user")
	return nil
}
