package schema_test

import (
	"strings"
	"testing"

	"github.com/baibanser/risego/database"
	"github.com/baibanser/risego/schema"
)

func stmts(t *testing.T, fn func(b *schema.Builder)) []string {
	t.Helper()
	b := &schema.Builder{}
	fn(b)
	return b.Statements()
}

func TestCreateTableDocExample(t *testing.T) {
	ss := stmts(t, func(b *schema.Builder) {
		b.Create("user", func(t *schema.Table) {
			t.BigIncrements("id")
			t.String("username", 32).Unique()
			t.String("email", 128).Unique()
			t.Decimal("balance", 20, 2).Default("0")
			t.JSONB("profile").Nullable()
			t.TimestampsTZ()
			t.SoftDeletesTZ()
		})
	})
	if len(ss) != 1 {
		t.Fatalf("应生成 1 条 CREATE TABLE: %d", len(ss))
	}
	sql := ss[0]
	for _, want := range []string{
		`CREATE TABLE IF NOT EXISTS "user"`,
		`"id" BIGSERIAL PRIMARY KEY`,
		`"username" VARCHAR(32) NOT NULL UNIQUE`,
		`"balance" NUMERIC(20,2) NOT NULL DEFAULT 0`,
		`"created_at" TIMESTAMPTZ NOT NULL DEFAULT now()`,
		`"updated_at" TIMESTAMPTZ NOT NULL DEFAULT now()`,
		`"deleted_at" TIMESTAMPTZ`,
	} {
		if !strings.Contains(sql, want) {
			t.Fatalf("缺少 %q:\n%s", want, sql)
		}
	}
	if strings.Contains(sql, `"profile" JSONB NOT NULL`) {
		t.Fatalf("Nullable 列不得为 NOT NULL:\n%s", sql)
	}
	if !strings.Contains(sql, `"profile" JSONB`) {
		t.Fatalf("JSONB 列缺失:\n%s", sql)
	}
	if strings.Contains(sql, `"deleted_at" NOT NULL`) {
		t.Fatalf("软删除列应可空:\n%s", sql)
	}
}

func TestDropTableAndAddColumn(t *testing.T) {
	ss := stmts(t, func(b *schema.Builder) {
		b.DropTable("old_table")
		b.AddColumn("user", `"phone" VARCHAR(20)`)
	})
	if ss[0] != `DROP TABLE IF EXISTS "old_table"` {
		t.Fatalf("DropTable 不符: %s", ss[0])
	}
	if ss[1] != `ALTER TABLE "user" ADD COLUMN "phone" VARCHAR(20)` {
		t.Fatalf("AddColumn 不符: %s", ss[1])
	}
}

func TestIdentifierPanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("非法标识符应 panic（迁移定义期暴露）")
		}
	}()
	schema.NewBuilderForTest().Create("user; DROP TABLE x", func(t *schema.Table) {})
}

func TestDefaultInjectionRejected(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("Default 含注入字符应 panic")
		}
	}()
	b := &schema.Builder{}
	b.Create("t", func(tbl *schema.Table) {
		tbl.String("s", 10).Default("x'); DROP TABLE t; --")
	})
}

func TestIndexStatement(t *testing.T) {
	ss := stmts(t, func(b *schema.Builder) {
		b.Create("user", func(t *schema.Table) {
			t.BigIncrements("id")
			t.String("email", 128).Index()
		})
	})
	if len(ss) != 2 {
		t.Fatalf("Index 应追加独立语句: %v", ss)
	}
	if !strings.Contains(ss[1], `CREATE INDEX IF NOT EXISTS "idx_user_email" ON "user" ("email")`) {
		t.Fatalf("Index 语句不符: %s", ss[1])
	}
}

// v1.3.3 CI 修复回归：MySQL 列属性顺序（NOT NULL 必须在 AUTO_INCREMENT/
// PRIMARY KEY 之前）与 DEFAULT now() → CURRENT_TIMESTAMP(6) 规范化。
func TestMySQLColumnOrderAndDefault(t *testing.T) {
	b := &schema.Builder{}
	b.WithDialect(database.DialectMySQL).Create("my_mig_user", func(t *schema.Table) {
		t.BigIncrements("id")
		t.String("username", 32).Unique()
		t.TimestampsTZ()
		t.SoftDeletesTZ()
	})
	sql := b.Statements()[0]
	for _, want := range []string{
		"`id` BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY",
		"DEFAULT CURRENT_TIMESTAMP(6)",
	} {
		if !strings.Contains(sql, want) {
			t.Fatalf("MySQL DDL 缺少 %q:\n%s", want, sql)
		}
	}
	if strings.Contains(sql, "AUTO_INCREMENT PRIMARY KEY NOT NULL") {
		t.Fatalf("MySQL DDL 属性顺序非法:\n%s", sql)
	}
	if strings.Contains(sql, "DEFAULT now()") {
		t.Fatalf("MySQL DDL 不得出现未规范化的 DEFAULT now():\n%s", sql)
	}
	// PG 方言不受影响
	b2 := &schema.Builder{}
	b2.WithDialect(database.DialectPostgres).Create("pg_user", func(t *schema.Table) {
		t.BigIncrements("id")
		t.TimestampsTZ()
	})
	pgSQL := b2.Statements()[0]
	if !strings.Contains(pgSQL, "BIGSERIAL PRIMARY KEY NOT NULL") ||
		!strings.Contains(pgSQL, "DEFAULT now()") {
		t.Fatalf("PG DDL 行为不应变化:\n%s", pgSQL)
	}
}
