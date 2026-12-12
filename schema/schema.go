// Package schema 是 DDL 构造器（文档 04 §8）：只生成 SQL，不执行。
// 标识符与总纲 D20 一致（snake_case 单数），引号包裹覆盖 PG 保留字。
package schema

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/baibanser/risego/database"
	"github.com/baibanser/risego/errs"
)

var identRe = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)

func quote(name string) (string, error) {
	if !identRe.MatchString(name) {
		return "", errs.NewError("invalid_argument", fmt.Sprintf("schema: 非法标识符 %q", name))
	}
	return `"` + name + `"`, nil
} // Builder 收集一段迁移的 DDL 语句（顺序执行）。
type Builder struct {
	stmts   []string
	dialect database.Dialect // ADR-012：默认 PG
}

// WithDialect 设置方言（ADR-012）：影响类型映射与标识符引号。链式。
func (b *Builder) WithDialect(d database.Dialect) *Builder {
	b.dialect = d
	return b
}

// q 引号包裹（v1.4.0 C1a：复用 database.QuoteIdent，消除本地 backtick
// 第二份实现——MySQL backtick、PG/SQLite 双引号行为由 database 层集中）。
func (b *Builder) q(name string) (string, error) {
	return database.QuoteIdent(name, b.dialect)
}

// NewBuilderForTest 测试钩子：构造空 Builder。
func NewBuilderForTest() *Builder { return &Builder{} }

// NewBuilder 构造空 Builder（生产路径；方言经 WithDialect 设置，缺省 PG）。
func NewBuilder() *Builder { return &Builder{} }

// Statements 返回生成的 DDL（按声明顺序）。
func (b *Builder) Statements() []string { return b.stmts }

// Raw 追加原生 DDL（逃生口，标识符自行负责）。
func (b *Builder) Raw(sql string) { b.stmts = append(b.stmts, sql) }

// Create 建表。
func (b *Builder) Create(table string, fn func(t *Table)) {
	t := &Table{name: table, dialect: b.dialect, bq: b}
	fn(t)
	sql, err := t.build()
	if err != nil {
		// 构造期错误（非法标识符）在迁移定义期即暴露
		panic(err)
	}
	b.stmts = append(b.stmts, sql)
	b.stmts = append(b.stmts, t.indexes...)
}

// DropTable 删表（破坏性：调用方迁移文件名须标注 _destructive）。
func (b *Builder) DropTable(table string) {
	q, err := b.q(table)
	if err != nil {
		panic(err)
	}
	b.stmts = append(b.stmts, "DROP TABLE IF EXISTS "+q)
}

// HasColumn 增加/修改列（简单子集：ADD COLUMN）。
func (b *Builder) AddColumn(table, colDDL string) {
	q, err := b.q(table)
	if err != nil {
		panic(err)
	}
	b.stmts = append(b.stmts, "ALTER TABLE "+q+" ADD COLUMN "+colDDL)
}

// Table 表定义。
type Table struct {
	name    string
	dialect database.Dialect
	bq      *Builder
	cols    []string
	indexes []string
}

type colDef struct {
	name     string
	sqlType  string
	nullable bool
	unique   bool
	def      string // 已渲染的 DEFAULT 子句（可为空）
}

func (t *Table) add(c colDef) *Column {
	var sb strings.Builder
	q, err := t.bq.q(c.name)
	if err != nil {
		panic(err)
	}
	// MySQL 列属性顺序约束（v1.3.3 CI 修复）：NOT NULL 必须位于
	// AUTO_INCREMENT/PRIMARY KEY 之前（`BIGINT AUTO_INCREMENT PRIMARY KEY
	// NOT NULL` 在 MySQL 8 为语法错误；SQLite 宽松、PG 原样，故仅在
	// MySQL + AUTO_INCREMENT 时调整）。
	typeSQL := mapType(c.sqlType, t.dialect)
	notNull := !c.nullable
	if notNull && t.dialect == database.DialectMySQL && strings.Contains(typeSQL, "AUTO_INCREMENT") {
		typeSQL = strings.Replace(typeSQL, "AUTO_INCREMENT", "NOT NULL AUTO_INCREMENT", 1)
		notNull = false
	}
	sb.WriteString(q + " " + typeSQL)
	if notNull {
		sb.WriteString(" NOT NULL")
	}
	if c.unique {
		sb.WriteString(" UNIQUE")
	}
	if c.def != "" {
		if dv := mapDefault(c.def, t.dialect); dv != "" {
			sb.WriteString(" DEFAULT " + dv)
		}
	}
	t.cols = append(t.cols, sb.String())
	return &Column{t: t, name: c.name}
}

// mapType PG 类型字面量 → 方言类型（ADR-012 映射表；PG 原样返回）。
// 内部白名单字面量间的确定性替换，无用户输入参与。
func mapType(pg string, d database.Dialect) string {
	if d == database.DialectPostgres {
		return pg
	}
	s := pg
	switch d {
	case database.DialectMySQL:
		r := strings.NewReplacer(
			"BIGSERIAL PRIMARY KEY", "BIGINT AUTO_INCREMENT PRIMARY KEY",
			"SERIAL PRIMARY KEY", "INT AUTO_INCREMENT PRIMARY KEY",
			"UUID", "CHAR(36)",
			"BOOLEAN", "TINYINT(1)",
			"JSONB", "JSON",
			"TIMESTAMPTZ", "DATETIME(6)",
			"NUMERIC(", "DECIMAL(",
		)
		s = r.Replace(s)
	case database.DialectSQLite:
		r := strings.NewReplacer(
			"BIGSERIAL PRIMARY KEY", "INTEGER PRIMARY KEY AUTOINCREMENT",
			"SERIAL PRIMARY KEY", "INTEGER PRIMARY KEY AUTOINCREMENT",
			"UUID", "TEXT",
			"JSONB", "TEXT",
			"TIMESTAMPTZ", "TEXT",
		)
		s = r.Replace(s)
	}
	return s
}

// mapDefault DEFAULT 子句方言映射。
func mapDefault(def string, d database.Dialect) string {
	if d == database.DialectPostgres {
		return def
	}
	if strings.Contains(def, "gen_random_uuid()") {
		return "" // ADR-012 §4：uuidPK 在 MySQL/SQLite 由客户端生成，DDL 不设默认
	}
	if d == database.DialectMySQL && strings.Contains(def, "now()") {
		// MySQL：now() 规范化为 CURRENT_TIMESTAMP(6)（与 DATETIME(6) 精度匹配）
		return "CURRENT_TIMESTAMP(6)"
	}
	if d == database.DialectSQLite && strings.Contains(def, "now()") {
		// SQLite：DEFAULT 必须常量或括号表达式（修复：DEFAULT now() 语法错误）
		return "(datetime('now'))"
	}
	return def
}

// Column 列修饰符链。
type Column struct {
	t    *Table
	name string
}

// Nullable 允许 NULL。
func (c *Column) Nullable() *Column {
	// 已写入 NOT NULL，回改最后一条
	last := c.t.cols[len(c.t.cols)-1]
	c.t.cols[len(c.t.cols)-1] = strings.Replace(last, " NOT NULL", "", 1)
	return c
}

// Unique 列唯一约束。
func (c *Column) Unique() *Column {
	last := c.t.cols[len(c.t.cols)-1]
	if !strings.Contains(last, " UNIQUE") {
		c.t.cols[len(c.t.cols)-1] = strings.Replace(last, " NOT NULL", " NOT NULL UNIQUE", 1)
	}
	return c
}

// Index 追加独立索引语句（列级 UNIQUE 用列约束）。
func (c *Column) Index() *Column {
	qc, err1 := c.t.bq.q(c.name)
	qt, err2 := c.t.bq.q(c.t.name)
	if err1 == nil && err2 == nil {
		idxName := "idx_" + c.t.name + "_" + c.name
		if c.t.dialect == database.DialectMySQL {
			c.t.indexes = append(c.t.indexes,
				"CREATE INDEX `"+idxName+"` ON "+qt+" ("+qc+")") // MySQL 不支持 IF NOT EXISTS（ADR-012）
		} else {
			c.t.indexes = append(c.t.indexes,
				`CREATE INDEX IF NOT EXISTS "idx_`+c.t.name+`_`+c.name+`" ON `+qt+` (`+qc+`)`)
		}
	}
	return c
}

// ---- 列类型（文档 04 §8.7 示例覆盖） ----

// BigIncrements 自增大整数主键。
func (t *Table) BigIncrements(name string) *Column {
	return t.add(colDef{name: name, sqlType: "BIGSERIAL PRIMARY KEY"})
}

// Increments 自增整数主键。
func (t *Table) Increments(name string) *Column {
	return t.add(colDef{name: name, sqlType: "SERIAL PRIMARY KEY"})
}

// String 变长字符串。
func (t *Table) String(name string, n int) *Column {
	return t.add(colDef{name: name, sqlType: fmt.Sprintf("VARCHAR(%d)", n)})
}

// UUID UUID 主键列（ADR-011，v1.1.2）：链式 Default("gen_random_uuid()") 完成生成。
func (t *Table) UUID(name string) *Column {
	return t.add(colDef{name: name, sqlType: "UUID"})
}

// Text 长文本。
func (t *Table) Text(name string) *Column {
	return t.add(colDef{name: name, sqlType: "TEXT"})
}

// Integer 整数。
func (t *Table) Integer(name string) *Column {
	return t.add(colDef{name: name, sqlType: "INTEGER"})
}

// BigInteger 长整数。
func (t *Table) BigInteger(name string) *Column {
	return t.add(colDef{name: name, sqlType: "BIGINT"})
}

// Boolean 布尔。
func (t *Table) Boolean(name string) *Column {
	return t.add(colDef{name: name, sqlType: "BOOLEAN"})
}

// Decimal 精确数值（D18：金额列必须 NUMERIC）。
func (t *Table) Decimal(name string, precision, scale int) *Column {
	return t.add(colDef{name: name, sqlType: fmt.Sprintf("NUMERIC(%d,%d)", precision, scale)})
}

// JSONB JSON 列。
func (t *Table) JSONB(name string) *Column {
	return t.add(colDef{name: name, sqlType: "JSONB"})
}

// TimestampTZ 单个 timestamptz 列（D19）。
func (t *Table) TimestampTZ(name string) *Column {
	return t.add(colDef{name: name, sqlType: "TIMESTAMPTZ"})
}

// TimestampTZNow 单个 timestamptz 列，NOT NULL DEFAULT now()（v1.4.0 C1b，
// migrate 版本表使用）；DEFAULT 经 mapDefault 按方言渲染
// （PG now() / MySQL CURRENT_TIMESTAMP(6) / SQLite (datetime('now'))）。
func (t *Table) TimestampTZNow(name string) {
	t.add(colDef{name: name, sqlType: "TIMESTAMPTZ", def: "now()"})
}

// Default 默认值：数字/布尔裸值，字符串加引号；非法注入字符直接拒绝。
func (c *Column) Default(v any) *Column {
	var lit string
	switch x := v.(type) {
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64:
		lit = fmt.Sprint(x)
	case bool:
		lit = fmt.Sprint(x)
	case string:
		if strings.ContainsAny(x, ";'\"--/*") {
			panic(errs.NewError("invalid_argument", "schema: Default 含非法字符"))
		}
		// 纯数字字符串（如 "0" 用于 NUMERIC）按裸值输出
		if isNumericLiteral(x) {
			lit = x
		} else {
			lit = "'" + x + "'"
		}
	default:
		panic(errs.NewError("invalid_argument", "schema: 不支持的 Default 类型"))
	}
	last := c.t.cols[len(c.t.cols)-1]
	c.t.cols[len(c.t.cols)-1] = last + " DEFAULT " + lit
	return c
}

func isNumericLiteral(s string) bool {
	dots := 0
	for i, r := range s {
		switch {
		case r >= '0' && r <= '9':
		case r == '.' && i > 0 && dots == 0:
			dots++
		case (r == '-' || r == '+') && i == 0:
		default:
			return false
		}
	}
	return len(s) > 0
}

// TimestampsTZ created_at/updated_at（ADR-004 默认列名）。
func (t *Table) TimestampsTZ() {
	t.add(colDef{name: "created_at", sqlType: "TIMESTAMPTZ", def: "now()"})
	t.add(colDef{name: "updated_at", sqlType: "TIMESTAMPTZ", def: "now()"})
}

// SoftDeletesTZ deleted_at（软删除，可空）。
func (t *Table) SoftDeletesTZ() {
	t.add(colDef{name: "deleted_at", sqlType: "TIMESTAMPTZ", nullable: true})
}

// PrimaryKey 复合主键（表级约束；单列自增主键用 BigIncrements/Increments）。
// 作为伪列行追加进列清单，build() 渲染为 "PRIMARY KEY (c1, c2)"。
func (t *Table) PrimaryKey(cols ...string) {
	if len(cols) == 0 {
		return
	}
	qs := make([]string, 0, len(cols))
	for _, c := range cols {
		q, err := t.bq.q(c)
		if err != nil {
			panic(err)
		}
		qs = append(qs, q)
	}
	t.cols = append(t.cols, "PRIMARY KEY ("+strings.Join(qs, ", ")+")")
}

func (t *Table) build() (string, error) {
	q, err := t.bq.q(t.name)
	if err != nil {
		return "", err
	}
	if len(t.cols) == 0 {
		return "", errs.NewError("invalid_argument", "schema: 表 "+t.name+" 未定义任何列")
	}
	return "CREATE TABLE IF NOT EXISTS " + q + " (\n  " + strings.Join(t.cols, ",\n  ") + "\n)", nil
}
