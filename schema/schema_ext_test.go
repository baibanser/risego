package schema_test

import (
	"regexp"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2/schema"
)

// R-13：Schema Builder 支持外键、复合/唯一/部分索引、CHECK、表/列注释。
func TestSchemaConstraintsIndexesAndComments(t *testing.T) {
	ss := stmts(t, func(b *schema.Builder) {
		b.Create("user", func(t *schema.Table) {
			t.BigIncrements("id")
			t.String("username", 32).Comment("登录名")
			t.String("email", 128)
			t.BigInteger("org_id")
			t.BigInteger("tenant_id")
			t.Integer("status").Default(1)
			t.TimestampsTZ()
			t.SoftDeletesTZ()

			t.Index("email", "org_id").Name("idx_user_email_org")
			t.UniqueIndex("username").Where("deleted_at IS NULL").Name("uniq_user_active_username")
			t.CheckNamed("chk_user_status", "status IN (0, 1)")
			t.Check("id > 0")
			t.ForeignKey("org_id", "org", "id").Name("fk_user_org").OnDelete("CASCADE")
			t.ForeignKeys([]string{"tenant_id", "org_id"}, "tenant_org", []string{"tenant_id", "org_id"}).
				OnUpdate("set null")
			t.Comment("用户表，含软删除")
		})
	})
	if len(ss) != 5 {
		t.Fatalf("应生成 CREATE + 2 normal/column? 语句数不符: %d\n%s", len(ss), strings.Join(ss, "\n---\n"))
	}
	create := ss[0]
	for _, want := range []string{
		`FOREIGN KEY ("org_id") REFERENCES "org" ("id") ON DELETE CASCADE`,
		`CONSTRAINT "fk_user_org" FOREIGN KEY ("org_id") REFERENCES "org" ("id") ON DELETE CASCADE`,
		`FOREIGN KEY ("tenant_id", "org_id") REFERENCES "tenant_org" ("tenant_id", "org_id") ON UPDATE SET NULL`,
		`CONSTRAINT "chk_user_status" CHECK (status IN (0, 1))`,
		`CHECK (id > 0)`,
	} {
		if !strings.Contains(create, want) {
			t.Fatalf("CREATE TABLE 缺少 %q:\n%s", want, create)
		}
	}
	all := strings.Join(ss, "\n")
	for _, want := range []string{
		`CREATE INDEX IF NOT EXISTS "idx_user_email_org" ON "user" ("email", "org_id")`,
		`CREATE UNIQUE INDEX IF NOT EXISTS "uniq_user_active_username" ON "user" ("username") WHERE deleted_at IS NULL`,
		`COMMENT ON TABLE "user" IS '用户表，含软删除'`,
		`COMMENT ON COLUMN "user"."username" IS '登录名'`,
	} {
		if !strings.Contains(all, want) {
			t.Fatalf("DDL 缺少 %q:\n%s", want, all)
		}
	}
}

// 自动索引名、单列 FK 与注释转义 / 非法输入 panic 覆盖。
func TestSchemaExtensionsAutoNameAndErrors(t *testing.T) {
	ss := stmts(t, func(b *schema.Builder) {
		b.Create("post", func(t *schema.Table) {
			t.BigIncrements("id")
			t.String("title", 64).Comment("o'k")
			t.Index("title")
			t.ForeignKey("id", "user", "id").OnUpdate("NO ACTION")
		})
	})
	all := strings.Join(ss, "\n")
	if !strings.Contains(all, `CREATE INDEX IF NOT EXISTS "idx_post_title" ON "post" ("title")`) ||
		!strings.Contains(all, `COMMENT ON COLUMN "post"."title" IS 'o''k'`) ||
		!strings.Contains(all, `FOREIGN KEY ("id") REFERENCES "user" ("id") ON UPDATE NO ACTION`) {
		t.Fatalf("自动索引名/转义输出不符:\n%s", all)
	}
	for _, fn := range []func(){
		func() { b := &schema.Builder{}; b.Create("x", func(t *schema.Table) { t.Index() }) },
		func() { b := &schema.Builder{}; b.Create("x", func(t *schema.Table) { t.Index("bad;col") }) },
		func() { b := &schema.Builder{}; b.Create("x", func(t *schema.Table) { t.Index("a").Name("bad;name") }) },
		func() {
			b := &schema.Builder{}
			b.Create("x", func(t *schema.Table) { t.Index("a").Where("a=1;drop") })
		},
		func() {
			b := &schema.Builder{}
			b.Create("x", func(t *schema.Table) { t.ForeignKey("a", "ref", "id").OnDelete("DROP") })
		},
		func() {
			b := &schema.Builder{}
			b.Create("x", func(t *schema.Table) { t.ForeignKeys([]string{"a"}, "ref", nil) })
		},
		func() { b := &schema.Builder{}; b.Create("x", func(t *schema.Table) { t.Check("") }) },
		func() { b := &schema.Builder{}; b.Create("x", func(t *schema.Table) { t.Check("--bad") }) },
		func() {
			b := &schema.Builder{}
			b.Create("x", func(t *schema.Table) { t.CheckNamed("bad;name", "a>0") })
		},
		func() { b := &schema.Builder{}; b.Create("x", func(t *schema.Table) { t.Comment("") }) },
		func() { b := &schema.Builder{}; b.Create("x", func(t *schema.Table) { t.Comment("bad\x00") }) },
		func() { b := &schema.Builder{}; b.Create("x", func(t *schema.Table) { t.Integer("a").Comment("") }) },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Fatal("非法 schema 扩展参数应 panic")
				}
			}()
			fn()
		}()
	}
}

// N-01：默认索引名取表基名，超过 63 字节截断并附加哈希后缀。
func TestSchemaIndexDefaultNameBaseAndTruncation(t *testing.T) {
	qualified := stmts(t, func(b *schema.Builder) {
		b.Create("app.users", func(t *schema.Table) {
			t.BigIncrements("id")
			t.String("email", 128)
			t.Index("email")
		})
	})
	if len(qualified) != 2 {
		t.Fatalf("schema 限定表应生成 CREATE TABLE + INDEX: %v", qualified)
	}
	if want := `CREATE INDEX IF NOT EXISTS "idx_users_email" ON "app"."users" ("email")`; qualified[1] != want {
		t.Fatalf("schema 限定表默认索引名不符:\n got: %s\nwant: %s", qualified[1], want)
	}

	longCol := "very_long_column_name_that_exceeds_postgresql_identifier_limit_for_index"
	longStmts := func() []string {
		return stmts(t, func(b *schema.Builder) {
			b.Create("users", func(t *schema.Table) {
				t.BigIncrements("id")
				t.String(longCol, 32)
				t.Index(longCol)
			})
		})
	}
	long := longStmts()
	if again := longStmts(); long[1] != again[1] {
		t.Fatalf("长索引名应确定性生成:\n%s\n%s", long[1], again[1])
	}
	const prefix = `CREATE INDEX IF NOT EXISTS "`
	const marker = `" ON "users"`
	start := strings.Index(long[1], prefix)
	end := strings.Index(long[1], marker)
	if start < 0 || end < 0 {
		t.Fatalf("长索引 DDL 格式不符: %s", long[1])
	}
	name := long[1][len(prefix):end]
	if len(name) > 63 || len(name) < 9 {
		t.Fatalf("长索引名应不超过 63 字节且含哈希后缀: len=%d name=%q", len(name), name)
	}
	hashPart := name[len(name)-8:]
	if !regexp.MustCompile(`^[0-9a-f]{8}$`).MatchString(hashPart) || name[len(name)-9] != '_' {
		t.Fatalf("长索引名缺少 8 位 hex 后缀: %q", name)
	}

	otherLong := stmts(t, func(b *schema.Builder) {
		b.Create("users", func(t *schema.Table) {
			t.BigIncrements("id")
			t.String(longCol+"_b", 32)
			t.Index(longCol + "_b")
		})
	})
	otherStart := strings.Index(otherLong[1], prefix)
	otherEnd := strings.Index(otherLong[1], marker)
	if otherStart < 0 || otherEnd < 0 {
		t.Fatalf("长索引 DDL 格式不符: %s", otherLong[1])
	}
	if otherLong[1][len(prefix):otherEnd] == name {
		t.Fatalf("不同长列名不应产生相同索引名: %q", name)
	}
}
