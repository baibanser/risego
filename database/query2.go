package database

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/baibanser/risego/v2/errs"
	"github.com/jackc/pgx/v5/pgconn"
)

// ---- 连接（文档 04 §4.1「连接」组） ----

// JoinOn 描述一个 ON 条件：三段均为标识符，op 走白名单。
type JoinOn struct {
	Left  string
	Op    string
	Right string
}

// On 构造 ON 条件。
func On(left, op, right string) JoinOn { return JoinOn{Left: left, Op: op, Right: right} }

var joinOps = map[string]bool{"=": true, "!=": true, "<>": true, ">": true, ">=": true, "<": true, "<=": true}

func (b *QueryBuilder) join(kind, table string, ons []JoinOn) *QueryBuilder {
	t := b.checkTableIdent(table)
	if b.err != nil {
		return b
	}
	if len(ons) == 0 {
		return b.fail(errs.NewError("invalid_argument", kind+" 必须提供至少一个 ON 条件"))
	}
	parts := make([]string, 0, len(ons))
	for _, on := range ons {
		if !joinOps[on.Op] {
			return b.fail(errs.NewError("invalid_argument", "Join ON 运算符不在白名单: "+on.Op))
		}
		l := b.checkIdent("列", on.Left)
		r := b.checkIdent("列", on.Right)
		if b.err != nil {
			return b
		}
		parts = append(parts, l+" "+on.Op+" "+r)
	}
	b.joins = append(b.joins, kind+" "+t+" ON "+strings.Join(parts, " AND "))
	return b
}

// Join INNER JOIN。
func (b *QueryBuilder) Join(table string, ons ...JoinOn) *QueryBuilder {
	return b.join("JOIN", table, ons)
}

// LeftJoin LEFT JOIN。
func (b *QueryBuilder) LeftJoin(table string, ons ...JoinOn) *QueryBuilder {
	return b.join("LEFT JOIN", table, ons)
}

// RightJoin RIGHT JOIN。
func (b *QueryBuilder) RightJoin(table string, ons ...JoinOn) *QueryBuilder {
	return b.join("RIGHT JOIN", table, ons)
}

// Alias 主表别名（FROM "user" AS "u"）。
func (b *QueryBuilder) Alias(name string) *QueryBuilder {
	if _, err := quote(name); err != nil {
		return b.fail(err)
	}
	b.alias = name
	return b
}

// ---- 聚合（文档 04 §4.1：返回 (T, error)，空集返回零值） ----

type aggOp string

const (
	aggSum aggOp = "SUM"
	aggAvg aggOp = "AVG"
	aggMax aggOp = "MAX"
	aggMin aggOp = "MIN"
)

func (o aggOp) String() string { return string(o) }

// rejectAggregateModifiers 拒绝会被单值聚合静默忽略的读语义修饰。
func rejectAggregateModifiers(b *QueryBuilder) error {
	var mods []string
	if len(b.groups) > 0 {
		mods = append(mods, "GroupBy")
	}
	if len(b.havings) > 0 {
		mods = append(mods, "Having")
	}
	if b.distinct || len(b.distinctOn) > 0 {
		mods = append(mods, "Distinct")
	}
	if b.hasLimit || b.limit > 0 || b.page > 0 {
		mods = append(mods, "Limit/Page")
	}
	if len(b.orders) > 0 {
		mods = append(mods, "OrderBy")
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
		"database: 单值聚合不支持 "+strings.Join(mods, "、")+"（会对全部匹配行聚合并忽略这些修饰）；请改用原始查询/WITH 或分组查询")
}

// aggregate 通用聚合：SELECT op("col") FROM ... WHERE ...；NULL → 零值（空集返回 0 语义）。
func aggregate[T any](ctx context.Context, b *QueryBuilder, op aggOp, col string) (T, error) {
	var zero T
	if b.err != nil {
		return zero, b.err
	}
	if err := b.rejectAdvancedAggregate("聚合"); err != nil {
		return zero, err
	}
	if err := rejectAggregateModifiers(b); err != nil {
		return zero, err
	}
	c := b.checkIdent("列", col)
	tbl, err := b.quoteTable()
	if err != nil {
		return zero, err
	}
	from := tbl
	if b.alias != "" {
		aq, err := quote(b.alias)
		if err != nil {
			return zero, err
		}
		from += " AS " + aq
	}
	for _, j := range b.joins {
		from += " " + j
	}
	sql := `SELECT ` + op.String() + `(` + c + `) FROM ` + from
	args := []any{}
	if w, wargs, ok := b.buildWhere(); ok {
		sql += w
		args = append(args, wargs...)
	}
	rows, err := b.rows(ctx, sql, args)
	if err != nil {
		return zero, wrapDB(err)
	}
	defer rows.Close()
	if !rows.Next() {
		return zero, wrapDB(rows.Err())
	}
	var p *T
	if err := rows.Scan(&p); err != nil {
		return zero, wrapDB(err)
	}
	if p == nil {
		return zero, nil // 空集：SUM/AVG/MAX/MIN 返回零值而非错误
	}
	return *p, nil
}

// Sum 聚合求和；金额列 MUST 扫描为 pgtype.Numeric/decimal（D18 禁 float 金额）。
func Sum[T any](ctx context.Context, b *QueryBuilder, col string) (T, error) {
	return aggregate[T](ctx, b, aggSum, col)
}

// Avg 聚合平均（建议 T=float64）。
func Avg[T any](ctx context.Context, b *QueryBuilder, col string) (T, error) {
	return aggregate[T](ctx, b, aggAvg, col)
}

// Max 聚合最大值。
func Max[T any](ctx context.Context, b *QueryBuilder, col string) (T, error) {
	return aggregate[T](ctx, b, aggMax, col)
}

// Min 聚合最小值。
func Min[T any](ctx context.Context, b *QueryBuilder, col string) (T, error) {
	return aggregate[T](ctx, b, aggMin, col)
}

// ---- 写操作补全（文档 04 §4.1「写」组） ----

// InsertAll 批量插入：以首行列为列序，行键不一致报错；
// 超过 500 行自动分块（PG 65535 参数上限防护）。
// 注意：非事务 Executor 下分块之间不保证原子性（后块失败时前块已提交）；
// 需要原子批量写入请显式使用 db.Transaction(..., func(ctx, tx) ...)。
func (b *QueryBuilder) InsertAll(ctx context.Context, rows []map[string]any) (int64, error) {
	b.guardCheck(ctx)
	if b.err != nil {
		return 0, b.err
	}
	if err := b.rejectCTE("InsertAll"); err != nil {
		return 0, err
	}
	if err := b.rejectScopes("InsertAll"); err != nil {
		return 0, err
	}
	if len(rows) == 0 {
		return 0, errs.NewError("invalid_argument", "InsertAll 需要至少一行")
	}
	tbl, err := b.quoteTable()
	if err != nil {
		return 0, err
	}
	// P2-04：先校验首行列非空，再校验所有行键集合一致（避免 maxParams/0 panic
	// 与写到中途才发现键不一致导致部分批次已落库）。
	if len(rows[0]) == 0 {
		return 0, errs.NewError("invalid_argument", "InsertAll 首行不能为空且必须包含列")
	}
	cols := make([]string, 0, len(rows[0]))
	for k := range rows[0] {
		cols = append(cols, k)
	}
	slices.Sort(cols)
	qcols := make([]string, len(cols))
	for i, c := range cols {
		qcols[i] = b.checkWriteIdent("列", c)
	}
	if b.err != nil {
		return 0, b.err
	}
	for i, row := range rows {
		if len(row) != len(cols) {
			return 0, errs.NewError("invalid_argument",
				fmt.Sprintf("InsertAll 第 %d 行列数与首行不一致（期望 %d，实际 %d）", i+1, len(cols), len(row)))
		}
		for _, c := range cols {
			if _, ok := row[c]; !ok {
				return 0, errs.NewError("invalid_argument",
					fmt.Sprintf("InsertAll 第 %d 行缺少列 %q", i+1, c))
			}
		}
	}
	const maxParams = 65535
	if len(cols) > maxParams {
		return 0, errs.NewError("invalid_argument",
			fmt.Sprintf("InsertAll 列数(%d)超过方言参数上限(%d)", len(cols), maxParams))
	}
	chunk := maxParams / len(cols)
	if chunk > 500 {
		chunk = 500
	}
	var affected int64
	for start := 0; start < len(rows); start += chunk {
		end := min(start+chunk, len(rows))
		batch := rows[start:end]
		ph := make([]string, 0, len(batch))
		args := make([]any, 0, len(batch)*len(cols))
		phs := b.newPH(false)
		for _, row := range batch {
			if len(row) != len(cols) {
				return 0, errs.NewError("invalid_argument", "InsertAll 行键不一致")
			}
			phRow := make([]string, 0, len(cols))
			for _, c := range cols {
				v, ok := row[c]
				if !ok {
					return 0, errs.NewError("invalid_argument", "InsertAll 行键不一致: 缺少 "+c)
				}
				phRow = append(phRow, phs.next())
				args = append(args, v)
			}
			ph = append(ph, "("+strings.Join(phRow, ", ")+")")
		}
		sql := "INSERT INTO " + tbl + " (" + strings.Join(qcols, ", ") + ") VALUES " + strings.Join(ph, ", ")
		tag, err := b.exec(ctx, sql, args...)
		if err != nil {
			return affected, wrapDB(err)
		}
		affected += tag.RowsAffected()
	}
	return affected, nil
}

// UpsertOption Upsert 选项（ADR-100）。
type UpsertOption func(*upsertOptions)

type upsertOptions struct {
	conflictWhere     string
	conflictWhereArgs []any
	conflictWhereSet  bool
}

// WithConflictWhere 为 ON CONFLICT 冲突目标指定 WHERE 谓词（PostgreSQL 部分唯一索引
// 冲突推断要求谓词匹配，例如软删除唯一索引 `deleted_at IS NULL`）。谓词支持 `?`
// 占位符与参数绑定（与 WhereRaw 相同渲染规则）。仅用于 UpsertWithOptions。
func WithConflictWhere(where string, args ...any) UpsertOption {
	return func(o *upsertOptions) {
		o.conflictWhere = where
		o.conflictWhereArgs = append([]any(nil), args...)
		o.conflictWhereSet = true
	}
}

func applyUpsertOptions(opts []UpsertOption) upsertOptions {
	var o upsertOptions
	for _, f := range opts {
		if f != nil {
			f(&o)
		}
	}
	return o
}

// buildUpsert 构造 PostgreSQL ON CONFLICT SQL（Upsert / UpsertWithOptions 共用）。
func (b *QueryBuilder) buildUpsert(data map[string]any, conflictCols, updateCols []string, opts upsertOptions) (string, []any, error) {
	if b.err != nil {
		return "", nil, b.err
	}
	if err := b.rejectCTE("Upsert"); err != nil {
		return "", nil, err
	}
	if err := b.rejectWriteModifiers("Upsert"); err != nil {
		return "", nil, err
	}
	if len(data) == 0 {
		return "", nil, errs.NewError("invalid_argument", "Upsert 数据不能为空")
	}
	if len(conflictCols) == 0 {
		return "", nil, errs.NewError("invalid_argument", "Upsert 需要至少一个冲突列")
	}
	if opts.conflictWhereSet && strings.TrimSpace(opts.conflictWhere) == "" {
		return "", nil, errs.NewError("invalid_argument", "WithConflictWhere 谓词不能为空")
	}
	if err := b.validateUpsertScopes(data, conflictCols); err != nil {
		return "", nil, err
	}
	tbl, err := b.quoteTable()
	if err != nil {
		return "", nil, err
	}
	cols := make([]string, 0, len(data))
	for k := range data {
		cols = append(cols, k)
	}
	slices.Sort(cols)
	qcols := make([]string, 0, len(cols))
	ph := make([]string, 0, len(cols))
	args := make([]any, 0, len(data))
	phs := b.newPH(false)
	for _, c := range cols {
		qcols = append(qcols, b.checkWriteIdent("列", c))
		ph = append(ph, phs.next())
		args = append(args, data[c])
	}
	if b.err != nil {
		return "", nil, b.err
	}
	qconf := make([]string, 0, len(conflictCols))
	for _, c := range conflictCols {
		qconf = append(qconf, b.checkWriteIdent("列", c))
	}
	if b.err != nil {
		return "", nil, b.err
	}
	sql := "INSERT INTO " + tbl + " (" + strings.Join(qcols, ", ") + ") VALUES (" + strings.Join(ph, ", ") + ") ON CONFLICT (" + strings.Join(qconf, ", ") + ")"
	if opts.conflictWhere != "" {
		r := &renderCtx{ph: phs, args: args}
		if err := renderRawPlaceholders(r, opts.conflictWhere, opts.conflictWhereArgs); err != nil {
			return "", nil, err
		}
		sql += " WHERE " + r.sb.String()
		args = r.args
	}
	if len(updateCols) == 0 {
		sql += " DO NOTHING"
	} else {
		sets := make([]string, 0, len(updateCols))
		for _, c := range updateCols {
			qc := b.checkWriteIdent("列", c)
			if b.err != nil {
				return "", nil, b.err
			}
			v, ok := data[c]
			if !ok {
				return "", nil, errs.NewError("invalid_argument", "Upsert 更新列不在数据中: "+c)
			}
			sets = append(sets, qc+" = "+phs.next())
			args = append(args, v)
		}
		sql += " DO UPDATE SET " + strings.Join(sets, ", ")
	}
	return sql, args, nil
}

// validateUpsertScopes 校验 Upsert 的 ScopeWhere：ON CONFLICT 无 WHERE 子句，
// 作用域列必须同时进入 data 与 conflictCols 且值匹配，否则拒绝执行，避免
// 冲突键绕过作用域隔离（N-02/ADR-055）。
func (b *QueryBuilder) validateUpsertScopes(data map[string]any, conflictCols []string) error {
	if len(b.scopes) == 0 {
		return nil
	}
	conflict := make(map[string]bool, len(conflictCols))
	for _, c := range conflictCols {
		conflict[c] = true
	}
	for _, sc := range b.scopes {
		col := scopeColumnName(sc.col)
		if !conflict[col] {
			return errs.NewError("invalid_argument",
				"Upsert 的 ScopeWhere 列 "+col+" 必须包含在 conflictCols")
		}
		v, ok := data[col]
		if !ok {
			return errs.NewError("invalid_argument",
				"Upsert 的 ScopeWhere 列 "+col+" 必须包含在 data")
		}
		switch sc.kind {
		case condCmp:
			if !reflect.DeepEqual(v, sc.val) {
				return errs.NewError("invalid_argument",
					"Upsert 数据列 "+col+" 与 ScopeWhere 值不一致")
			}
		case condNull:
			if v != nil {
				return errs.NewError("invalid_argument",
					"Upsert 数据列 "+col+" 必须为 NULL 以匹配 ScopeWhere")
			}
		default:
			return errs.NewError("invalid_argument",
				"Upsert 的 ScopeWhere 列 "+col+" 类型不受支持")
		}
	}
	return nil
}

// scopeColumnName 将已引号包裹的作用域列（可为 table.col）还原为未限定列名。
func scopeColumnName(col string) string {
	if i := strings.LastIndexByte(col, '.'); i >= 0 {
		col = col[i+1:]
	}
	return strings.Trim(col, `"`)
}

// Upsert 插入或更新：ON CONFLICT (conflictCols) DO UPDATE SET updateCols；
// updateCols 为空 → DO NOTHING。
// 注意：软删除部分唯一索引（如 UniqueIndex("email").Where("deleted_at IS NULL")）
// 的冲突推断要求谓词匹配，应改用 UpsertWithOptions(..., WithConflictWhere("deleted_at IS NULL"))；
// 若未显式提供谓词且遇到 42P10，仅在非事务执行器（*DB）下会在唯一匹配的部分唯一索引存在时
// 自动推断该谓词重试一次；事务执行器（*Tx）内 42P10 已中止当前事务，不做目录查询推断，
// 直接返回 conflict(409, Meta.sqlstate=42P10) 并提示显式传入 WithConflictWhere（ADR-101）。
func (b *QueryBuilder) Upsert(ctx context.Context, data map[string]any, conflictCols, updateCols []string) (int64, error) {
	return b.UpsertWithOptions(ctx, data, conflictCols, updateCols)
}

// UpsertWithOptions 与 Upsert 相同，并支持冲突目标/写语义选项（当前支持
// WithConflictWhere 指定部分唯一索引的冲突推断谓词）。ADR-100/101。
func (b *QueryBuilder) UpsertWithOptions(ctx context.Context, data map[string]any, conflictCols, updateCols []string, opts ...UpsertOption) (int64, error) {
	b.guardCheck(ctx)
	uo := applyUpsertOptions(opts)
	sql, args, err := b.buildUpsert(data, conflictCols, updateCols, uo)
	if err != nil {
		return 0, err
	}
	tag, err := b.exec(ctx, sql, args...)
	if err != nil {
		if !uo.conflictWhereSet && isPgCode(err, "42P10") {
			if b.boundToTx() {
				return 0, errs.NewError("conflict",
					"database: 事务内 ON CONFLICT 冲突目标与部分唯一索引不匹配；42P10 已中止当前事务，事务内不做自动谓词推断，请改用 UpsertWithOptions + WithConflictWhere(...)",
					errs.WithCause(err)).WithMeta("sqlstate", "42P10")
			}
			if pred, ok := b.inferPartialUniqueWhere(ctx, conflictCols); ok {
				uo.conflictWhere = pred
				uo.conflictWhereSet = true
				if sql2, args2, berr := b.buildUpsert(data, conflictCols, updateCols, uo); berr == nil {
					tag, err = b.exec(ctx, sql2, args2...)
				}
			}
		}
		if err != nil {
			return 0, wrapDB(err)
		}
	}
	return tag.RowsAffected(), nil
}

// boundToTx 报告当前 Builder 是否绑定事务执行器（Tx.Table 构造时 db=nil 且 q!=nil）。
// 事务内 42P10 后同事务目录查询必然返回 25P02，自动谓词推断只能用于非事务执行器。
func (b *QueryBuilder) boundToTx() bool {
	return b != nil && b.q != nil && b.db == nil
}

func isPgCode(err error, code string) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == code
}

// inferPartialUniqueWhere 在 42P10 后查询目录，寻找与 conflictCols 完全匹配且
// 唯一的有效部分唯一索引谓词；仅用于非事务执行器未显式传 WithConflictWhere 的兼容回退。
func (b *QueryBuilder) inferPartialUniqueWhere(ctx context.Context, conflictCols []string) (string, bool) {
	if b.q == nil {
		return "", false
	}
	tbl, err := b.quoteTable()
	if err != nil {
		return "", false
	}
	rows, err := b.rows(ctx, `SELECT pg_get_expr(i.indpred, i.indrelid) AS pred
FROM pg_index i
JOIN pg_class c ON c.oid = i.indrelid
WHERE c.oid = to_regclass($1)
  AND i.indisunique AND i.indisvalid AND i.indpred IS NOT NULL
  AND (SELECT array_agg(a.attname::text ORDER BY k.ord)
       FROM unnest(i.indkey) WITH ORDINALITY AS k(attnum, ord)
       JOIN pg_attribute a ON a.attrelid = i.indrelid AND a.attnum = k.attnum) = $2::text[]`,
		[]any{tbl, conflictCols})
	if err != nil {
		return "", false
	}
	defer rows.Close()
	var preds []string
	for rows.Next() {
		var pred string
		if err := rows.Scan(&pred); err != nil {
			return "", false
		}
		preds = append(preds, pred)
	}
	if rows.Err() != nil || len(preds) != 1 || strings.TrimSpace(preds[0]) == "" {
		return "", false
	}
	return preds[0], true
}

// Increment 原子自增（UPDATE ... SET col = col + ?）；amount 必须 > 0。
// 金额自增 MUST 用 decimal 运算后走 Update（D18）。
func (b *QueryBuilder) Increment(ctx context.Context, col string, amount int64) (int64, error) {
	return b.incr(ctx, col, amount, "+")
}

// Decrement 原子自减；amount 必须 > 0（负数请用 Increment，避免语义歧义）。
func (b *QueryBuilder) Decrement(ctx context.Context, col string, amount int64) (int64, error) {
	return b.incr(ctx, col, amount, "-")
}

func (b *QueryBuilder) incr(ctx context.Context, col string, amount int64, sign string) (int64, error) {
	b.guardCheck(ctx)
	if b.err != nil {
		return 0, b.err
	}
	if err := b.rejectCTE(sign + "Increment"); err != nil {
		return 0, err
	}
	if err := b.rejectWriteModifiers(sign + "Increment"); err != nil {
		return 0, err
	}
	if amount <= 0 {
		return 0, errs.NewError("invalid_argument", sign+"Increment 金额必须 > 0")
	}
	b.requireWhere()
	if b.err != nil {
		return 0, b.err
	}
	tbl, err := b.quoteTable()
	if err != nil {
		return 0, err
	}
	qc := b.checkWriteIdent("列", col)
	if b.err != nil {
		return 0, b.err
	}
	phs := b.newPH(false)
	sql := "UPDATE " + tbl + " SET " + qc + " = " + qc + " " + sign + " " + phs.next()
	args := []any{amount}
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

// ---- WhereOr 变体（TP whereOrXxx 心智） ----

func (b *QueryBuilder) WhereOrIn(col string, vals ...any) *QueryBuilder {
	return b.inCond("OR", "IN", col, vals)
}

func (b *QueryBuilder) WhereOrNotIn(col string, vals ...any) *QueryBuilder {
	return b.inCond("OR", "NOT IN", col, vals)
}

func (b *QueryBuilder) WhereOrNull(col string) *QueryBuilder {
	return b.nullCond("OR", col, "IS NULL")
}

func (b *QueryBuilder) WhereOrNotNull(col string) *QueryBuilder {
	return b.nullCond("OR", col, "IS NOT NULL")
}

func (b *QueryBuilder) WhereOrLike(col, pattern string) *QueryBuilder {
	c := b.checkIdent("列", col)
	if b.err != nil {
		return b
	}
	b.conds = append(b.conds, cond{conn: "OR", kind: condLike, col: c, val: pattern})
	return b
}

func (b *QueryBuilder) WhereOrBetween(col string, a, b2 any) *QueryBuilder {
	c := b.checkIdent("列", col)
	if b.err != nil {
		return b
	}
	if af, aok := toFloat(a); aok {
		if bf, bok := toFloat(b2); bok && af > bf {
			return b.fail(errs.ErrInvalid.WithMeta("reason", "WhereOrBetween: 下界大于上界"))
		}
	}
	b.conds = append(b.conds, cond{conn: "OR", kind: condBetween, col: c, vals: []any{a, b2}})
	return b
}

// ---- JSONB Or 变体 ----

// OrJSONPath WhereJSONPath 的 OR 变体；op 白名单同：= != > < >= <=。
func (b *QueryBuilder) OrJSONPath(col, path, op string, val any) *QueryBuilder {
	return b.jsonPathCond("OR", col, path, op, val, false)
}

// OrJSONTextPath WhereJSONTextPath 的 OR 变体（始终文本比较）。
func (b *QueryBuilder) OrJSONTextPath(col, path, op, val string) *QueryBuilder {
	return b.jsonPathCond("OR", col, path, op, val, true)
}

// OrJSONContains WhereJSONContains 的 OR 变体。
func (b *QueryBuilder) OrJSONContains(col string, val any) *QueryBuilder {
	c := b.checkIdent("列", col)
	if b.err != nil {
		return b
	}
	b.conds = append(b.conds, cond{conn: "OR", kind: condRaw,
		raw: c + ` @> ?`, vals: []any{val}})
	return b
}
