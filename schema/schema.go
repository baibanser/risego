// Package schema 是 PostgreSQL DDL 构造器（文档 04 §8）：只生成 SQL，不执行。
// 标识符与总纲 D20 一致（snake_case 单数），引号包裹覆盖 PG 保留字
// （引号集中走 database.QuoteIdent，v1.4.0 C1a）。
package schema

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
)

// Builder 收集一段迁移的 DDL 语句（顺序执行）。
type Builder struct {
	stmts []string
}

// q 引号包裹（v1.4.0 C1a：复用 database.QuoteIdent）。
func (b *Builder) q(name string) (string, error) {
	return database.QuoteIdent(name)
}

var columnIdentRe = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)

// numericLiteralRe 合法数字字面量（至少含一个数字位，拒绝 "-"、"+"、"-." 等；
// 拒绝前导零纯数字如 "007" 以保留字符串默认值语义）。
var numericLiteralRe = regexp.MustCompile(`^[+-]?(?:(?:0|[1-9]\d*)(?:\.\d+)?|\.\d+)$`)

// validateTableIdent 校验表名：单段或 schema.table（最多两段），与列名单段规则区分。
func validateTableIdent(name string) {
	if name == "" {
		panic(errs.NewError("invalid_argument", "schema: 表名不能为空"))
	}
	segs := strings.Split(name, ".")
	if len(segs) > 2 {
		panic(errs.NewError("invalid_argument", fmt.Sprintf("schema: 表名 %q 非法（最多 schema.table 两段）", name)))
	}
	for _, seg := range segs {
		if !columnIdentRe.MatchString(seg) {
			panic(errs.NewError("invalid_argument", fmt.Sprintf("schema: 表名 %q 非法（须为字母/下划线开头，仅字母数字下划线）", name)))
		}
	}
}

// validateColumnIdent 校验列名：列必须是单段标识符，schema 限定仅适用于表名。
func validateColumnIdent(name string) {
	if !columnIdentRe.MatchString(name) {
		panic(errs.NewError("invalid_argument",
			fmt.Sprintf("schema: 列名 %q 非法（须为单段字母/数字/下划线标识符，不能含 schema 限定）", name)))
	}
}

// NewBuilderForTest 测试钩子：构造空 Builder。
func NewBuilderForTest() *Builder { return &Builder{} }

// NewBuilder 构造空 Builder（生产路径）。
func NewBuilder() *Builder { return &Builder{} }

// Statements 返回生成的 DDL（按声明顺序）。
func (b *Builder) Statements() []string { return b.stmts }

// Raw 追加原生 DDL（逃生口，标识符自行负责）。
func (b *Builder) Raw(sql string) { b.stmts = append(b.stmts, sql) }

// Create 建表。
func (b *Builder) Create(table string, fn func(t *Table)) {
	validateTableIdent(table)
	t := &Table{name: table, bq: b}
	fn(t)
	sql, err := t.build()
	if err != nil {
		// 构造期错误（非法标识符）在迁移定义期即暴露
		panic(err)
	}
	b.stmts = append(b.stmts, sql)
	for _, idx := range t.indexes {
		b.stmts = append(b.stmts, idx.build())
	}
	for _, idx := range t.customIndexes {
		b.stmts = append(b.stmts, idx.build())
	}
	b.stmts = append(b.stmts, t.post...)
}

// DropTable 删表（破坏性：调用方迁移文件名须标注 _destructive）。
func (b *Builder) DropTable(table string) {
	validateTableIdent(table)
	q, err := b.q(table)
	if err != nil {
		panic(err)
	}
	b.stmts = append(b.stmts, "DROP TABLE IF EXISTS "+q)
}

// HasColumn 增加/修改列（简单子集：ADD COLUMN）。
func (b *Builder) AddColumn(table, colDDL string) {
	validateTableIdent(table)
	q, err := b.q(table)
	if err != nil {
		panic(err)
	}
	validateDDLFragment("ADD COLUMN", colDDL)
	b.stmts = append(b.stmts, "ALTER TABLE "+q+" ADD COLUMN "+colDDL)
}

// Table 表定义。
type Table struct {
	name          string
	bq            *Builder
	cols          []colDef
	primaryKeys   []string // 复合主键约束（列清单之后渲染）
	indexes       []*Index // 列级 Index() 生成的独立索引
	constraints   []string // 表级 CHECK / FOREIGN KEY 约束
	foreignKeys   []*ForeignKey
	customIndexes []*Index
	post          []string // COMMENT 等建表后语句
}

// Index 表级索引定义（支持复合索引、唯一索引与部分索引 WHERE 谓词）。
// 链式方法须在 Create 回调内调用，构建在回调返回后统一完成。
type Index struct {
	t      *Table
	cols   []string
	name   string
	unique bool
	where  string
}

// ForeignKey 外键约束定义（单列或复合列，支持 ON DELETE / ON UPDATE 动作）。
// 链式方法须在 Create 回调内调用。
type ForeignKey struct {
	t        *Table
	cols     []string
	refTable string
	refCols  []string
	name     string
	onDelete string
	onUpdate string
}

var fkActions = map[string]bool{
	"CASCADE": true, "RESTRICT": true, "SET NULL": true, "SET DEFAULT": true, "NO ACTION": true,
}

// Index 添加表级索引（自动命名为 idx_<table>_<cols...>，可用 Name 覆盖）。
func (t *Table) Index(cols ...string) *Index {
	if len(cols) == 0 {
		panic(errs.NewError("invalid_argument", "schema: Index 需要至少一列"))
	}
	for _, c := range cols {
		validateColumnIdent(c)
		if _, err := t.bq.q(c); err != nil {
			panic(err)
		}
	}
	idx := &Index{t: t, cols: append([]string(nil), cols...)}
	t.customIndexes = append(t.customIndexes, idx)
	return idx
}

// UniqueIndex 添加唯一索引。
func (t *Table) UniqueIndex(cols ...string) *Index {
	return t.Index(cols...).Unique()
}

// Unique 标记唯一索引。
func (idx *Index) Unique() *Index { idx.unique = true; return idx }

// Name 覆盖索引名（标识符白名单校验）。
func (idx *Index) Name(name string) *Index {
	if _, err := idx.t.bq.q(name); err != nil {
		panic(err)
	}
	idx.name = name
	return idx
}

// Where 为索引追加部分索引谓词（如 "deleted_at IS NULL"）。
func (idx *Index) Where(predicate string) *Index {
	validateDDLFragment("WHERE", predicate)
	idx.where = predicate
	return idx
}

// maxPGIdentBytes 为 PostgreSQL 标识符（NAMEDATALEN - 1）字节上限。
const maxPGIdentBytes = 63

// defaultName 生成默认索引名：取表基名（忽略 schema 限定），超过 63 字节时
// 截断主体并追加 4 字节 SHA-256 十六进制后缀，保持确定性且降低截断冲突。
func (idx *Index) defaultName() string {
	table := idx.t.name
	if i := strings.LastIndexByte(table, '.'); i >= 0 {
		table = table[i+1:]
	}
	name := "idx_" + table + "_" + strings.Join(idx.cols, "_")
	if len(name) > maxPGIdentBytes {
		sum := sha256.Sum256([]byte(name))
		suffix := "_" + hex.EncodeToString(sum[:4])
		name = name[:maxPGIdentBytes-len(suffix)] + suffix
	}
	return name
}

func (idx *Index) build() string {
	name := idx.name
	if name == "" {
		name = idx.defaultName()
	}
	qn, err := idx.t.bq.q(name)
	if err != nil {
		panic(err)
	}
	qt, err := idx.t.bq.q(idx.t.name)
	if err != nil {
		panic(err)
	}
	cols := make([]string, 0, len(idx.cols))
	for _, c := range idx.cols {
		qc, err := idx.t.bq.q(c)
		if err != nil {
			panic(err)
		}
		cols = append(cols, qc)
	}
	var sb strings.Builder
	sb.WriteString("CREATE ")
	if idx.unique {
		sb.WriteString("UNIQUE ")
	}
	sb.WriteString("INDEX IF NOT EXISTS ")
	sb.WriteString(qn)
	sb.WriteString(" ON ")
	sb.WriteString(qt)
	sb.WriteString(" (")
	sb.WriteString(strings.Join(cols, ", "))
	sb.WriteString(")")
	if idx.where != "" {
		sb.WriteString(" WHERE ")
		sb.WriteString(idx.where)
	}
	return sb.String()
}

// ForeignKey 添加单列外键约束。
func (t *Table) ForeignKey(col, refTable, refCol string) *ForeignKey {
	return t.ForeignKeys([]string{col}, refTable, []string{refCol})
}

// ForeignKeys 添加复合列外键约束（cols 与 refCols 长度必须一致）。
func (t *Table) ForeignKeys(cols []string, refTable string, refCols []string) *ForeignKey {
	validateTableIdent(refTable)
	if len(cols) == 0 || len(cols) != len(refCols) {
		panic(errs.NewError("invalid_argument", "schema: ForeignKeys 列与引用列必须非空且长度一致"))
	}
	for _, c := range cols {
		validateColumnIdent(c)
		if _, err := t.bq.q(c); err != nil {
			panic(err)
		}
	}
	if _, err := t.bq.q(refTable); err != nil {
		panic(err)
	}
	for _, c := range refCols {
		validateColumnIdent(c)
		if _, err := t.bq.q(c); err != nil {
			panic(err)
		}
	}
	fk := &ForeignKey{t: t, cols: append([]string(nil), cols...), refTable: refTable, refCols: append([]string(nil), refCols...)}
	t.foreignKeys = append(t.foreignKeys, fk)
	return fk
}

// Name 为外键约束命名。
func (fk *ForeignKey) Name(name string) *ForeignKey {
	if _, err := fk.t.bq.q(name); err != nil {
		panic(err)
	}
	fk.name = name
	return fk
}

// OnDelete 设置删除动作（CASCADE / RESTRICT / SET NULL / SET DEFAULT / NO ACTION）。
func (fk *ForeignKey) OnDelete(action string) *ForeignKey {
	fk.onDelete = normalizeFKAction("ON DELETE", action)
	return fk
}

// OnUpdate 设置更新动作（CASCADE / RESTRICT / SET NULL / SET DEFAULT / NO ACTION）。
func (fk *ForeignKey) OnUpdate(action string) *ForeignKey {
	fk.onUpdate = normalizeFKAction("ON UPDATE", action)
	return fk
}

func normalizeFKAction(kind, action string) string {
	a := strings.ToUpper(strings.TrimSpace(action))
	if !fkActions[a] {
		panic(errs.NewError("invalid_argument", "schema: 非法外键动作 "+kind+" "+action))
	}
	return a
}

func (fk *ForeignKey) build() string {
	qt, err := fk.t.bq.q(fk.refTable)
	if err != nil {
		panic(err)
	}
	cols := make([]string, 0, len(fk.cols))
	for _, c := range fk.cols {
		qc, err := fk.t.bq.q(c)
		if err != nil {
			panic(err)
		}
		cols = append(cols, qc)
	}
	refCols := make([]string, 0, len(fk.refCols))
	for _, c := range fk.refCols {
		qc, err := fk.t.bq.q(c)
		if err != nil {
			panic(err)
		}
		refCols = append(refCols, qc)
	}
	var sb strings.Builder
	if fk.name != "" {
		qn, err := fk.t.bq.q(fk.name)
		if err != nil {
			panic(err)
		}
		sb.WriteString("CONSTRAINT " + qn + " ")
	}
	sb.WriteString("FOREIGN KEY (" + strings.Join(cols, ", ") + ") REFERENCES " + qt + " (" + strings.Join(refCols, ", ") + ")")
	if fk.onDelete != "" {
		sb.WriteString(" ON DELETE " + fk.onDelete)
	}
	if fk.onUpdate != "" {
		sb.WriteString(" ON UPDATE " + fk.onUpdate)
	}
	return sb.String()
}

// Check 添加表级 CHECK 约束（表达式为开发者 DDL 片段，拒绝分号/注释等危险序列）。
func (t *Table) Check(expr string) {
	validateDDLFragment("CHECK", expr)
	t.constraints = append(t.constraints, "CHECK ("+expr+")")
}

// CheckNamed 添加命名 CHECK 约束。
func (t *Table) CheckNamed(name, expr string) {
	qn, err := t.bq.q(name)
	if err != nil {
		panic(err)
	}
	validateDDLFragment("CHECK", expr)
	t.constraints = append(t.constraints, "CONSTRAINT "+qn+" CHECK ("+expr+")")
}

// Comment 追加表注释语句（COMMENT ON TABLE）。
func (t *Table) Comment(text string) {
	qt, err := t.bq.q(t.name)
	if err != nil {
		panic(err)
	}
	t.post = append(t.post, "COMMENT ON TABLE "+qt+" IS "+sqlCommentLiteral(text))
}

func validateDDLFragment(kind, expr string) {
	if strings.TrimSpace(expr) == "" {
		panic(errs.NewError("invalid_argument", "schema: "+kind+" 表达式不能为空"))
	}
	if strings.ContainsAny(expr, "\x00\r\n") || strings.Contains(expr, ";") ||
		strings.Contains(expr, "--") || strings.Contains(expr, "/*") || strings.Contains(expr, "*/") {
		panic(errs.NewError("invalid_argument", "schema: "+kind+" 表达式含非法片段"))
	}
}

func sqlLiteral(text string) string {
	return "'" + strings.ReplaceAll(text, "'", "''") + "'"
}

func sqlCommentLiteral(text string) string {
	if text == "" || strings.ContainsRune(text, 0) {
		panic(errs.NewError("invalid_argument", "schema: 注释内容不能为空或含 NUL"))
	}
	return sqlLiteral(text)
}

type colDef struct {
	name     string
	sqlType  string
	nullable bool
	unique   bool
	def      string // 已渲染的 DEFAULT 字面量（可为空）
}

func (c colDef) render(q string) string {
	var sb strings.Builder
	sb.WriteString(q + " " + c.sqlType)
	if !c.nullable {
		sb.WriteString(" NOT NULL")
	}
	if c.unique {
		sb.WriteString(" UNIQUE")
	}
	if c.def != "" {
		sb.WriteString(" DEFAULT " + c.def)
	}
	return sb.String()
}

func (t *Table) add(c colDef) *Column {
	validateColumnIdent(c.name)
	if _, err := t.bq.q(c.name); err != nil {
		panic(err)
	}
	t.cols = append(t.cols, c)
	return &Column{t: t, name: c.name, idx: len(t.cols) - 1}
}

// Column 列修饰符链；每个句柄绑定自己的列索引，延迟调用不会改错列。
type Column struct {
	t    *Table
	name string
	idx  int
}

// Nullable 允许 NULL。
func (c *Column) Nullable() *Column {
	c.t.cols[c.idx].nullable = true
	return c
}

// Unique 列唯一约束（与 Nullable/Default 调用顺序无关）。
func (c *Column) Unique() *Column {
	c.t.cols[c.idx].unique = true
	return c
}

// Index 追加独立索引（复用 Index 构建器的命名/截断规则）。
func (c *Column) Index() *Column {
	c.t.indexes = append(c.t.indexes, &Index{t: c.t, cols: []string{c.name}})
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
	if n <= 0 {
		panic(errs.NewError("invalid_argument", "schema: String 长度必须 > 0"))
	}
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
	if precision <= 0 || precision > 1000 || scale < 0 || scale > precision {
		panic(errs.NewError("invalid_argument",
			fmt.Sprintf("schema: Decimal 精度/标度非法: NUMERIC(%d,%d)", precision, scale)))
	}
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
// migrate 版本表使用）。
func (t *Table) TimestampTZNow(name string) {
	t.add(colDef{name: name, sqlType: "TIMESTAMPTZ", def: "now()"})
}

// Comment 追加列注释语句（COMMENT ON COLUMN）。
func (c *Column) Comment(text string) *Column {
	qt, err := c.t.bq.q(c.t.name)
	if err != nil {
		panic(err)
	}
	qc, err := c.t.bq.q(c.name)
	if err != nil {
		panic(err)
	}
	c.t.post = append(c.t.post, "COMMENT ON COLUMN "+qt+"."+qc+" IS "+sqlCommentLiteral(text))
	return c
}

// Default 默认值：数字/布尔裸值；字符串单引号包裹并转义内部单引号（仅拒绝 NUL）。
// 纯数字字符串（如 "0" 用于 NUMERIC）仍按裸数值输出。函数默认值请使用
// TimestampTZNow/TimestampsTZ 或 Raw，Default 会把普通字符串按字面量加引号。
func (c *Column) Default(v any) *Column {
	var lit string
	switch x := v.(type) {
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		lit = fmt.Sprint(x)
	case float32, float64:
		panic(errs.NewError("invalid_argument", "schema: Default 不接受 float（schema 仅有 Decimal 数值列，请使用 decimal/整数或数字字符串）"))
	case bool:
		lit = fmt.Sprint(x)
	case string:
		if strings.ContainsRune(x, 0) {
			panic(errs.NewError("invalid_argument", "schema: Default 不能含 NUL"))
		}
		if isNumericLiteral(x) {
			lit = x
		} else {
			lit = sqlLiteral(x)
		}
	default:
		panic(errs.NewError("invalid_argument", "schema: 不支持的 Default 类型"))
	}
	c.t.cols[c.idx].def = lit
	return c
}

func isNumericLiteral(s string) bool {
	return numericLiteralRe.MatchString(s)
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

// TP51TimestampsTZ 追加 TP5.1 时间戳/软删除预设列（ADR-078）：
// create_time/update_time TIMESTAMPTZ NOT NULL DEFAULT now() 与可空 delete_time。
// 仅迁移定义期显式调用；不修改 TimestampsTZ/SoftDeletesTZ 默认列名，不提供全局配置。
func TP51TimestampsTZ(t *Table) {
	t.TimestampTZNow("create_time")
	t.TimestampTZNow("update_time")
	t.TimestampTZ("delete_time").Nullable()
}

// PrimaryKey 复合主键（表级约束；单列自增主键用 BigIncrements/Increments）。
// 作为伪列行追加进列清单，build() 渲染为 "PRIMARY KEY (c1, c2)"。
func (t *Table) PrimaryKey(cols ...string) {
	if len(cols) == 0 {
		return
	}
	qs := make([]string, 0, len(cols))
	for _, c := range cols {
		validateColumnIdent(c)
		q, err := t.bq.q(c)
		if err != nil {
			panic(err)
		}
		qs = append(qs, q)
	}
	t.primaryKeys = append(t.primaryKeys, "PRIMARY KEY ("+strings.Join(qs, ", ")+")")
}

func (t *Table) build() (string, error) {
	q, err := t.bq.q(t.name)
	if err != nil {
		return "", err
	}
	parts := make([]string, 0, len(t.cols)+len(t.primaryKeys)+len(t.constraints)+len(t.foreignKeys))
	for _, c := range t.cols {
		qc, qerr := t.bq.q(c.name)
		if qerr != nil {
			return "", qerr
		}
		parts = append(parts, c.render(qc))
	}
	parts = append(parts, t.primaryKeys...)
	parts = append(parts, t.constraints...)
	for _, fk := range t.foreignKeys {
		parts = append(parts, fk.build())
	}
	if len(parts) == 0 {
		return "", errs.NewError("invalid_argument", "schema: 表 "+t.name+" 未定义任何列")
	}
	return "CREATE TABLE IF NOT EXISTS " + q + " (\n  " + strings.Join(parts, ",\n  ") + "\n)", nil
}
