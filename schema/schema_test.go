package schema_test

import (
	"strings"
	"testing"

	"github.com/baibanser/risego/v2/schema"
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

func TestDefaultStringIsSafelyQuoted(t *testing.T) {
	b := &schema.Builder{}
	b.Create("t", func(tbl *schema.Table) {
		tbl.String("s", 10).Default("x'); DROP TABLE t; --")
	})
	got := b.Statements()
	if len(got) != 1 || !strings.Contains(got[0], `DEFAULT 'x''); DROP TABLE t; --'`) {
		t.Fatalf("Default 字符串转义不符: %v", got)
	}
	if strings.Contains(got[0], "DEFAULT 'x');") {
		t.Fatalf("Default 未转义单引号: %s", got[0])
	}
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

// 所有列构造方法与默认值/复合主键/异常分支（PostgreSQL）。
func TestAllColumnTypesAndErrorPaths(t *testing.T) {
	ss := stmts(t, func(b *schema.Builder) {
		b.Create("all_types", func(t *schema.Table) {
			t.Increments("id")
			t.UUID("uid")
			t.Text("body")
			t.Integer("status").Default(1)
			t.Boolean("active").Default(true)
			t.String("code", 16).Default("ok")
			t.TimestampTZ("happened_at")
			t.PrimaryKey("id", "uid")
		})
	})
	if len(ss) != 1 {
		t.Fatalf("应生成 1 条 DDL: %v", ss)
	}
	for _, sub := range []string{
		`"id" SERIAL PRIMARY KEY`,
		`"uid" UUID NOT NULL`,
		`"body" TEXT NOT NULL`,
		`"status" INTEGER NOT NULL DEFAULT 1`,
		`"active" BOOLEAN NOT NULL DEFAULT true`,
		`"code" VARCHAR(16) NOT NULL DEFAULT 'ok'`,
		`"happened_at" TIMESTAMPTZ NOT NULL`,
		`PRIMARY KEY ("id", "uid")`,
	} {
		if !strings.Contains(ss[0], sub) {
			t.Fatalf("DDL 缺少 %q:\n%s", sub, ss[0])
		}
	}

	// 空复合主键 no-op；空表定义 panic；默认值非法类型 panic。
	emptyPK := stmts(t, func(b *schema.Builder) {
		b.Create("t", func(tbl *schema.Table) { tbl.Integer("id"); tbl.PrimaryKey() })
	})
	if strings.Contains(emptyPK[0], "PRIMARY KEY") {
		t.Fatalf("空 PrimaryKey 应为 no-op: %s", emptyPK[0])
	}
	for _, fn := range []func(){
		func() {
			b := &schema.Builder{}
			b.Create("empty", func(t *schema.Table) {})
		},
		func() {
			b := &schema.Builder{}
			b.Create("bad_default", func(t *schema.Table) {
				t.Integer("n").Default(struct{}{})
			})
		},
		func() {
			b := &schema.Builder{}
			b.AddColumn("bad;table", `"x" INT`)
		},
		func() {
			b := &schema.Builder{}
			b.Create("bad_pk", func(t *schema.Table) {
				t.Integer("id")
				t.PrimaryKey("bad;col")
			})
		},
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Fatal("非法 schema 构造应 panic")
				}
			}()
			fn()
		}()
	}
}
