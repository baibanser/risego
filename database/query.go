package database

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/baibanser/risego/errs"
	"github.com/jackc/pgx/v5/pgconn"
)

// Direction 排序方向枚举：禁止字符串拼接（文档 04 §4.1）。
type Direction string

const (
	Asc  Direction = "ASC"
	Desc Direction = "DESC"
)

var identRe = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)

type condKind int

const (
	condCmp     condKind = iota // col op ?
	condNull                    // col IS [NOT] NULL
	condIn                      // col IN (...)/NOT IN
	condLike                    // col LIKE ?
	condBetween                 // col BETWEEN ? AND ?
	condRaw                     // 原生片段（必须绑定）
)

type cond struct {
	conn string // AND / OR
	kind condKind
	col  string // 已引号包裹
	op   string // 依据 kind：=/IN/NOT IN/IS NULL/IS NOT NULL/LIKE
	val  any    // 单值条件（cmp/like）——避免 []any 包装分配
	vals []any  // 多值条件（in/between/raw）
	raw  string
	nph  int // 占位符数量（IN 用）
}

// QueryBuilder 链式查询构造器（ADR-002：选列方法为 Field）。
// 链式对象 MUST NOT 并发复用；每次查询构造新对象（文档 04 §4.3）。
type QueryBuilder struct {
	q             querier // nil = 仅构建模式（Build/测试用）
	db            *DB     // 来源 DB（Tx 构造的 builder 为 nil）；WithTxGuard 检测用
	metrics       MetricsHook
	logger        *slog.Logger
	slowThreshold time.Duration
	queryTimeout  time.Duration
	dialect       Dialect // ADR-012：影响 toSQL 改写与标识符引号；默认 PG
	table         string
	alias         string
	joins         []string
	cols          []string
	conds         []cond
	orders        []string
	limit         int
	noLimit       bool
	page          int
	perPage       int
	hasLimit      bool
	fullOK        bool
	err           error
}

// NewQueryBuilder 构建模式构造器（不绑定 Executor，供 Build 测试与元数据用途）。
// 预分配常用容量：10 条件构建热路径 <6 allocs（总纲 §13.3）。
func NewQueryBuilder(table string) *QueryBuilder {
	return &QueryBuilder{
		table:         table,
		cols:          make([]string, 0, 4),
		conds:         make([]cond, 0, 10),
		orders:        make([]string, 0, 2),
		slowThreshold: 200 * time.Millisecond,
	}
}

// SetQuerierForTest 测试钩子：为构建模式 builder 注入查询器（离线 SQL 断言）。
func (b *QueryBuilder) SetQuerierForTest(q querier) { b.q = q }

func newQueriedBuilder(q querier, table string) *QueryBuilder {
	b := NewQueryBuilder(table)
	b.q = q
	if d, ok := q.(Dialecter); ok {
		b.dialect = d.Dialect()
	}
	return b
}

// quoteCache 标识符引号缓存：同一标识符只校验/包裹一次（热路径零分配）。
var quoteCache sync.Map

// Quote 导出标识符引号包裹（白名单校验），供 orm 等上层使用（PG/SQLite 双引号）。
func Quote(name string) (string, error) {
	return quote(name)
}

// QuoteIdent 按方言引号包裹标识符（ADR-012）：PG/SQLite 双引号、MySQL backtick。
// 支持限定名（alias.column 逐段包裹）；白名单校验拒绝注入；orm/migrate 复用。
func QuoteIdent(name string, d Dialect) (string, error) {
	if d == DialectMySQL {
		if !strings.Contains(name, ".") {
			if !identRe.MatchString(name) {
				return "", errIdentifier(name)
			}
			return "`" + name + "`", nil
		}
		parts := strings.Split(name, ".")
		if len(parts) < 1 || len(parts) > 3 {
			return "", errIdentifier(name)
		}
		var q []string
		for _, p := range parts {
			if !identRe.MatchString(p) {
				return "", errIdentifier(name)
			}
			q = append(q, "`"+p+"`")
		}
		return strings.Join(q, "."), nil
	}
	return quoteQualified(name)
}

// quote 标识符白名单校验 + 双引号包裹（覆盖 PG 保留字，如 "user"）。
func quote(name string) (string, error) {
	if v, ok := quoteCache.Load(name); ok {
		return v.(string), nil
	}
	if !identRe.MatchString(name) {
		return "", errIdentifier(name)
	}
	q := `"` + name + `"`
	quoteCache.Store(name, q)
	return q, nil
}

// quoteQualified 限定标识符（alias.column / schema.table.column）：
// 逐段校验并引号包裹，拒绝注入。单段走 quote 缓存快路径（零分配）。
func quoteQualified(name string) (string, error) {
	return quoteQualifiedDialect(name, DialectPostgres)
}

// quoteQualifiedDialect 方言感知限定标识符（ADR-012）：MySQL backtick，其余双引号。
func quoteQualifiedDialect(name string, d Dialect) (string, error) {
	if d == DialectMySQL {
		if !strings.Contains(name, ".") {
			return QuoteIdent(name, d)
		}
		parts := strings.Split(name, ".")
		if len(parts) < 1 || len(parts) > 3 {
			return "", errIdentifier(name)
		}
		var q []string
		for _, p := range parts {
			pq, err := QuoteIdent(p, d)
			if err != nil {
				return "", err
			}
			q = append(q, pq)
		}
		return strings.Join(q, "."), nil
	}
	if !strings.Contains(name, ".") {
		return quote(name)
	}
	parts := strings.Split(name, ".")
	if len(parts) < 1 || len(parts) > 3 {
		return "", errIdentifier(name)
	}
	var q []string
	for _, p := range parts {
		pq, err := quote(p)
		if err != nil {
			return "", err
		}
		q = append(q, pq)
	}
	return strings.Join(q, "."), nil
}

func (b *QueryBuilder) fail(err error) *QueryBuilder {
	if b.err == nil {
		b.err = err
	}
	return b
}

func (b *QueryBuilder) checkIdent(kind, name string) string {
	q, err := quoteQualifiedDialect(name, b.dialect)
	if err != nil {
		b.fail(err)
		return name
	}
	return q
}

// quoteTable 方言感知的表名引号包裹（ADR-012：MySQL backtick）。
func (b *QueryBuilder) quoteTable() (string, error) {
	return quoteQualifiedDialect(b.table, b.dialect)
}

// ---- 条件 ----

// Where 单条件。val == nil 生成 IS NULL（与 TP5.1 一致，文档 04 §4.2）。
func (b *QueryBuilder) Where(col string, val any) *QueryBuilder {
	return b.addCond("AND", col, val)
}

// WhereOr 以 OR 连接前一条件的单条件。
func (b *QueryBuilder) WhereOr(col string, val any) *QueryBuilder {
	return b.addCond("OR", col, val)
}

func (b *QueryBuilder) addCond(conn, col string, val any) *QueryBuilder {
	c := b.checkIdent("列", col)
	if b.err != nil {
		return b
	}
	if val == nil {
		b.conds = append(b.conds, cond{conn: conn, kind: condNull, col: c, op: "IS NULL"})
		return b
	}
	b.conds = append(b.conds, cond{conn: conn, kind: condCmp, col: c, op: "=", val: val})
	return b
}

// WhereIn 空切片生成恒假条件 1=0（TP5.1 实际生成 IN (”)，行为差异见迁移对照表）。
func (b *QueryBuilder) WhereIn(col string, vals ...any) *QueryBuilder {
	return b.inCond("AND", "IN", col, vals)
}

// WhereNotIn 空切片不追加条件（NOT IN 空集恒真）。
func (b *QueryBuilder) WhereNotIn(col string, vals ...any) *QueryBuilder {
	return b.inCond("AND", "NOT IN", col, vals)
}

func (b *QueryBuilder) inCond(conn, op, col string, vals []any) *QueryBuilder {
	c := b.checkIdent("列", col)
	if b.err != nil {
		return b
	}
	if len(vals) == 0 {
		if op == "IN" {
			b.conds = append(b.conds, cond{conn: conn, kind: condRaw, raw: "1=0"})
		}
		return b
	}
	const maxWhereInVals = 5000
	if len(vals) > maxWhereInVals {
		return b.fail(errs.NewError("invalid_argument",
			fmt.Sprintf("WhereIn 参数数量超过上限 %d（实际 %d），请分片查询", maxWhereInVals, len(vals))))
	}
	b.conds = append(b.conds, cond{conn: conn, kind: condIn, col: c, op: op, vals: vals, nph: len(vals)})
	return b
}

func (b *QueryBuilder) WhereNull(col string) *QueryBuilder {
	return b.nullCond("AND", col, "IS NULL")
}

func (b *QueryBuilder) WhereNotNull(col string) *QueryBuilder {
	return b.nullCond("AND", col, "IS NOT NULL")
}

func (b *QueryBuilder) nullCond(conn, col, op string) *QueryBuilder {
	c := b.checkIdent("列", col)
	if b.err != nil {
		return b
	}
	b.conds = append(b.conds, cond{conn: conn, kind: condNull, col: c, op: op})
	return b
}

// WhereLike 参数化 LIKE，pattern 是绑定值。
func (b *QueryBuilder) WhereLike(col, pattern string) *QueryBuilder {
	c := b.checkIdent("列", col)
	if b.err != nil {
		return b
	}
	b.conds = append(b.conds, cond{conn: "AND", kind: condLike, col: c, val: pattern})
	return b
}

// WhereBetween a > b 返回 invalid_argument（文档 04 §4.2）。
func (b *QueryBuilder) WhereBetween(col string, a, b2 any) *QueryBuilder {
	c := b.checkIdent("列", col)
	if b.err != nil {
		return b
	}
	// 数值可比较时提前校验；非数值交由数据库
	if af, aok := toFloat(a); aok {
		if bf, bok := toFloat(b2); bok && af > bf {
			return b.fail(errs.ErrInvalid.WithMeta("reason", "WhereBetween: 下界大于上界"))
		}
	}
	b.conds = append(b.conds, cond{conn: "AND", kind: condBetween, col: c, vals: []any{a, b2}})
	return b
}

func toFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case int:
		return float64(x), true
	case int32:
		return float64(x), true
	case int64:
		return float64(x), true
	case float32:
		return float64(x), true
	case float64:
		return x, true
	case string:
		f, err := strconv.ParseFloat(x, 64)
		return f, err == nil
	}
	return 0, false
}

// WhereRaw 追加原生条件，MUST 显式绑定参数（S01）。
func (b *QueryBuilder) WhereRaw(sql string, args ...any) *QueryBuilder {
	if len(args) == 0 {
		return b.fail(errs.NewError("invalid_argument", "WhereRaw 必须显式传绑定值"))
	}
	b.conds = append(b.conds, cond{conn: "AND", kind: condRaw, raw: sql, vals: args})
	return b
}

// ---- JSONB 查询（文档 04 §4.1，v1.1.x P1） ----

// jsonPathOpRe 运算符精确白名单（v1.3.4 收紧）：仅接受注释契约声明的
// 6 个比较运算符，拒绝 ==、!、>< 等合法字符组成的无意义组合。
var jsonPathOpRe = regexp.MustCompile(`^(?:=|!=|>=|<=|>|<)$`)

// parseJSONPath 将 `$.a.b[0]` 解析为段数组 ["a","b","0"]（SEC-001）。
// 仅接受 $ 开头、点分隔的 [A-Za-z0-9_]+ 标识符段与 [N] 数字下标；
// 引号、注释符、运算符、空段等一律拒绝，杜绝 path 注入面。
func parseJSONPath(path string) ([]string, error) {
	invalid := func(reason string) error {
		return errs.NewError("invalid_argument", "JSON path 非法("+reason+"): "+path)
	}
	if path == "" || path[0] != '$' {
		return nil, invalid("必须以 $ 开头")
	}
	body := path[1:]
	if body == "" {
		return nil, invalid("路径为空")
	}
	var segs []string
	for body != "" {
		switch body[0] {
		case '.':
			body = body[1:]
			i := 0
			for i < len(body) && isJSONPathSegByte(body[i]) {
				i++
			}
			if i == 0 {
				return nil, invalid("含空段或非法字符")
			}
			segs = append(segs, body[:i])
			body = body[i:]
		case '[':
			j := strings.IndexByte(body, ']')
			if j < 1 || !allDigits(body[1:j]) {
				return nil, invalid("数组下标非法")
			}
			segs = append(segs, body[1:j])
			body = body[j+1:]
		default:
			return nil, invalid("含非法字符")
		}
	}
	return segs, nil
}

func isJSONPathSegByte(c byte) bool {
	return c == '_' || (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func allDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return len(s) > 0
}

// jsonPathCond JSONB 路径条件公共实现（SEC-001）：
//   - PostgreSQL：path 参数化，col #>> text[]（段数组作为绑定参数）。
//   - MySQL/SQLite：保留既有 col->>'path' 字面语法（path 已严格校验，
//     白名单字符集内不含引号/注释/运算符，无注入可能）；
//     完整 JSON 方言函数分支（JSON_EXTRACT/json_extract）留待后续版本。
func (b *QueryBuilder) jsonPathCond(conn, col, path, op string, val any) *QueryBuilder {
	c := b.checkIdent("列", col)
	if b.err != nil {
		return b
	}
	if !jsonPathOpRe.MatchString(op) {
		return b.fail(errs.NewError("invalid_argument", "WhereJSONPath op 白名单外: "+op))
	}
	segs, err := parseJSONPath(path)
	if err != nil {
		return b.fail(err)
	}
	if b.dialect == DialectMySQL || b.dialect == DialectSQLite {
		b.conds = append(b.conds, cond{conn: conn, kind: condRaw,
			raw: c + `->>'` + path + `' ` + op + ` ?`, vals: []any{val}})
		return b
	}
	b.conds = append(b.conds, cond{conn: conn, kind: condRaw,
		raw: c + ` #>> ? ` + op + ` ?`, vals: []any{segs, val}})
	return b
}

// WhereJSONPath JSONB 路径查询：col #>> ? op ?（path 参数化）。
// op 白名单：= != > < >= <=。
func (b *QueryBuilder) WhereJSONPath(col, path, op string, val any) *QueryBuilder {
	return b.jsonPathCond("AND", col, path, op, val)
}

// dialectName 方言名（守卫错误消息用）。
func dialectName(d Dialect) string {
	switch d {
	case DialectMySQL:
		return "MySQL"
	case DialectSQLite:
		return "SQLite"
	default:
		return "PostgreSQL"
	}
}

// WhereJSONContains JSONB 包含：col @> ?。
// 仅 PostgreSQL（PG-only 能力，v1.4.0 C2 守卫；MySQL/SQLite 无 @> 运算符，
// 此前渲染无效 SQL；见 docs/db-dialects.md）。
func (b *QueryBuilder) WhereJSONContains(col string, val any) *QueryBuilder {
	c := b.checkIdent("列", col)
	if b.err != nil {
		return b
	}
	if b.dialect != DialectPostgres {
		return b.fail(errs.NewError("invalid_argument",
			"WhereJSONContains 仅支持 PostgreSQL（当前方言 "+dialectName(b.dialect)+"；PG-only 能力，见 docs/db-dialects.md）"))
	}
	b.conds = append(b.conds, cond{conn: "AND", kind: condRaw,
		raw: c + ` @> ?`, vals: []any{val}})
	return b
}

// WhereJSONKeyExists JSONB 键存在：PG 下生成等价的 jsonb_exists(col, key)。
// 仅 PostgreSQL（PG-only 能力，v1.4.0 C2 守卫）。
// v1.7.2（F-04）：不再使用裸 `?` 运算符（会被占位符渲染误判），改用 jsonb_exists
// 函数调用，参数经统一占位符渲染绑定。
func (b *QueryBuilder) WhereJSONKeyExists(col, key string) *QueryBuilder {
	c := b.checkIdent("列", col)
	if b.err != nil {
		return b
	}
	if b.dialect != DialectPostgres {
		return b.fail(errs.NewError("invalid_argument",
			"WhereJSONKeyExists 仅支持 PostgreSQL（当前方言 "+dialectName(b.dialect)+"；PG-only 能力，见 docs/db-dialects.md）"))
	}
	b.conds = append(b.conds, cond{conn: "AND", kind: condRaw,
		raw: "jsonb_exists(" + c + ", ?)", vals: []any{key}})
	return b
}

// ---- 标识 / 排序 / 限制 ----

// Field 选列（ADR-002 正式名；无 Select 方法）。
func (b *QueryBuilder) Field(cols ...string) *QueryBuilder {
	for _, c := range cols {
		b.cols = append(b.cols, b.checkIdent("列", c))
	}
	return b
}

// OrderBy 方向为枚举。
func (b *QueryBuilder) OrderBy(col string, dir Direction) *QueryBuilder {
	c := b.checkIdent("列", col)
	if b.err != nil {
		return b
	}
	if dir != Asc && dir != Desc {
		return b.fail(errs.NewError("invalid_argument", "OrderBy 方向仅允许 Asc/Desc"))
	}
	b.orders = append(b.orders, c+" "+string(dir))
	return b
}

// Limit n<=0 返回 invalid_argument（ADR-005）。
func (b *QueryBuilder) Limit(n int) *QueryBuilder {
	if n <= 0 {
		return b.fail(errs.ErrInvalid.WithMeta("reason", "Limit 参数必须 > 0；无限制读查询用 NoLimit()"))
	}
	b.limit, b.hasLimit = n, true
	return b
}

// NoLimit 显式声明读查询不限行数；同时清除既有 Limit/Page 状态（后调用者
// 优先，避免克隆 Builder 携带分页状态时拼接出重复 LIMIT）；不豁免写操作空条件检查。
func (b *QueryBuilder) NoLimit() *QueryBuilder {
	b.noLimit = true
	b.page = 0
	b.perPage = 0
	b.hasLimit = false
	b.limit = 0
	return b
}

// HasExplicitLimit 报告查询是否已带行数限制（orm First 补 LIMIT 1 用）。
func (b *QueryBuilder) HasExplicitLimit() bool {
	return b.page > 0 || (b.hasLimit && b.limit > 0) || b.noLimit
}

// Page 分页，page/perPage 必须 >= 1。
func (b *QueryBuilder) Page(page, perPage int) *QueryBuilder {
	if page < 1 || perPage < 1 {
		return b.fail(errs.ErrInvalid.WithMeta("reason", "Page 参数必须 >= 1"))
	}
	b.page, b.perPage = page, perPage
	b.hasLimit = true
	return b
}

// AllowFullTable 空条件写操作的显式逃生口。
func (b *QueryBuilder) AllowFullTable() *QueryBuilder {
	b.fullOK = true
	return b
}

// ---- SQL 生成（纯函数，测试与 doctest 覆盖） ----

// Build 生成 SELECT 语句与参数；占位符为 ?（通用/离线形态，ADR-019）。
// err 为构建期累积错误（如非法标识符、Limit<=0、WhereRaw 占位符数量不匹配）。
// 方言执行形态由 SQL() 在构建期直接渲染（PG $n / MySQL、SQLite ?），不再做
// 执行期全串替换（v1.7.2 F-04）。
func (b *QueryBuilder) Build() (string, []any, error) {
	return b.buildSelect(true)
}

// SQL 返回可直接执行的 SQL（PG 生成 $n；MySQL/SQLite 保留 ?）与参数。
func (b *QueryBuilder) SQL() (string, []any, error) {
	return b.buildSelect(false)
}

// phState 占位符渲染状态：generic=true 输出 ?（Build 离线形态）；
// 否则按方言输出 PG $n 或 MySQL/SQLite ?，序号全局连续。
type phState struct {
	dialect Dialect
	generic bool
	n       int
}

func (p *phState) next() string {
	p.n++
	if p.generic || p.dialect != DialectPostgres {
		return "?"
	}
	return "$" + strconv.Itoa(p.n)
}

func (b *QueryBuilder) newPH(generic bool) *phState {
	return &phState{dialect: b.dialect, generic: generic}
}

func (b *QueryBuilder) buildSelect(generic bool) (string, []any, error) {
	if b.err != nil {
		return "", nil, b.err
	}
	tbl, err := b.quoteTable()
	if err != nil {
		return "", nil, err
	}
	var sb strings.Builder
	sb.Grow(256)
	sb.WriteString("SELECT ")
	if len(b.cols) > 0 {
		for i, c := range b.cols {
			if i > 0 {
				sb.WriteString(", ")
			}
			sb.WriteString(c)
		}
	} else {
		sb.WriteString("*")
	}
	sb.WriteString(" FROM ")
	sb.WriteString(tbl)
	if b.alias != "" {
		aq, err := quote(b.alias)
		if err != nil {
			return "", nil, err
		}
		sb.WriteString(" AS ")
		sb.WriteString(aq)
	}
	for _, j := range b.joins {
		sb.WriteString(" ")
		sb.WriteString(j)
	}
	ph := b.newPH(generic)
	args := make([]any, 0, len(b.conds))
	if len(b.conds) > 0 {
		sb.WriteString(" WHERE ")
		for i := range b.conds {
			if i > 0 {
				sb.WriteString(" ")
				sb.WriteString(b.conds[i].conn)
				sb.WriteString(" ")
			}
			var rerr error
			args, rerr = b.renderCond(&sb, b.conds[i], args, ph)
			if rerr != nil {
				return "", nil, rerr
			}
		}
	}
	if len(b.orders) > 0 {
		sb.WriteString(" ORDER BY ")
		for i, o := range b.orders {
			if i > 0 {
				sb.WriteString(", ")
			}
			sb.WriteString(o)
		}
	}
	switch {
	case b.page > 0:
		sb.WriteString(" LIMIT ")
		sb.WriteString(strconv.Itoa(b.perPage))
		sb.WriteString(" OFFSET ")
		sb.WriteString(strconv.Itoa((b.page - 1) * b.perPage))
	case b.hasLimit && b.limit > 0:
		sb.WriteString(" LIMIT ")
		sb.WriteString(strconv.Itoa(b.limit))
	case b.noLimit:
		// 无 LIMIT 子句
	default:
		sb.WriteString(" LIMIT 0") // 未声明 Limit/Page/NoLimit 的读查询默认安全空集
	}
	return sb.String(), args, nil
}

// renderCond 渲染单条件到 sb：占位符按 ph 方言直接输出（ADR-027 F-04）。
func (b *QueryBuilder) renderCond(sb *strings.Builder, c cond, args []any, ph *phState) ([]any, error) {
	switch c.kind {
	case condCmp:
		sb.WriteString("(" + c.col + " " + c.op + " " + ph.next() + ")")
		args = append(args, c.val)
	case condNull:
		sb.WriteString("(" + c.col + " " + c.op + ")")
	case condIn:
		if c.nph == 0 {
			sb.WriteString("(" + c.col + " " + c.op + " ())")
			return args, nil
		}
		sb.WriteString("(" + c.col + " " + c.op + " (")
		for i := 0; i < c.nph; i++ {
			if i > 0 {
				sb.WriteString(",")
			}
			sb.WriteString(ph.next())
		}
		sb.WriteString("))")
		args = append(args, c.vals...)
	case condLike:
		sb.WriteString("(" + c.col + " LIKE " + ph.next() + ")")
		args = append(args, c.val)
	case condBetween:
		sb.WriteString("(" + c.col + " BETWEEN " + ph.next() + " AND " + ph.next() + ")")
		args = append(args, c.vals...)
	case condRaw:
		rendered, err := convertRawPlaceholders(c.raw, len(c.vals), ph)
		if err != nil {
			return nil, err
		}
		sb.WriteString("(" + rendered + ")")
		args = append(args, c.vals...)
	}
	return args, nil
}

// convertRawPlaceholders 将 raw 片段中的真实占位符按当前 ph 渲染；
// 跳过单引号字符串、双引号/反引号标识符、-- 与 /* */ 注释、PG dollar-quoted 字符串，
// 因此字面量 '?' 不再被误改写；并校验占位符数量与绑定参数数量一致。
func convertRawPlaceholders(raw string, argc int, ph *phState) (string, error) {
	var sb strings.Builder
	sb.Grow(len(raw))
	count := 0
	i := 0
	n := len(raw)
	for i < n {
		ch := raw[i]
		switch {
		case ch == '\'' || ch == '"' || ch == '`':
			quoteCh := ch
			j := i + 1
			for j < n {
				if raw[j] == quoteCh {
					if j+1 < n && raw[j+1] == quoteCh {
						j += 2
						continue
					}
					j++
					break
				}
				j++
			}
			sb.WriteString(raw[i:j])
			i = j
		case ch == '-' && i+1 < n && raw[i+1] == '-':
			j := strings.IndexByte(raw[i:], '\n')
			if j < 0 {
				sb.WriteString(raw[i:])
				i = n
			} else {
				sb.WriteString(raw[i : i+j+1])
				i += j + 1
			}
		case ch == '/' && i+1 < n && raw[i+1] == '*':
			j := strings.Index(raw[i+2:], "*/")
			if j < 0 {
				sb.WriteString(raw[i:])
				i = n
			} else {
				end := i + 2 + j + 2
				sb.WriteString(raw[i:end])
				i = end
			}
		case ch == '$':
			// PG dollar-quoted 字符串（$tag$...$tag$ 或 $$...$$）
			j := i + 1
			for j < n && isDollarTagByte(raw[j]) {
				j++
			}
			if j < n && raw[j] == '$' {
				tag := raw[i : j+1]
				if k := strings.Index(raw[j+1:], tag); k >= 0 {
					end := j + 1 + k + len(tag)
					sb.WriteString(raw[i:end])
					i = end
					continue
				}
			}
			sb.WriteByte(ch)
			i++
		case ch == '?':
			count++
			sb.WriteString(ph.next())
			i++
		default:
			sb.WriteByte(ch)
			i++
		}
	}
	if count != argc {
		return "", errs.NewError("invalid_argument",
			fmt.Sprintf("WhereRaw 占位符数量(%d)与绑定参数数量(%d)不一致（JSONB ? 运算符请改用 jsonb_exists(col, ?)）", count, argc))
	}
	return sb.String(), nil
}

func isDollarTagByte(c byte) bool {
	return c == '_' || (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

// buildWherePh 以已有 ph 状态输出 WHERE 子句（供带前导占位符的写语句复用）。
func (b *QueryBuilder) buildWherePh(ph *phState) (string, []any, bool, error) {
	if len(b.conds) == 0 {
		return "", nil, false, nil
	}
	var sb strings.Builder
	sb.Grow(128)
	var args []any
	for i := range b.conds {
		if i > 0 {
			sb.WriteString(" ")
			sb.WriteString(b.conds[i].conn)
			sb.WriteString(" ")
		}
		var err error
		args, err = b.renderCond(&sb, b.conds[i], args, ph)
		if err != nil {
			return "", nil, false, err
		}
	}
	return " WHERE " + sb.String(), args, true, nil
}

// buildWhere 输出 WHERE 子句（Count/聚合/Delete 等从参数序号 1 开始的语句复用）。
func (b *QueryBuilder) buildWhere() (string, []any, bool) {
	ph := b.newPH(false)
	w, args, ok, err := b.buildWherePh(ph)
	if err != nil {
		b.err = err
		return "", nil, false
	}
	return w, args, ok
}

// DropNullCond 移除「col IS NULL」形态的条件（orm Unscoped 用：
// 移除查询构造时置入的软删除过滤）。按当前方言引号匹配（ADR-027）。
func (b *QueryBuilder) DropNullCond(col string) {
	q, err := quoteQualifiedDialect(col, b.dialect)
	if err != nil {
		return
	}
	for i, c := range b.conds {
		if c.kind == condNull && c.col == q && c.op == "IS NULL" {
			b.conds = append(b.conds[:i], b.conds[i+1:]...)
			return
		}
	}
}

// sortedMapKeys 返回按字典序排序的 map 键（稳定 SQL 文本，提升语句/计划缓存命中）。
func sortedMapKeys(data map[string]any) []string {
	keys := make([]string, 0, len(data))
	for k := range data {
		keys = append(keys, k)
	}
	sortStrings(keys)
	return keys
}

// WithDialect 显式设置方言（直建 builder 用；DB.Table 路径自动从 exec 断言获取，ADR-012）。
func (b *QueryBuilder) WithDialect(d Dialect) *QueryBuilder {
	b.dialect = d
	return b
}

// guardCheck WithTxGuard（Debug）检测：事务闭包内经 db 发起的操作直接 panic，
// 提示改用 tx（文档 04 §7.2「事务内误用 db」最难排查，故在开发期拦下）。
func (b *QueryBuilder) guardCheck(ctx context.Context) {
	if b.db != nil && b.db.guard && ctx.Value(txKey{}) != nil {
		panic(errs.NewError("internal_error",
			"事务内误用 db：请使用 Transaction 闭包参数 tx 操作（文档 04 §7.2，WithTxGuard）"))
	}
}

func (b *QueryBuilder) exec(ctx context.Context, sql string, args ...any) (Result, error) {
	b.guardCheck(ctx)
	if b.err != nil {
		return nil, b.err
	}
	if b.q == nil {
		return nil, errNoExecutor()
	}
	start := time.Now()
	tag, err := execWithTimeout(ctx, b.queryTimeout, b.q, sql, args...)
	b.observe(sql, time.Since(start))
	return tag, err
}

func (b *QueryBuilder) rows(ctx context.Context, sql string, args []any) (Rows, error) {
	b.guardCheck(ctx)
	if b.err != nil {
		return nil, b.err
	}
	if b.q == nil {
		return nil, errNoExecutor()
	}
	start := time.Now()
	r, err := queryWithTimeout(ctx, b.queryTimeout, b.q, sql, args...)
	b.observe(sql, time.Since(start))
	return r, err
}

// observe 上报查询耗时（慢 SQL → 指标 + Warn 日志，总纲 §8.8/§11.2）。
// v1.7.4 P-05：慢查询输出结构化日志（占位 SQL 文本，不含绑定参数值）。
func (b *QueryBuilder) observe(sql string, d time.Duration) {
	observeDB(b.metrics, b.logger, b.slowThreshold, b.table, sql, d)
}

// observeDB 统一 DB 观测：指标上报 + 慢查询结构化 Warn 日志（v1.7.5：ORM 与 QueryBuilder 共用）。
func observeDB(metrics MetricsHook, logger *slog.Logger, threshold time.Duration, table, sqlStr string, d time.Duration) {
	if threshold <= 0 {
		threshold = 200 * time.Millisecond
	}
	if metrics != nil {
		if m, ok := metrics.(interface {
			ObserveDBQueryWithSlowThreshold(string, string, time.Duration, time.Duration)
		}); ok {
			m.ObserveDBQueryWithSlowThreshold(table, sqlOp(sqlStr), d, threshold)
		} else {
			metrics.ObserveDBQuery(table, sqlOp(sqlStr), d)
		}
	}
	if logger != nil && d >= threshold {
		q := sqlStr
		if len(q) > 512 {
			q = q[:512] + "..."
		}
		logger.Warn("slow query", "table", table, "op", sqlOp(sqlStr),
			"duration_ms", d.Milliseconds(), "sql", q)
	}
}

func sqlOp(sql string) string {
	s := strings.TrimSpace(sql)
	switch {
	case strings.HasPrefix(s, "SELECT"):
		return "select"
	case strings.HasPrefix(s, "INSERT"):
		return "insert"
	case strings.HasPrefix(s, "UPDATE"):
		return "update"
	case strings.HasPrefix(s, "DELETE"):
		return "delete"
	default:
		return "other"
	}
}

// Get 取多行（TP select() 心智的对应物，ADR-002）。
func (b *QueryBuilder) Get(ctx context.Context) ([]map[string]any, error) {
	sql, args, err := b.SQL()
	if err != nil {
		return nil, err
	}
	rows, err := b.rows(ctx, sql, args)
	if err != nil {
		return nil, wrapDB(err)
	}
	defer rows.Close()
	return collect(rows)
}

// First 取单行；未命中返回 errs.ErrNotFound（与 orm.Find 语义一致）。
func (b *QueryBuilder) First(ctx context.Context) (map[string]any, error) {
	sql, args, err := b.limitOne()
	if err != nil {
		return nil, err
	}
	rows, err := b.rows(ctx, sql, args)
	if err != nil {
		return nil, wrapDB(err)
	}
	defer rows.Close()
	got, err := collect(rows)
	if err != nil {
		return nil, wrapDB(err)
	}
	if len(got) == 0 {
		return nil, errs.ErrNotFound
	}
	return got[0], nil
}

// Value 取首行单列；未命中返回 errs.ErrNotFound。
func (b *QueryBuilder) Value(ctx context.Context, col string) (any, error) {
	sel := b.clone()
	sel.cols = []string{sel.checkIdent("列", col)}
	sel.orders = nil
	sql, args, err := sel.limitOne()
	if err != nil {
		return nil, err
	}
	rows, err := sel.rows(ctx, sql, args)
	if err != nil {
		return nil, wrapDB(err)
	}
	defer rows.Close()
	if !rows.Next() {
		if rows.Err() != nil {
			return nil, wrapDB(rows.Err())
		}
		return nil, errs.ErrNotFound
	}
	// 走 Values()（经适配器方言归一化，CORE-003）：直接 Scan(&v) 会绕过
	// mysql/sqlite 适配器的文本列 []byte→string 转换，与 Get 契约不一致。
	vals, err := rows.Values()
	if err != nil {
		return nil, wrapDB(err)
	}
	if len(vals) == 0 {
		return nil, errs.ErrNotFound
	}
	return vals[0], nil
}

// limitOne 生成单行查询：清除默认 LIMIT 0（Build 的安全默认），
// 显式追加 LIMIT 1（修复：原先 Build 后已含 "LIMIT 0"，再追加会生成
// "LIMIT 0 LIMIT 1" 语法错误，或被 Contains("LIMIT") 判断吞掉导致恒空集）。
func (b *QueryBuilder) limitOne() (string, []any, error) {
	clone := b.clone()
	clone.noLimit = true
	clone.page = 0
	clone.perPage = 0
	clone.hasLimit = false
	clone.limit = 0
	sql, args, err := clone.buildSelect(false)
	if err != nil {
		return "", nil, err
	}
	return sql + " LIMIT 1", args, nil
}

// Count 聚合计数；空集返回 0（文档 04 §4.1）。
func (b *QueryBuilder) Count(ctx context.Context) (int64, error) {
	if b.err != nil {
		return 0, b.err
	}
	tbl, err := b.quoteTable()
	if err != nil {
		return 0, err
	}
	from := tbl
	if b.alias != "" {
		aq, err := quote(b.alias)
		if err != nil {
			return 0, err
		}
		from += " AS " + aq
	}
	for _, j := range b.joins {
		from += " " + j
	}
	sql := "SELECT count(*) FROM " + from
	args := []any{}
	if w, wargs, ok := b.buildWhere(); ok {
		sql += w
		args = append(args, wargs...)
	}
	if b.err != nil {
		return 0, b.err
	}
	rows, err := b.rows(ctx, sql, args)
	if err != nil {
		return 0, wrapDB(err)
	}
	defer rows.Close()
	if !rows.Next() {
		return 0, wrapDB(rows.Err())
	}
	var n int64
	if err := rows.Scan(&n); err != nil {
		return 0, wrapDB(err)
	}
	return n, nil
}

// Insert 写入单行，返回受影响行数。
func (b *QueryBuilder) Insert(ctx context.Context, data map[string]any) (int64, error) {
	if b.err != nil {
		return 0, b.err
	}
	tbl, err := b.quoteTable()
	if err != nil {
		return 0, err
	}
	keys := sortedMapKeys(data)
	cols := make([]string, 0, len(data))
	ph := make([]string, 0, len(data))
	args := make([]any, 0, len(data))
	phs := b.newPH(false)
	for _, k := range keys {
		cols = append(cols, b.checkIdent("列", k))
		ph = append(ph, phs.next())
		args = append(args, data[k])
	}
	if b.err != nil {
		return 0, b.err
	}
	tag, err := b.exec(ctx, "INSERT INTO "+tbl+" ("+strings.Join(cols, ", ")+") VALUES ("+strings.Join(ph, ", ")+")", args...)
	if err != nil {
		return 0, wrapDB(err)
	}
	return tag.RowsAffected(), nil
}

// InsertGetID 用 INSERT ... RETURNING id（ADR-005：连接池下 lastval/lastInsertId 不可靠）。
func (b *QueryBuilder) InsertGetID(ctx context.Context, data map[string]any) (int64, error) {
	if b.err != nil {
		return 0, b.err
	}
	// P2-06：与 Row/Exec 路径一致走 TxGuard 与观测。
	b.guardCheck(ctx)
	if b.err != nil {
		return 0, b.err
	}
	tbl, err := b.quoteTable()
	if err != nil {
		return 0, err
	}
	keys := sortedMapKeys(data)
	cols := make([]string, 0, len(data))
	ph := make([]string, 0, len(data))
	args := make([]any, 0, len(data))
	phs := b.newPH(false)
	for _, k := range keys {
		cols = append(cols, b.checkIdent("列", k))
		ph = append(ph, phs.next())
		args = append(args, data[k])
	}
	if b.err != nil {
		return 0, b.err
	}
	insertSQL := "INSERT INTO " + tbl + " (" + strings.Join(cols, ", ") + ") VALUES (" + strings.Join(ph, ", ") + ")"
	if b.dialect == DialectPostgres {
		// ADR-005：PG 走 RETURNING（连接池下 lastval 不可靠）；经 b.rows 统一
		// guard + 观测（P2-06）。
		rows, err := b.rows(ctx, insertSQL+" RETURNING id", args)
		if err != nil {
			return 0, wrapDB(err)
		}
		defer rows.Close()
		if !rows.Next() {
			return 0, wrapDB(rows.Err())
		}
		var id int64
		if err := rows.Scan(&id); err != nil {
			return 0, wrapDB(err)
		}
		return id, nil
	}
	// ADR-012：MySQL/SQLite 经 IDInsertExecer（driver 同连接 LastInsertId）
	ie, ok := b.q.(IDInsertExecer)
	if !ok {
		return 0, errs.NewError("internal_error", "database: 当前方言不支持 InsertGetID（缺少 IDInsertExecer）")
	}
	start := time.Now()
	idStr, err := ie.ExecReturningID(ctx, insertSQL, args...)
	b.observe(insertSQL, time.Since(start))
	if err != nil {
		return 0, wrapDB(err)
	}
	var id int64
	if _, err := fmt.Sscan(idStr, &id); err != nil {
		return 0, wrapDB(err)
	}
	return id, nil
}

// Update 空条件 MUST panic，逃生口 AllowFullTable()（文档 04 §4.2）。
func (b *QueryBuilder) Update(ctx context.Context, data map[string]any) (int64, error) {
	if b.err != nil {
		return 0, b.err
	}
	b.requireWhere()
	if b.err != nil {
		return 0, b.err
	}
	tbl, err := b.quoteTable()
	if err != nil {
		return 0, err
	}
	sets := make([]string, 0, len(data))
	args := make([]any, 0, len(data))
	phs := b.newPH(false)
	if len(data) == 0 {
		return 0, errs.NewError("invalid_argument", "Update 数据不能为空")
	}
	for _, k := range sortedMapKeys(data) {
		sets = append(sets, b.checkIdent("列", k)+" = "+phs.next())
		args = append(args, data[k])
	}
	if b.err != nil {
		return 0, b.err
	}
	sql := "UPDATE " + tbl + " SET " + strings.Join(sets, ", ")
	if w, wargs, ok, werr := b.buildWherePh(phs); werr != nil {
		return 0, werr
	} else if ok {
		sql += w
		args = append(args, wargs...)
	}
	tag, err := b.exec(ctx, sql, args...)
	if err != nil {
		return 0, wrapDB(err)
	}
	return tag.RowsAffected(), nil
}

// Delete 空条件 MUST panic（与 TP5.1 delete without condition 异常同构）。
func (b *QueryBuilder) Delete(ctx context.Context) (int64, error) {
	if b.err != nil {
		return 0, b.err
	}
	b.requireWhere()
	if b.err != nil {
		return 0, b.err
	}
	tbl, err := b.quoteTable()
	if err != nil {
		return 0, err
	}
	sql := "DELETE FROM " + tbl
	args := []any{}
	if w, wargs, ok := b.buildWhere(); ok {
		sql += w
		args = append(args, wargs...)
	}
	tag, err := b.exec(ctx, sql, args...)
	if err != nil {
		return 0, wrapDB(err)
	}
	return tag.RowsAffected(), nil
}

func (b *QueryBuilder) requireWhere() {
	if len(b.conds) == 0 && !b.fullOK {
		// 冻结契约（文档 04 §4.2）：空条件写操作 MUST panic，防全表误操作
		panic(errs.NewError("internal_error",
			"Update/Delete 无 WHERE 条件：为防全表误操作已拦截；确需全表请显式 AllowFullTable()"))
	}
}

func (b *QueryBuilder) clone() *QueryBuilder {
	nb := *b
	nb.cols = append([]string(nil), b.cols...)
	nb.conds = make([]cond, len(b.conds))
	for i, c := range b.conds {
		if c.vals != nil {
			c.vals = append([]any(nil), c.vals...)
		}
		nb.conds[i] = c
	}
	nb.orders = append([]string(nil), b.orders...)
	nb.joins = append([]string(nil), b.joins...)
	return &nb
}

// Clone 返回 Builder 的独立副本（含条件、Join、选列、排序与分页状态）；
// 供 ORM 游标分页等场景基于既有条件继续构造，避免修改原 Builder（ADR-027）。
func (b *QueryBuilder) Clone() *QueryBuilder {
	if b == nil {
		return nil
	}
	return b.clone()
}

// ResetOrderBy 清除已累积的 ORDER BY（游标分页接管 keyset 排序时使用，ADR-027）。
func (b *QueryBuilder) ResetOrderBy() *QueryBuilder {
	b.orders = b.orders[:0]
	return b
}

func collect(rows Rows) ([]map[string]any, error) {
	return collectRows(rows)
}

func collectRows(rows Rows) ([]map[string]any, error) {
	if rows == nil {
		return nil, errs.NewError("internal_error", "database: 行集为空")
	}
	cols := rows.Columns()
	out := make([]map[string]any, 0, 8)
	for rows.Next() {
		vals, err := rows.Values()
		if err != nil {
			return nil, err
		}
		m := make(map[string]any, len(cols))
		for i, name := range cols {
			m[name] = vals[i]
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// WrapError 导出错误标准化入口（供 orm 等上层复用，不暴露 pgx 类型；v1.7.1，ADR-026）。
func WrapError(err error) error { return wrapDB(err) }

func wrapDB(err error) error {
	if err == nil {
		return nil
	}
	// 已标准化错误（db.* 或业务/校验错误）直接透传，不降级为 internal_error。
	var ee *errs.Error
	if errors.As(err, &ee) {
		return err
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "23505":
			return errs.Wrap(err, "db.unique_violation", "唯一约束冲突")
		case "40001", "40P01":
			return errs.Wrap(err, "db.deadlock", "数据库冲突，请重试")
		}
	}
	return errs.Wrap(err, "internal_error", "数据库操作失败")
}
