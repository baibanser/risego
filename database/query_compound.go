package database

import (
	"context"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/baibanser/risego/v2/errs"
)

// CompoundQuery UNION / UNION ALL 复合查询（R-13/ADR-045）。
// 分支在 Union/UnionAll 时冻结；顶层仅支持 OrderBy/Limit/Page/NoLimit 与构建/执行。
type CompoundQuery struct {
	branches []*QueryBuilder
	ops      []string // ops[0]=""；其余为 UNION / UNION ALL
	orders   []string
	limit    int
	hasLimit bool
	page     int
	perPage  int
	noLimit  bool
	err      error

	q                 querier
	db                *DB
	metrics           MetricsHook
	logger            *slog.Logger
	slowThreshold     time.Duration
	queryTimeout      time.Duration
	allowMissingRange bool // 顶层兼容逃生口，继承首分支（ADR-086；零值严格）
	table             string
}

func newCompound(left, right *QueryBuilder, op string) *CompoundQuery {
	c := &CompoundQuery{}
	if left == nil || right == nil {
		c.err = errs.NewError("invalid_argument", "database: Union 需要两个非 nil QueryBuilder")
		return c
	}
	if err := validateEmbeddedQuery("Union", left); err != nil {
		c.err = err
		return c
	}
	if err := validateEmbeddedQuery("Union", right); err != nil {
		c.err = err
		return c
	}
	c.branches = []*QueryBuilder{left.clone(), right.clone()}
	c.ops = []string{"", op}
	c.q, c.db, c.metrics, c.logger = left.q, left.db, left.metrics, left.logger
	c.slowThreshold, c.queryTimeout, c.table = left.slowThreshold, left.queryTimeout, left.table
	c.allowMissingRange = left.allowMissingRange
	return c
}

// Union 返回 left UNION right 的复合查询（两个输入分支均冻结，不随后续修改变化）。
func (b *QueryBuilder) Union(other *QueryBuilder) *CompoundQuery {
	return newCompound(b, other, "UNION")
}

// UnionAll 返回 left UNION ALL right 的复合查询。
func (b *QueryBuilder) UnionAll(other *QueryBuilder) *CompoundQuery {
	return newCompound(b, other, "UNION ALL")
}

// Union 追加 UNION 分支。
func (c *CompoundQuery) Union(other *QueryBuilder) *CompoundQuery { return c.addBranch("UNION", other) }

// UnionAll 追加 UNION ALL 分支。
func (c *CompoundQuery) UnionAll(other *QueryBuilder) *CompoundQuery {
	return c.addBranch("UNION ALL", other)
}

func (c *CompoundQuery) addBranch(op string, other *QueryBuilder) *CompoundQuery {
	if c == nil {
		return &CompoundQuery{err: errs.NewError("invalid_argument", "database: Union 接收者为 nil")}
	}
	if c.err != nil {
		return c
	}
	if err := validateEmbeddedQuery("Union", other); err != nil {
		c.err = err
		return c
	}
	c.branches = append(c.branches, other.clone())
	c.ops = append(c.ops, op)
	return c
}

// OrderBy 设置复合结果顶层排序（列/方向白名单校验）。
func (c *CompoundQuery) OrderBy(col string, dir Direction) *CompoundQuery {
	if c == nil {
		return &CompoundQuery{err: errs.NewError("invalid_argument", "database: Union 接收者为 nil")}
	}
	if c.err != nil {
		return c
	}
	if dir != Asc && dir != Desc {
		c.err = errs.NewError("invalid_argument", "database: Union OrderBy 方向仅允许 Asc/Desc")
		return c
	}
	q, err := quoteQualified(col)
	if err != nil {
		c.err = err
		return c
	}
	c.orders = append(c.orders, q+" "+string(dir))
	return c
}

// Limit 设置复合结果顶层 LIMIT；n<=0 返回 invalid_argument。
func (c *CompoundQuery) Limit(n int) *CompoundQuery {
	if c == nil {
		return &CompoundQuery{err: errs.NewError("invalid_argument", "database: Union 接收者为 nil")}
	}
	if c.err != nil {
		return c
	}
	if n <= 0 {
		c.err = errs.NewError("invalid_argument", "database: Union Limit 参数必须 > 0；无限制读查询用 NoLimit()")
		return c
	}
	c.limit, c.hasLimit = n, true
	c.page, c.perPage = 0, 0
	c.noLimit = false
	return c
}

// Page 设置复合结果顶层分页；page/perPage 必须 >= 1。
func (c *CompoundQuery) Page(page, perPage int) *CompoundQuery {
	if c == nil {
		return &CompoundQuery{err: errs.NewError("invalid_argument", "database: Union 接收者为 nil")}
	}
	if c.err != nil {
		return c
	}
	if page < 1 || perPage < 1 {
		c.err = errs.NewError("invalid_argument", "database: Union Page 参数必须 >= 1")
		return c
	}
	c.page, c.perPage = page, perPage
	c.hasLimit = true
	c.limit = 0
	c.noLimit = false
	return c
}

// NoLimit 显式声明复合结果不限行数。
func (c *CompoundQuery) NoLimit() *CompoundQuery {
	if c == nil {
		return &CompoundQuery{err: errs.NewError("invalid_argument", "database: Union 接收者为 nil")}
	}
	if c.err != nil {
		return c
	}
	c.noLimit = true
	c.page, c.perPage, c.hasLimit, c.limit = 0, 0, false, 0
	return c
}

// Build 生成通用 ? 占位符 SQL 与参数（分支/复合共用连续编号）。
func (c *CompoundQuery) Build() (string, []any, error) { return c.buildSelect(true) }

// SQL 生成可执行 PostgreSQL SQL（$n 占位符）与参数。
func (c *CompoundQuery) SQL() (string, []any, error) { return c.buildSelect(false) }

func (c *CompoundQuery) buildSelect(generic bool) (string, []any, error) {
	if c == nil {
		return "", nil, errs.NewError("invalid_argument", "database: CompoundQuery 为 nil")
	}
	if c.err != nil {
		return "", nil, c.err
	}
	if len(c.branches) < 2 {
		return "", nil, errs.NewError("invalid_argument", "database: CompoundQuery 至少需要两个分支")
	}
	r := newRenderCtx(generic)
	for i, br := range c.branches {
		if i > 0 {
			r.sb.WriteString(" ")
			r.sb.WriteString(c.ops[i])
			r.sb.WriteString(" ")
		}
		r.sb.WriteString("(")
		if err := br.renderSelect(r, true); err != nil {
			return "", nil, err
		}
		r.sb.WriteString(")")
	}
	if len(c.orders) > 0 {
		r.sb.WriteString(" ORDER BY ")
		r.sb.WriteString(strings.Join(c.orders, ", "))
	}
	switch {
	case c.page > 0:
		r.sb.WriteString(" LIMIT " + strconv.Itoa(c.perPage) + " OFFSET " + strconv.Itoa((c.page-1)*c.perPage))
	case c.hasLimit && c.limit > 0:
		r.sb.WriteString(" LIMIT " + strconv.Itoa(c.limit))
	case c.noLimit:
	default:
		if !c.allowMissingRange {
			return "", nil, queryLimitRequiredErr()
		}
		r.sb.WriteString(" LIMIT 0")
	}
	return r.sb.String(), r.args, nil
}

func (c *CompoundQuery) guardCheck(ctx context.Context) {
	if c.db != nil && c.db.guard && ctx.Value(txKey{}) != nil {
		panic(errs.NewError("internal_error",
			"事务内误用 db：请使用 Transaction 闭包参数 tx 操作（文档 04 §7.2，WithTxGuard）"))
	}
}

// Query 执行复合查询并返回行集（上下文/观测复用首个分支的 querier 配置）。
func (c *CompoundQuery) Query(ctx context.Context) (Rows, error) {
	if c == nil {
		return nil, errs.NewError("invalid_argument", "database: CompoundQuery 为 nil")
	}
	if c.err != nil {
		return nil, c.err
	}
	c.guardCheck(ctx)
	if c.q == nil {
		return nil, errNoExecutor()
	}
	sql, args, err := c.SQL()
	if err != nil {
		return nil, err
	}
	ctx, span := startDBSpan(ctx, "query", c.table, sql)
	start := time.Now()
	rows, err := queryWithTimeout(ctx, c.queryTimeout, c.q, sql, args...)
	observeDB(c.metrics, c.logger, c.slowThreshold, c.table, sql, time.Since(start))
	endDBSpan(span, err)
	return rows, err
}

// Get 执行复合查询并收集为 []map[string]any。
func (c *CompoundQuery) Get(ctx context.Context) ([]map[string]any, error) {
	rows, err := c.Query(ctx)
	if err != nil {
		return nil, wrapDB(err)
	}
	defer rows.Close()
	out, err := collectRows(rows)
	if err != nil {
		return nil, wrapDB(err)
	}
	return out, nil
}
