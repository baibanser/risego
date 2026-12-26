package database

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/baibanser/risego/v2/errs"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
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
	condCmp        condKind = iota // col op ?
	condNull                       // col IS [NOT] NULL
	condIn                         // col IN (...)/NOT IN
	condLike                       // col LIKE ?
	condBetween                    // col BETWEEN ? AND ?
	condRaw                        // 原生片段（可绑定参数）
	condGroup                      // 括号条件分组
	condInSubquery                 // col [NOT] IN (子查询)
	condExists                     // [NOT] EXISTS (子查询)
	condCmpCol                     // col op otherCol（关联子查询列比较）
)

type cond struct {
	conn  string // AND / OR
	kind  condKind
	col   string // 已引号包裹
	op    string // 依据 kind：=/IN/NOT IN/IS NULL/IS NOT NULL/LIKE/EXISTS
	val   any    // 单值条件（cmp/like）——避免 []any 包装分配
	vals  []any  // 多值条件（in/between/raw）
	raw   string
	col2  string        // condCmpCol 右侧已引号列
	sub   *QueryBuilder // condInSubquery/condExists 冻结子查询
	group []cond        // condGroup 子条件
	nph   int           // 占位符数量（IN 用）
}

// selectItem 类型化 SELECT 列表项：标识符列或窗口表达式快照（R-13）。
type selectItem struct {
	text   string
	window bool
}

// cteDef 有序非递归 CTE 定义（查询节点在 With 时冻结）。
type cteDef struct {
	name   string
	quoted string
	query  *QueryBuilder
}

// QueryBuilder 链式查询构造器（ADR-002：选列方法为 Field）。
// 链式对象 MUST NOT 并发复用；每次查询构造新对象（文档 04 §4.3）。
type QueryBuilder struct {
	q                 querier // nil = 仅构建模式（Build/测试用）
	db                *DB     // 来源 DB（Tx 构造的 builder 为 nil）；WithTxGuard 检测用
	metrics           MetricsHook
	logger            *slog.Logger
	slowThreshold     time.Duration
	queryTimeout      time.Duration
	table             string
	alias             string
	joins             []string
	selects           []selectItem
	conds             []cond
	scopes            []cond // 强制条件（ScopeWhere）：在括号外 AND，不受用户 OR 影响
	ctes              []cteDef
	groups            []string
	havings           []cond
	distinct          bool
	distinctOn        []string
	orders            []string
	lockClause        string
	limit             int
	noLimit           bool
	page              int
	perPage           int
	hasLimit          bool
	fullOK            bool
	allowMissingRange bool // 兼容逃生口：true 时顶层缺失范围渲染 LIMIT 0（零值严格，ADR-086）
	err               error
}

// NewQueryBuilder 构建模式构造器（不绑定 Executor，供 Build 测试与元数据用途）。
// 预分配常用容量：10 条件构建热路径 <6 allocs（总纲 §13.3）。
func NewQueryBuilder(table string) *QueryBuilder {
	return &QueryBuilder{
		table:         table,
		selects:       make([]selectItem, 0, 4),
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
	return b
}

// quoteCache 有界标识符引号缓存（R-11/ADR-043；v1.7.19 复核 P-07 分片降低全局锁争用）：
// 同一标识符只校验/包裹一次；按内联 FNV-1a 哈希分片，每片独立锁与容量上限，
// 总容量仍为 4096；某片满时仅清空该片，避免合法长标识符造成无界增长。
const (
	maxQuoteCacheEntries = 4096
	quoteCacheShardCount = 16
	quoteCacheShardCap   = maxQuoteCacheEntries / quoteCacheShardCount
)

type quoteCacheShard struct {
	mu sync.RWMutex
	m  map[string]string
}

type quoteCacheStore struct {
	shards [quoteCacheShardCount]*quoteCacheShard
}

func newQuoteCacheStore() *quoteCacheStore {
	c := &quoteCacheStore{}
	for i := range c.shards {
		c.shards[i] = &quoteCacheShard{m: make(map[string]string, quoteCacheShardCap)}
	}
	return c
}

var quoteCache = newQuoteCacheStore()

// quoteCacheHash 内联 FNV-1a 32 位哈希（与 hash/fnv New32a 一致，零分配）。
func quoteCacheHash(name string) uint32 {
	const (
		offset32 = 2166136261
		prime32  = 16777619
	)
	h := uint32(offset32)
	for i := 0; i < len(name); i++ {
		h ^= uint32(name[i])
		h *= prime32
	}
	return h
}

func (c *quoteCacheStore) shard(name string) *quoteCacheShard {
	return c.shards[quoteCacheHash(name)&(quoteCacheShardCount-1)]
}

func (c *quoteCacheStore) get(name string) (string, bool) {
	sh := c.shard(name)
	sh.mu.RLock()
	v, ok := sh.m[name]
	sh.mu.RUnlock()
	return v, ok
}

func (c *quoteCacheStore) put(name, quoted string) {
	sh := c.shard(name)
	sh.mu.Lock()
	if len(sh.m) >= quoteCacheShardCap {
		sh.m = make(map[string]string, quoteCacheShardCap)
	}
	sh.m[name] = quoted
	sh.mu.Unlock()
}

// Quote 导出标识符引号包裹（白名单校验），供 orm 等上层使用（PostgreSQL 双引号）。
func Quote(name string) (string, error) {
	return quote(name)
}

// QuoteIdent 引号包裹标识符（PostgreSQL 双引号）：支持限定名（alias.column 逐段包裹）；
// 白名单校验拒绝注入；orm/migrate/cache/rbac 复用。
func QuoteIdent(name string) (string, error) {
	return quoteQualified(name)
}

// quote 标识符白名单校验 + 双引号包裹（覆盖 PG 保留字，如 "user"）。
func quote(name string) (string, error) {
	if v, ok := quoteCache.get(name); ok {
		return v, nil
	}
	if !identRe.MatchString(name) {
		return "", errIdentifier(name)
	}
	q := `"` + name + `"`
	quoteCache.put(name, q)
	return q, nil
}

// quoteQualified 限定标识符（alias.column / schema.table.column）：
// 逐段校验并引号包裹，拒绝注入。单段走 quote 缓存快路径（零分配）。
func quoteQualified(name string) (string, error) {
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

// quoteTableQualified 表名限定标识符：单段或 schema.table（最多两段），
// 与列路径（alias.column / schema.table.column，最多三段）区分，避免三段表名放行到执行期。
func quoteTableQualified(name string) (string, error) {
	if !strings.Contains(name, ".") {
		return quote(name)
	}
	parts := strings.Split(name, ".")
	if len(parts) != 2 {
		return "", errIdentifier(name)
	}
	var q [2]string
	for i, p := range parts {
		pq, err := quote(p)
		if err != nil {
			return "", err
		}
		q[i] = pq
	}
	return q[0] + "." + q[1], nil
}

func (b *QueryBuilder) fail(err error) *QueryBuilder {
	if b.err == nil {
		b.err = err
	}
	return b
}

func (b *QueryBuilder) checkIdent(kind, name string) string {
	q, err := quoteQualified(name)
	if err != nil {
		b.fail(err)
		return name
	}
	return q
}

// checkWriteIdent 写路径列名（INSERT 列清单 / UPDATE SET / Upsert 冲突与更新列 /
// 自增列）强制单段标识符（不允许 table.col 限定），构建期即返回 invalid_argument。
func (b *QueryBuilder) checkWriteIdent(kind, name string) string {
	q, err := quote(name)
	if err != nil {
		b.fail(err)
		return name
	}
	return q
}

// checkTableIdent 表名（含 Join 表）最多两段（schema.table），构建期校验。
func (b *QueryBuilder) checkTableIdent(name string) string {
	q, err := quoteTableQualified(name)
	if err != nil {
		b.fail(err)
		return name
	}
	return q
}

// quoteTable 表名引号包裹（支持 schema.table 限定名，最多两段）。
func (b *QueryBuilder) quoteTable() (string, error) {
	return quoteTableQualified(b.table)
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

// ScopeWhere 添加强制作用域条件（AND 组合）。作用域条件在渲染时包裹全部用户条件之后
// 以 AND 连接，因此 WhereOr/WhereOrGroup 无法绕过（多租户行级隔离等安全场景使用，ADR-048）。
func (b *QueryBuilder) ScopeWhere(col string, val any) *QueryBuilder {
	c := b.checkIdent("列", col)
	if b.err != nil {
		return b
	}
	if val == nil {
		b.scopes = append(b.scopes, cond{conn: "AND", kind: condNull, col: c, op: "IS NULL"})
		return b
	}
	b.scopes = append(b.scopes, cond{conn: "AND", kind: condCmp, col: c, op: "=", val: val})
	return b
}

// ScopeWhereCompare 添加强制作用域比较条件（AND 组合，位于全部用户条件括号之外，
// 因此 WhereOr/WhereOrGroup 无法绕过）。op 白名单：=, <>, >, >=, <, <=；val == nil 时
// 仅 = → IS NULL、<> → IS NOT NULL。若代码需要从行级隔离或 keyset 中排除条件，请改用
// 其他查询路径；本方法不接受原生 SQL 片段与任意运算符。
func (b *QueryBuilder) ScopeWhereCompare(col, op string, val any) *QueryBuilder {
	c := b.checkIdent("列", col)
	if b.err != nil {
		return b
	}
	op = strings.TrimSpace(op)
	switch op {
	case "=", "<>", ">", ">=", "<", "<=":
	default:
		return b.fail(errs.NewError("invalid_argument",
			"ScopeWhereCompare 运算符仅支持 =, <>, >, >=, <, <=: "+op))
	}
	if val == nil {
		switch op {
		case "=":
			b.scopes = append(b.scopes, cond{conn: "AND", kind: condNull, col: c, op: "IS NULL"})
		case "<>":
			b.scopes = append(b.scopes, cond{conn: "AND", kind: condNull, col: c, op: "IS NOT NULL"})
		default:
			return b.fail(errs.NewError("invalid_argument",
				"ScopeWhereCompare nil 值仅支持运算符 = 或 <>"))
		}
		return b
	}
	b.scopes = append(b.scopes, cond{conn: "AND", kind: condCmp, col: c, op: op, val: val})
	return b
}

// ScopeWhereRaw 添加受保护的原生片段条件（AND 组合，位于全部用户条件括号之外，
// 因此 WhereOr/WhereOrGroup 无法绕过）。占位符使用 ? 并按参数序号绑定 args
// （与 WhereRaw 相同渲染规则）；仅用于 ScopeWhere/ScopeWhereCompare 无法表达的
// 受保护条件（如复合 keyset 游标）。不接受空片段。
func (b *QueryBuilder) ScopeWhereRaw(raw string, args ...any) *QueryBuilder {
	if strings.TrimSpace(raw) == "" {
		return b.fail(errs.NewError("invalid_argument", "ScopeWhereRaw 条件不能为空"))
	}
	b.scopes = append(b.scopes, cond{conn: "AND", kind: condRaw, raw: raw, vals: args})
	return b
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

// WhereGroup 添加括号分组条件（AND 连接）：fn 在独立子构造器上声明组内条件。
func (b *QueryBuilder) WhereGroup(fn func(*QueryBuilder)) *QueryBuilder {
	return b.addGroupCond("AND", fn)
}

// WhereOrGroup 添加括号分组条件（OR 连接前一条件）。
func (b *QueryBuilder) WhereOrGroup(fn func(*QueryBuilder)) *QueryBuilder {
	return b.addGroupCond("OR", fn)
}

func (b *QueryBuilder) addGroupCond(conn string, fn func(*QueryBuilder)) *QueryBuilder {
	if b.err != nil {
		return b
	}
	if fn == nil {
		return b.fail(errs.NewError("invalid_argument", "WhereGroup 需要非 nil 回调"))
	}
	sub := NewQueryBuilder(b.table)
	fn(sub)
	if sub.err != nil {
		return b.fail(sub.err)
	}
	if len(sub.conds) == 0 {
		return b.fail(errs.NewError("invalid_argument", "WhereGroup/WhereOrGroup 分组不能为空"))
	}
	b.conds = append(b.conds, cond{conn: conn, kind: condGroup, group: append([]cond(nil), sub.conds...)})
	return b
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

var jsonNumericLiteralRe = regexp.MustCompile(`^[+-]?(?:\d+(?:\.\d*)?|\.\d+)(?:[eE][+-]?\d+)?$`)

func isJSONNumericLiteral(s string) bool { return jsonNumericLiteralRe.MatchString(s) }

// jsonPathCond JSONB 路径条件（SEC-001）：path 参数化。
// forceText=true 时始终按文本比较；否则按 val 类型选择数值/布尔/文本比较。
func (b *QueryBuilder) jsonPathCond(conn, col, path, op string, val any, forceText bool) *QueryBuilder {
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
	raw, vals, err := buildJSONPathComparison(c, segs, op, val, forceText)
	if err != nil {
		return b.fail(err)
	}
	b.conds = append(b.conds, cond{conn: conn, kind: condRaw, raw: raw, vals: vals})
	return b
}

func buildJSONPathComparison(c string, segs []string, op string, val any, forceText bool) (string, []any, error) {
	if forceText {
		s, ok := val.(string)
		if !ok {
			return "", nil, errs.NewError("invalid_argument", "WhereJSONTextPath 值必须为 string")
		}
		return "(" + c + ` #>> ?) ` + op + ` ?`, []any{segs, s}, nil
	}
	kind, bound, err := classifyJSONPathValue(val)
	if err != nil {
		return "", nil, err
	}
	switch kind {
	case jsonCompareNumeric:
		return "CASE WHEN jsonb_typeof(" + c + " #> ?) = 'number' THEN (" + c + ` #>> ?)::numeric END ` + op + ` ?::numeric`,
			[]any{segs, segs, bound}, nil
	case jsonCompareBool:
		return "CASE WHEN jsonb_typeof(" + c + " #> ?) = 'boolean' THEN (" + c + ` #>> ?)::boolean END ` + op + ` ?::boolean`,
			[]any{segs, segs, bound}, nil
	default:
		return "(" + c + ` #>> ?) ` + op + ` ?`, []any{segs, bound}, nil
	}
}

type jsonCompareKind int

const (
	jsonCompareText jsonCompareKind = iota
	jsonCompareNumeric
	jsonCompareBool
)

func classifyJSONPathValue(val any) (jsonCompareKind, any, error) {
	switch v := val.(type) {
	case nil:
		return jsonCompareText, nil, errs.NewError("invalid_argument", "WhereJSONPath 值不能为 nil")
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		return jsonCompareNumeric, v, nil
	case float32:
		f := float64(v)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return jsonCompareText, nil, errs.NewError("invalid_argument", "WhereJSONPath 数值不能为 NaN/Inf")
		}
		return jsonCompareNumeric, strconv.FormatFloat(f, 'g', -1, 32), nil
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return jsonCompareText, nil, errs.NewError("invalid_argument", "WhereJSONPath 数值不能为 NaN/Inf")
		}
		return jsonCompareNumeric, strconv.FormatFloat(v, 'g', -1, 64), nil
	case json.Number:
		s := v.String()
		if !isJSONNumericLiteral(s) {
			return jsonCompareText, nil, errs.NewError("invalid_argument", "WhereJSONPath 非法数值: "+s)
		}
		return jsonCompareNumeric, s, nil
	case pgtype.Numeric:
		if !v.Valid {
			return jsonCompareText, nil, errs.NewError("invalid_argument", "WhereJSONPath 数值无效（Valid=false）")
		}
		return jsonCompareNumeric, v, nil
	case bool:
		return jsonCompareBool, v, nil
	case string:
		if isJSONNumericLiteral(v) {
			return jsonCompareNumeric, v, nil
		}
		return jsonCompareText, v, nil
	}
	if s, ok := val.(fmt.Stringer); ok {
		str := s.String()
		if isJSONNumericLiteral(str) {
			return jsonCompareNumeric, str, nil
		}
	}
	return jsonCompareText, nil, errs.NewError("invalid_argument", fmt.Sprintf("WhereJSONPath 不支持的值类型 %T", val))
}

// WhereJSONPath JSONB 路径查询：op 白名单 = != > < >= <=。
// 值类型决定比较语义：数值类型/数字形态字符串按数值比较（仅匹配 JSON number），
// bool 按布尔比较，其他字符串按文本比较；需要强制文本比较请用 WhereJSONTextPath。
func (b *QueryBuilder) WhereJSONPath(col, path, op string, val any) *QueryBuilder {
	return b.jsonPathCond("AND", col, path, op, val, false)
}

// WhereJSONTextPath 与 WhereJSONPath 相同，但始终按文本比较（含数字形态字符串按字典序）。
func (b *QueryBuilder) WhereJSONTextPath(col, path, op, val string) *QueryBuilder {
	return b.jsonPathCond("AND", col, path, op, val, true)
}

// WhereJSONContains JSONB 包含：col @> ?。
func (b *QueryBuilder) WhereJSONContains(col string, val any) *QueryBuilder {
	c := b.checkIdent("列", col)
	if b.err != nil {
		return b
	}
	b.conds = append(b.conds, cond{conn: "AND", kind: condRaw,
		raw: c + ` @> ?`, vals: []any{val}})
	return b
}

// WhereJSONKeyExists JSONB 键存在：生成等价的 jsonb_exists(col, key)。
// v1.7.2（F-04）：不再使用裸 `?` 运算符（会被占位符渲染误判），改用 jsonb_exists
// 函数调用，参数经统一占位符渲染绑定。
func (b *QueryBuilder) WhereJSONKeyExists(col, key string) *QueryBuilder {
	c := b.checkIdent("列", col)
	if b.err != nil {
		return b
	}
	b.conds = append(b.conds, cond{conn: "AND", kind: condRaw,
		raw: "jsonb_exists(" + c + ", ?)", vals: []any{key}})
	return b
}

// ---- 标识 / 排序 / 限制 ----

// Field 选列（ADR-002 正式名；无 Select 方法）。
func (b *QueryBuilder) Field(cols ...string) *QueryBuilder {
	for _, c := range cols {
		b.selects = append(b.selects, selectItem{text: b.checkIdent("列", c)})
	}
	return b
}

// GroupBy 分组列（标识符白名单校验）。
func (b *QueryBuilder) GroupBy(cols ...string) *QueryBuilder {
	for _, c := range cols {
		qc := b.checkIdent("列", c)
		if b.err != nil {
			return b
		}
		b.groups = append(b.groups, qc)
	}
	return b
}

// Having 添加 HAVING 比较条件（AND 连接；val 为 nil 生成 IS NULL）。
// 聚合表达式条件使用 HavingRaw。
func (b *QueryBuilder) Having(col string, val any) *QueryBuilder {
	c := b.checkIdent("列", col)
	if b.err != nil {
		return b
	}
	if val == nil {
		b.havings = append(b.havings, cond{conn: "AND", kind: condNull, col: c, op: "IS NULL"})
		return b
	}
	b.havings = append(b.havings, cond{conn: "AND", kind: condCmp, col: c, op: "=", val: val})
	return b
}

// HavingRaw 添加 HAVING 原生条件片段（支持 ? 占位符，亦允许无占位符静态片段）。
func (b *QueryBuilder) HavingRaw(sql string, args ...any) *QueryBuilder {
	b.havings = append(b.havings, cond{conn: "AND", kind: condRaw, raw: sql, vals: args})
	return b
}

// Distinct 添加 SELECT DISTINCT；传入列名时生成 PostgreSQL DISTINCT ON (...)。
func (b *QueryBuilder) Distinct(cols ...string) *QueryBuilder {
	b.distinct = true
	b.distinctOn = b.distinctOn[:0]
	for _, c := range cols {
		qc := b.checkIdent("列", c)
		if b.err != nil {
			return b
		}
		b.distinctOn = append(b.distinctOn, qc)
	}
	return b
}

// ForUpdate 追加 SELECT ... FOR UPDATE 行锁。
// 必须在事务 Executor（db.Transaction 的 tx.Table / orm.New[T](tx)）上执行；
// 在 db.Table（非事务连接池）上执行时构建/执行期返回 invalid_argument，
// 避免行锁随单条语句隐式事务提交立即释放的静默失效（ADR-094）。
func (b *QueryBuilder) ForUpdate() *QueryBuilder {
	b.lockClause = "FOR UPDATE"
	return b
}

// ForShare 追加 SELECT ... FOR SHARE 行共享锁。
// 必须在事务 Executor（tx.Table / orm.New[T](tx)）上执行；非事务 db.Table
// 执行时返回 invalid_argument（ADR-094）。
func (b *QueryBuilder) ForShare() *QueryBuilder {
	b.lockClause = "FOR SHARE"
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

// Limit n<=0 返回 invalid_argument（ADR-005）；后调用覆盖既有分页/NoLimit 范围状态。
func (b *QueryBuilder) Limit(n int) *QueryBuilder {
	if n <= 0 {
		return b.fail(errs.ErrInvalid.WithMeta("reason", "Limit 参数必须 > 0；无限制读查询用 NoLimit()"))
	}
	b.limit, b.hasLimit = n, true
	b.page, b.perPage = 0, 0
	b.noLimit = false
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

// RequireQueryLimit 显式要求严格范围模式（ADR-058/086，默认行为）：未声明
// Limit/Page/NoLimit 的顶层读查询在构建期返回 invalid_argument；可直接覆盖
// WithoutRequireQueryLimit 的兼容状态。
func (b *QueryBuilder) RequireQueryLimit() *QueryBuilder {
	b.allowMissingRange = false
	return b
}

// WithoutRequireQueryLimit 兼容逃生口（ADR-086）：仅对当前顶层读查询恢复 1.x
// 行为——未声明 Limit/Page/NoLimit 时渲染 LIMIT 0 返回安全空集，不生成无 LIMIT
// 查询；明确不限行数请使用 NoLimit()。嵌入子查询/CTE/UNION 分支不放宽。
//
// Deprecated: 名称易被误读为“取消行数限制”，实际只恢复 LIMIT 0 空集；显式不限行请使用 NoLimit()，常规查询请使用 Limit/Page（严格范围默认已启用）。
func (b *QueryBuilder) WithoutRequireQueryLimit() *QueryBuilder {
	b.allowMissingRange = true
	return b
}

// Page 分页，page/perPage 必须 >= 1；后调用覆盖既有 Limit/NoLimit 范围状态。
func (b *QueryBuilder) Page(page, perPage int) *QueryBuilder {
	if page < 1 || perPage < 1 {
		return b.fail(errs.ErrInvalid.WithMeta("reason", "Page 参数必须 >= 1"))
	}
	if (page - 1) > math.MaxInt/perPage {
		return b.fail(errs.ErrInvalid.WithMeta("reason", "Page 偏移量过大导致整数溢出"))
	}
	b.page, b.perPage = page, perPage
	b.hasLimit = true
	b.limit = 0
	b.noLimit = false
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
// 执行形态由 SQL() 在构建期直接渲染 PostgreSQL $n，不做执行期全串替换
// （v1.7.2 F-04）。
func (b *QueryBuilder) Build() (string, []any, error) {
	return b.buildSelect(true)
}

// SQL 返回可直接执行的 PostgreSQL SQL（$n 占位符）与参数。
func (b *QueryBuilder) SQL() (string, []any, error) {
	return b.buildSelect(false)
}

// phState 占位符渲染状态：generic=true 输出 ?（Build 离线形态）；
// 否则输出 PostgreSQL $n，序号全局连续。
type phState struct {
	generic bool
	n       int
}

func (p *phState) next() string {
	p.n++
	if p.generic {
		return "?"
	}
	return "$" + strconv.Itoa(p.n)
}

func (b *QueryBuilder) newPH(generic bool) *phState {
	return &phState{generic: generic}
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

// DropNullCond 移除「col IS NULL」形态的受保护软删除条件（orm Unscoped/OnlyTrashed 用）。
// 先查 scopes（软删除默认位于受保护层），未命中再查普通 conds；只删除匹配列的第一个
// IS NULL 条件，不影响租户等其它 scope。
func (b *QueryBuilder) DropNullCond(col string) {
	q, err := quoteQualified(col)
	if err != nil {
		return
	}
	for i, c := range b.scopes {
		if c.kind == condNull && c.col == q && c.op == "IS NULL" {
			b.scopes = append(b.scopes[:i], b.scopes[i+1:]...)
			return
		}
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
	slices.Sort(keys)
	return keys
}

// validateLockExecution 拒绝在非事务连接池（db != nil）上执行带行锁的查询：
// PostgreSQL 单条语句结束即隐式提交并释放行锁，误用不会报错但锁保护失效（ADR-094）。
// Tx 构造的 builder 与纯构建模式（NewQueryBuilder）db 均为 nil，不受影响。
func (b *QueryBuilder) validateLockExecution() error {
	if b.lockClause == "" || b.db == nil {
		return nil
	}
	return errs.NewError("invalid_argument",
		"database: ForUpdate/ForShare 行锁必须在事务内执行，请使用 Transaction 闭包参数 tx.Table(...)（非事务 db.Table 上的锁会立即释放）")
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
	return execWithObservation(ctx, b.q, b.queryTimeout, b.table, sql, args,
		b.metrics, b.logger, b.slowThreshold)
}

func (b *QueryBuilder) rows(ctx context.Context, sql string, args []any) (Rows, error) {
	b.guardCheck(ctx)
	if b.err != nil {
		return nil, b.err
	}
	if b.q == nil {
		return nil, errNoExecutor()
	}
	return queryRowsWithObservation(ctx, b.q, b.queryTimeout, b.table, sql, args,
		b.metrics, b.logger, b.slowThreshold)
}

// observeDB 统一 DB 观测：指标上报 + 慢查询结构化 Warn 日志（v1.7.5：ORM 与 QueryBuilder 共用）。
func observeDB(metrics MetricsHook, logger *slog.Logger, threshold time.Duration, table, sqlStr string, d time.Duration) {
	if threshold <= 0 {
		threshold = 200 * time.Millisecond
	}
	var op string
	opComputed := false
	sqlOperation := func() string {
		if !opComputed {
			op = sqlOp(sqlStr)
			opComputed = true
		}
		return op
	}
	if metrics != nil {
		if m, ok := metrics.(interface {
			ObserveDBQueryWithSlowThreshold(string, string, time.Duration, time.Duration)
		}); ok {
			m.ObserveDBQueryWithSlowThreshold(table, sqlOperation(), d, threshold)
		} else {
			metrics.ObserveDBQuery(table, sqlOperation(), d)
		}
	}
	if logger != nil && d >= threshold {
		q := sqlStr
		if len(q) > 512 {
			q = q[:512] + "..."
		}
		logger.Warn("slow query", "table", table, "op", sqlOperation(),
			"duration_ms", d.Milliseconds(), "sql", q)
	}
}

func sqlOp(sql string) string {
	s := strings.TrimSpace(sql)
	if s == "" {
		return "other"
	}
	if hasSQLPrefixKeyword(s, "WITH") {
		main, cteWrite := scanWithOps(s)
		if main != "" {
			if main == "select" && cteWrite != "" {
				return cteWrite
			}
			return main
		}
		if cteWrite != "" {
			return cteWrite
		}
		return "select"
	}
	upper := strings.ToUpper(s)
	switch {
	case strings.HasPrefix(upper, "SELECT"), strings.HasPrefix(s, "("):
		return "select"
	case strings.HasPrefix(upper, "INSERT"):
		return "insert"
	case strings.HasPrefix(upper, "UPDATE"):
		return "update"
	case strings.HasPrefix(upper, "DELETE"):
		return "delete"
	default:
		return "other"
	}
}

func hasSQLPrefixKeyword(s, kw string) bool {
	if len(s) < len(kw) || !strings.EqualFold(s[:len(kw)], kw) {
		return false
	}
	if len(s) == len(kw) {
		return true
	}
	c := s[len(kw)]
	return (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '_'
}

// scanWithOps 扫描 WITH 语句：返回顶层主语句动词与 CTE 体内首个写动词
// （insert/update/delete；SELECT 不记为写）。跳过字符串、引号标识符与注释。
func scanWithOps(s string) (mainVerb, cteWrite string) {
	depth := 0
	i := 0
	n := len(s)
	for i < n {
		c := s[i]
		switch {
		case c == '\'' || c == '"' || c == '`':
			q := c
			i++
			for i < n {
				if s[i] == q {
					if i+1 < n && s[i+1] == q {
						i += 2
						continue
					}
					i++
					break
				}
				i++
			}
		case c == '-' && i+1 < n && s[i+1] == '-':
			for i < n && s[i] != '\n' {
				i++
			}
		case c == '/' && i+1 < n && s[i+1] == '*':
			i += 2
			for i+1 < n && (s[i] != '*' || s[i+1] != '/') {
				i++
			}
			if i+1 < n {
				i += 2
			} else {
				i = n
			}
		case c == '(':
			depth++
			i++
		case c == ')':
			if depth > 0 {
				depth--
			}
			i++
		case (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_':
			j := i + 1
			for j < n && ((s[j] >= 'a' && s[j] <= 'z') || (s[j] >= 'A' && s[j] <= 'Z') || (s[j] >= '0' && s[j] <= '9') || s[j] == '_') {
				j++
			}
			tok := strings.ToLower(s[i:j])
			isDML := tok == "insert" || tok == "update" || tok == "delete"
			if depth == 0 {
				if isDML || tok == "select" {
					if mainVerb == "" {
						mainVerb = tok
					}
				}
			} else if depth == 1 && isDML && cteWrite == "" {
				cteWrite = tok
			}
			i = j
		default:
			i++
		}
	}
	return mainVerb, cteWrite
}

// Get 取多行（TP select() 心智的对应物，ADR-002）。
func (b *QueryBuilder) Get(ctx context.Context) ([]map[string]any, error) {
	b.guardCheck(ctx)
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
	b.guardCheck(ctx)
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
// 普通查询保留调用方 OrderBy；仅 DISTINCT/DISTINCT ON 时清空排序，避免 PG 要求
// 排序列出现在选择列表（Value 将选列替换为单列）。
func (b *QueryBuilder) Value(ctx context.Context, col string) (any, error) {
	b.guardCheck(ctx)
	sel := b.clone()
	sel.selects = []selectItem{{text: sel.checkIdent("列", col)}}
	if sel.distinct {
		sel.orders = nil
	}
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
	// 走 Values()：与 Get 契约一致。
	vals, err := rows.Values()
	if err != nil {
		return nil, wrapDB(err)
	}
	if len(vals) == 0 {
		return nil, errs.ErrNotFound
	}
	return vals[0], nil
}

// limitOne 生成单行查询：克隆后显式设置 Limit(1)，由 renderSelect 统一按
// “LIMIT/OFFSET → 锁定子句”顺序渲染（修复 FOR UPDATE/FOR SHARE 被拼接在 LIMIT 之后）。
func (b *QueryBuilder) limitOne() (string, []any, error) {
	clone := b.clone()
	clone.noLimit = false
	clone.page = 0
	clone.perPage = 0
	clone.hasLimit = true
	clone.limit = 1
	return clone.buildSelect(false)
}

// Count 聚合计数；空集返回 0（文档 04 §4.1）。
// 含 DISTINCT/GROUP BY/HAVING 时用外层 count(*) 包裹原查询，使计数与结果集行数一致；
// 普通查询保持 SELECT count(*) FROM ... 的既有 SQL 形态。
func (b *QueryBuilder) Count(ctx context.Context) (int64, error) {
	b.guardCheck(ctx)
	if b.err != nil {
		return 0, b.err
	}
	if err := b.validateLockExecution(); err != nil {
		return 0, err
	}
	if err := b.rejectAdvancedAggregate("Count"); err != nil {
		return 0, err
	}
	var sqlStr string
	var args []any
	if b.distinct || len(b.groups) > 0 || len(b.havings) > 0 {
		inner := b.clone()
		inner.orders = nil
		inner.page = 0
		inner.perPage = 0
		inner.hasLimit = false
		inner.limit = 0
		inner.noLimit = true  // 子查询不注入默认 LIMIT 0
		inner.lockClause = "" // 行锁不可用于计数子查询
		if len(b.groups) > 0 {
			// 分组 Count 只统计组数：投影固定为分组键，避免空投影生成 SELECT *
			inner.selects = make([]selectItem, 0, len(b.groups))
			for _, g := range b.groups {
				inner.selects = append(inner.selects, selectItem{text: g})
			}
		}
		var err error
		sqlStr, args, err = inner.buildSelect(false)
		if err != nil {
			return 0, err
		}
		sqlStr = `SELECT count(*) FROM (` + sqlStr + `) AS "_risego_count"`
	} else {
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
		sqlStr = "SELECT count(*) FROM " + from
		args = []any{}
		if w, wargs, ok := b.buildWhere(); ok {
			sqlStr += w
			args = append(args, wargs...)
		}
		if b.err != nil {
			return 0, b.err
		}
	}
	rows, err := b.rows(ctx, sqlStr, args)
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
	b.guardCheck(ctx)
	if b.err != nil {
		return 0, b.err
	}
	if err := b.rejectCTE("Insert"); err != nil {
		return 0, err
	}
	if err := b.rejectScopes("Insert"); err != nil {
		return 0, err
	}
	if len(data) == 0 {
		return 0, errs.NewError("invalid_argument", "Insert 数据不能为空")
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
		cols = append(cols, b.checkWriteIdent("列", k))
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
	b.guardCheck(ctx)
	if b.err != nil {
		return 0, b.err
	}
	if err := b.rejectCTE("InsertGetID"); err != nil {
		return 0, err
	}
	if err := b.rejectScopes("InsertGetID"); err != nil {
		return 0, err
	}
	if len(data) == 0 {
		return 0, errs.NewError("invalid_argument", "InsertGetID 数据不能为空")
	}
	// P2-06：与 Row/Exec 路径一致走 TxGuard 与观测。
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
		cols = append(cols, b.checkWriteIdent("列", k))
		ph = append(ph, phs.next())
		args = append(args, data[k])
	}
	if b.err != nil {
		return 0, b.err
	}
	// PG 走 RETURNING（连接池下 lastval 不可靠）；经 b.rows 统一 guard + 观测（P2-06）。
	rows, err := b.rows(ctx, "INSERT INTO "+tbl+" ("+strings.Join(cols, ", ")+") VALUES ("+strings.Join(ph, ", ")+") RETURNING id", args)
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

// Update 空条件 MUST panic，逃生口 AllowFullTable()（文档 04 §4.2）。
func (b *QueryBuilder) Update(ctx context.Context, data map[string]any) (int64, error) {
	b.guardCheck(ctx)
	if b.err != nil {
		return 0, b.err
	}
	if err := b.rejectCTE("Update"); err != nil {
		return 0, err
	}
	if err := b.rejectWriteModifiers("Update"); err != nil {
		return 0, err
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
		sets = append(sets, b.checkWriteIdent("列", k)+" = "+phs.next())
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
	b.guardCheck(ctx)
	if b.err != nil {
		return 0, b.err
	}
	if err := b.rejectCTE("Delete"); err != nil {
		return 0, err
	}
	if err := b.rejectWriteModifiers("Delete"); err != nil {
		return 0, err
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
	if len(b.conds) == 0 && len(b.scopes) == 0 && !b.fullOK {
		// 冻结契约（文档 04 §4.2）：空条件写操作 MUST panic，防全表误操作
		panic(errs.NewError("internal_error",
			"Update/Delete 无 WHERE 条件：为防全表误操作已拦截；确需全表请显式 AllowFullTable()"))
	}
}

// rejectWriteModifiers 拒绝写路径上会被 SQL 忽略的读语义修饰，避免静默放大写范围。
func (b *QueryBuilder) rejectWriteModifiers(op string) error {
	var mods []string
	if b.hasLimit || b.limit > 0 || b.page > 0 {
		mods = append(mods, "Limit/Page")
	}
	if b.noLimit {
		mods = append(mods, "NoLimit")
	}
	if len(b.orders) > 0 {
		mods = append(mods, "OrderBy")
	}
	if len(b.joins) > 0 {
		mods = append(mods, "Join")
	}
	if len(b.groups) > 0 {
		mods = append(mods, "GroupBy")
	}
	if len(b.havings) > 0 {
		mods = append(mods, "Having")
	}
	if b.distinct || len(b.distinctOn) > 0 {
		mods = append(mods, "Distinct")
	}
	if len(b.selects) > 0 {
		mods = append(mods, "Field")
	}
	if b.lockClause != "" {
		mods = append(mods, "行锁")
	}
	if len(mods) == 0 {
		return nil
	}
	return errs.NewError("invalid_argument",
		"database: "+op+" 不支持 "+strings.Join(mods, "、")+"（写操作不会应用这些读语义修饰）；请先用子查询/CTE 选出主键再写（例如 WHERE pk IN (...)）")
}

// rejectScopes 拒绝无 WHERE 子句的写路径携带 ScopeWhere，避免作用域条件被静默忽略
// （N-02/ADR-055）：作用域列须显式写入数据/冲突列，或改用带 WHERE 的更新/删除路径。
func (b *QueryBuilder) rejectScopes(op string) error {
	if len(b.scopes) > 0 {
		return errs.NewError("invalid_argument",
			"database: "+op+" 不支持 ScopeWhere（该语句无 WHERE 子句；作用域列须写入数据/冲突列，或改用带 WHERE 的更新/删除路径）")
	}
	return nil
}

func (b *QueryBuilder) clone() *QueryBuilder {
	nb := *b
	nb.selects = append([]selectItem(nil), b.selects...)
	nb.ctes = make([]cteDef, len(b.ctes))
	for i, c := range b.ctes {
		nb.ctes[i] = cteDef{name: c.name, quoted: c.quoted, query: c.query.clone()}
	}
	nb.conds = make([]cond, len(b.conds))
	for i, c := range b.conds {
		nb.conds[i] = cloneCond(c)
	}
	nb.scopes = make([]cond, len(b.scopes))
	for i, c := range b.scopes {
		nb.scopes[i] = cloneCond(c)
	}
	nb.orders = append([]string(nil), b.orders...)
	nb.groups = append([]string(nil), b.groups...)
	nb.distinctOn = append([]string(nil), b.distinctOn...)
	nb.havings = make([]cond, len(b.havings))
	for i, c := range b.havings {
		nb.havings[i] = cloneCond(c)
	}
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

func wrapDB(err error) error { return wrapDBMessage(err, "数据库操作失败") }

// wrapDBMessage 标准化数据库错误：上下文取消/超时优先于泛化包装，
// 避免 RequestTimeout / WithQueryTimeout 被错误映射为 500 internal_error。
func wrapDBMessage(err error, message string) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return errs.ErrTimeout.WithCause(err)
	}
	if errors.Is(err, context.Canceled) {
		// 保留 errors.Is(context.Canceled) 语义，同时满足错误一律 *errs.Error。
		return errs.NewError("client_closed", "请求已取消", errs.WithStatus(499), errs.WithCause(err))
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
			return errs.ErrUniqueViolation.WithCause(err)
		case "40001", "40P01":
			return errs.ErrDeadlock.WithCause(err)
		case "57014":
			return errs.ErrTimeout.WithCause(err)
		case "42P10":
			return errs.NewError("conflict",
				"database: ON CONFLICT 冲突目标与唯一索引/约束不匹配（部分唯一索引需匹配 WHERE 谓词；可使用 UpsertWithOptions + WithConflictWhere）",
				errs.WithCause(err)).WithMeta("sqlstate", "42P10")
		}
	}
	return errs.Wrap(err, "internal_error", message)
}

func cloneCond(c cond) cond {
	if c.vals != nil {
		c.vals = append([]any(nil), c.vals...)
	}
	if c.sub != nil {
		c.sub = c.sub.clone()
	}
	if c.group != nil {
		g := make([]cond, len(c.group))
		for i := range c.group {
			g[i] = cloneCond(c.group[i])
		}
		c.group = g
	}
	return c
}
