package orm

import (
	"context"
	"crypto/rand"
	"database/sql"
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/baibanser/risego/database"
	"github.com/baibanser/risego/errs"
	"github.com/baibanser/risego/paginate"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// Hooks 模型事件（文档 04 §5.5）：显式注册，不靠方法名反射；
// 任一钩子返回 error 即中止并向上返回。TP 对照：before_insert 等（迁移表登记）。
type Hooks[T any] struct {
	beforeCreate  []func(context.Context, *T) error
	afterCreate   []func(context.Context, *T) error
	beforeUpdate  []func(context.Context, *T) error
	afterUpdate   []func(context.Context, *T) error
	beforeDelete  []func(context.Context, *T) error
	afterDelete   []func(context.Context, *T) error
	beforeRestore []func(context.Context, *T) error
	afterRestore  []func(context.Context, *T) error
}

func (h *Hooks[T]) BeforeCreate(fn func(context.Context, *T) error) {
	h.beforeCreate = append(h.beforeCreate, fn)
}
func (h *Hooks[T]) AfterCreate(fn func(context.Context, *T) error) {
	h.afterCreate = append(h.afterCreate, fn)
}
func (h *Hooks[T]) BeforeUpdate(fn func(context.Context, *T) error) {
	h.beforeUpdate = append(h.beforeUpdate, fn)
}
func (h *Hooks[T]) AfterUpdate(fn func(context.Context, *T) error) {
	h.afterUpdate = append(h.afterUpdate, fn)
}
func (h *Hooks[T]) BeforeDelete(fn func(context.Context, *T) error) {
	h.beforeDelete = append(h.beforeDelete, fn)
}
func (h *Hooks[T]) AfterDelete(fn func(context.Context, *T) error) {
	h.afterDelete = append(h.afterDelete, fn)
}
func (h *Hooks[T]) BeforeRestore(fn func(context.Context, *T) error) {
	h.beforeRestore = append(h.beforeRestore, fn)
}
func (h *Hooks[T]) AfterRestore(fn func(context.Context, *T) error) {
	h.afterRestore = append(h.afterRestore, fn)
}

func (h *Hooks[T]) run(ctx context.Context, m *T, fns []func(context.Context, *T) error) error {
	for _, fn := range fns {
		if err := fn(ctx, m); err != nil {
			return err
		}
	}
	return nil
}

type modelOpts[T any] struct {
	meta  metaOptions
	hooks *Hooks[T]
}

// RepositoryOption 仓储选项（ADR-004 列名覆盖、钩子注册）。
type RepositoryOption[T any] func(*modelOpts[T])

// WithTimestampColumns 覆盖默认 created_at/updated_at（ADR-004：TP 迁移场景）。
func WithTimestampColumns[T any](created, updated string) RepositoryOption[T] {
	return func(o *modelOpts[T]) { o.meta.createdCol, o.meta.updatedCol = created, updated }
}

// WithDeletedAtColumn 覆盖默认 deleted_at（ADR-004）。
func WithDeletedAtColumn[T any](col string) RepositoryOption[T] {
	return func(o *modelOpts[T]) { o.meta.deletedCol = col }
}

// WithHooks 注册模型事件钩子。
func WithHooks[T any](h *Hooks[T]) RepositoryOption[T] {
	return func(o *modelOpts[T]) { o.hooks = h }
}

// WithUUIDPK 声明模型主键为 UUID 字符串（ADR-011，v1.1.2）：
// 模型须内嵌 orm.UUIDModel（ID string）；DB 端 DEFAULT gen_random_uuid() 生成。
// CursorPaginate 与关联加载暂不支持（见 ADR-011）。
func WithUUIDPK[T any]() RepositoryOption[T] {
	return func(o *modelOpts[T]) { o.meta.uuidPK = true }
}

// Asc/Desc 排序方向（委托 database 枚举，禁止字符串拼接）。
var (
	Asc  = database.Asc
	Desc = database.Desc
)

// Repository 泛型仓储（文档 04 §5）：绑定 Executor，传 tx 即走事务（D10）。
type Repository[T any] struct {
	exec    database.Executor
	meta    *metaData
	hooks   *Hooks[T]
	dialect database.Dialect // ADR-012：经 exec Dialecter 断言，默认 PG
}

// New 构造仓储。模型元数据首次解析并缓存（D06：反射仅此处）。
// 主键缺失/float 字段（D18）在构造期 panic——程序员错误尽早暴露。
func New[T any](exec database.Executor, opts ...RepositoryOption[T]) *Repository[T] {
	o := modelOpts[T]{}
	for _, f := range opts {
		f(&o)
	}
	meta, err := parseMeta[T](o.meta)
	if err != nil {
		panic(err)
	}
	d := database.DialectPostgres
	if dl, ok := exec.(database.Dialecter); ok {
		d = dl.Dialect()
	}
	return &Repository[T]{exec: exec, meta: meta, hooks: o.hooks, dialect: d}
}

// Table 模型表名（D20）。
func (r *Repository[T]) Table() string { return r.meta.table }

// Hooks 返回钩子容器（可运行时注册）。
func (r *Repository[T]) Hooks() *Hooks[T] {
	if r.hooks == nil {
		r.hooks = &Hooks[T]{}
	}
	return r.hooks
}

// qIdent 方言感知标识符引号（ADR-012：PG 双引号、MySQL backtick）。
func (r *Repository[T]) qIdent(name string) string {
	q, err := database.QuoteIdent(name, r.dialect)
	if err != nil {
		// 白名单校验失败的标识符属程序员错误（表名/列名来自模型定义）
		panic(err)
	}
	return q
}

// ph 方言感知占位符（PG $n；MySQL/SQLite ?——顺序参数直接用 ?）。
func (r *Repository[T]) ph(n int) string {
	if r.dialect == database.DialectPostgres {
		return "$" + itoa(n)
	}
	return "?"
}

// newUUIDv4 客户端生成 UUID v4（crypto/rand；ADR-012 §4：MySQL/SQLite 无 RETURNING）。
func newUUIDv4() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(errs.NewError("internal_error", "orm: UUID 生成失败: "+err.Error()))
	}
	b[6] = (b[6] & 0x0f) | 0x40 // version 4
	b[8] = (b[8] & 0x3f) | 0x80 // variant 10
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// Find 主键查询；未命中返回 errs.ErrNotFound（文档 04 §5.2，ADR-001）。
func (r *Repository[T]) Find(ctx context.Context, id any) (*T, error) {
	return r.Query(ctx).Where(r.meta.pkCol, id).First(ctx)
}

// ---- Builder（文档 04 §5.4：条件方法与 database 同名同义） ----

// Builder 类型化查询构造器；软删除过滤在构造时置入（首个 AND 条件），
// Unscoped() 移除之。
type Builder[T any] struct {
	repo *Repository[T]
	qb   *database.QueryBuilder
}

// Query 开启类型化查询（自动追加 deleted_at IS NULL，文档 04 §2.5）。
func (r *Repository[T]) Query(ctx context.Context) *Builder[T] {
	database.CheckGuard(ctx, r.exec)
	qb := r.exec.Table(r.meta.table)
	if r.meta.deleted != "" {
		qb.Where(r.meta.deleted, nil) // 首个条件：软删除过滤
	}
	return &Builder[T]{repo: r, qb: qb}
}

// Unscoped 关闭软删除过滤（文档 04 §2.5）。
func (b *Builder[T]) Unscoped() *Builder[T] {
	if b.repo.meta.deleted != "" {
		b.qb.DropNullCond(b.repo.meta.deleted)
	}
	return b
}

func (b *Builder[T]) Where(col string, val any) *Builder[T]   { b.qb.Where(col, val); return b }
func (b *Builder[T]) WhereOr(col string, val any) *Builder[T] { b.qb.WhereOr(col, val); return b }
func (b *Builder[T]) WhereIn(col string, vals ...any) *Builder[T] {
	b.qb.WhereIn(col, vals...)
	return b
}
func (b *Builder[T]) WhereNotIn(col string, vals ...any) *Builder[T] {
	b.qb.WhereNotIn(col, vals...)
	return b
}
func (b *Builder[T]) WhereNull(col string) *Builder[T]    { b.qb.WhereNull(col); return b }
func (b *Builder[T]) WhereNotNull(col string) *Builder[T] { b.qb.WhereNotNull(col); return b }
func (b *Builder[T]) WhereLike(col, p string) *Builder[T] { b.qb.WhereLike(col, p); return b }
func (b *Builder[T]) WhereBetween(col string, a, c any) *Builder[T] {
	b.qb.WhereBetween(col, a, c)
	return b
}
func (b *Builder[T]) OrderBy(col string, dir database.Direction) *Builder[T] {
	b.qb.OrderBy(col, dir)
	return b
}
func (b *Builder[T]) Limit(n int) *Builder[T]          { b.qb.Limit(n); return b }
func (b *Builder[T]) Page(p, per int) *Builder[T]      { b.qb.Page(p, per); return b }
func (b *Builder[T]) NoLimit() *Builder[T]             { b.qb.NoLimit(); return b }
func (b *Builder[T]) Field(cols ...string) *Builder[T] { b.qb.Field(cols...); return b }

// ---- 透传补齐（v1.4.0 B1，docs/04 §5.3「条件方法与 database 同名同义」）----

// Join/LeftJoin/RightJoin 连接（表名列名走 database 层标识符校验）。
// Join 后结果集多出的列由 mapRows 按列名匹配模型，未知列自动跳过——
// 不做隐式赋值（ADR-009 显式哲学）。
func (b *Builder[T]) Join(table string, ons ...database.JoinOn) *Builder[T] {
	b.qb.Join(table, ons...)
	return b
}

func (b *Builder[T]) LeftJoin(table string, ons ...database.JoinOn) *Builder[T] {
	b.qb.LeftJoin(table, ons...)
	return b
}

func (b *Builder[T]) RightJoin(table string, ons ...database.JoinOn) *Builder[T] {
	b.qb.RightJoin(table, ons...)
	return b
}

// WhereRaw 原生条件（S01：args 为空报错，强制绑定参数）。
func (b *Builder[T]) WhereRaw(sql string, args ...any) *Builder[T] {
	b.qb.WhereRaw(sql, args...)
	return b
}

// JSON 路径/包含查询（SEC-001：path 白名单；PG/MySQL/SQLite 方言差异沿用 database 层）。
func (b *Builder[T]) WhereJSONPath(col, path, op string, val any) *Builder[T] {
	b.qb.WhereJSONPath(col, path, op, val)
	return b
}

func (b *Builder[T]) OrJSONPath(col, path, op string, val any) *Builder[T] {
	b.qb.OrJSONPath(col, path, op, val)
	return b
}

func (b *Builder[T]) WhereJSONContains(col string, val any) *Builder[T] {
	b.qb.WhereJSONContains(col, val)
	return b
}

func (b *Builder[T]) OrJSONContains(col string, val any) *Builder[T] {
	b.qb.OrJSONContains(col, val)
	return b
}

func (b *Builder[T]) WhereJSONKeyExists(col, key string) *Builder[T] {
	b.qb.WhereJSONKeyExists(col, key)
	return b
}

// Or 系条件（连接符 OR，语义与 database 层同名方法一致）。
func (b *Builder[T]) WhereOrIn(col string, vals ...any) *Builder[T] {
	b.qb.WhereOrIn(col, vals...)
	return b
}

func (b *Builder[T]) WhereOrNotIn(col string, vals ...any) *Builder[T] {
	b.qb.WhereOrNotIn(col, vals...)
	return b
}

func (b *Builder[T]) WhereOrNull(col string) *Builder[T]    { b.qb.WhereOrNull(col); return b }
func (b *Builder[T]) WhereOrNotNull(col string) *Builder[T] { b.qb.WhereOrNotNull(col); return b }
func (b *Builder[T]) WhereOrLike(col, pattern string) *Builder[T] {
	b.qb.WhereOrLike(col, pattern)
	return b
}

func (b *Builder[T]) WhereOrBetween(col string, a, b2 any) *Builder[T] {
	b.qb.WhereOrBetween(col, a, b2)
	return b
}

// Upsert 写终结（database 层：MySQL ON DUPLICATE KEY / PG ON CONFLICT）。
// 列校验（updateCols ⊆ data）由 database 层负责；主键/软删列由调用方自律。
func (b *Builder[T]) Upsert(ctx context.Context, data map[string]any, conflictCols, updateCols []string) (int64, error) {
	return b.qb.Upsert(ctx, data, conflictCols, updateCols)
}

// Increment/Decrement 原子增减（amount>0；空条件 panic——database 层守卫）。
// 注意：类型化层不校验列白名单（跨表 Join/聚合列场景），表级方法请自律。
func (b *Builder[T]) Increment(ctx context.Context, col string, amount int64) (int64, error) {
	return b.qb.Increment(ctx, col, amount)
}

func (b *Builder[T]) Decrement(ctx context.Context, col string, amount int64) (int64, error) {
	return b.qb.Decrement(ctx, col, amount)
}

// Get 取多行。
func (b *Builder[T]) Get(ctx context.Context) ([]T, error) {
	sql, args, err := b.qb.SQL()
	if err != nil {
		return nil, err
	}
	rows, err := b.repo.exec.Query(ctx, sql, args...)
	if err != nil {
		return nil, wrapDB(err)
	}
	defer rows.Close()
	return mapRows[T](rows, b.repo.meta)
}

// First 取单行；未命中返回 errs.ErrNotFound。
func (b *Builder[T]) First(ctx context.Context) (*T, error) {
	b.qb.Limit(1) // 终结语义：单行（覆盖 Build 的默认 LIMIT 0，此前会生成 "LIMIT 0 LIMIT 1"）
	sql, args, err := b.qb.SQL()
	if err != nil {
		return nil, err
	}
	rows, err := b.repo.exec.Query(ctx, sql, args...)
	if err != nil {
		return nil, wrapDB(err)
	}
	defer rows.Close()
	list, err := mapRows[T](rows, b.repo.meta)
	if err != nil {
		// 映射错误（含 Scanner/列上下文）直传——wrapDB 会吞掉非 DB 错误的上下文
		return nil, err
	}
	if len(list) == 0 {
		return nil, errs.ErrNotFound
	}
	return &list[0], nil
}

// Count 计数（忽略排序与分页）。
func (b *Builder[T]) Count(ctx context.Context) (int64, error) {
	return b.qb.Count(ctx)
}

// Paginate 分页：count + data 两条 SQL，不保证同一快照强一致（文档 04 §6）。
func (b *Builder[T]) Paginate(ctx context.Context, page, perPage int) (*paginate.Result[T], error) {
	if page < 1 || perPage < 1 {
		return nil, errs.ErrInvalid.WithMeta("reason", "Paginate 参数必须 >= 1")
	}
	total, err := b.Count(ctx)
	if err != nil {
		return nil, err
	}
	data, err := b.Page(page, perPage).Get(ctx)
	if err != nil {
		return nil, err
	}
	return &paginate.Result[T]{Items: data, Total: total, Page: page, PerPage: perPage}, nil
}

// ---- 写路径 ----

// Create 插入并回填主键与时间戳（文档 04 §5.3）。
// 主键策略（ADR-012 §4）：PG = INSERT...RETURNING；MySQL/SQLite = IDInsertExecer
// （int64 经 driver LastInsertId）或客户端生成 UUID v4（uuidPK）。
func (r *Repository[T]) Create(ctx context.Context, m *T) error {
	database.CheckGuard(ctx, r.exec)
	if r.hooks != nil {
		if err := r.hooks.run(ctx, m, r.hooks.beforeCreate); err != nil {
			return err
		}
	}
	rv := deref(reflect.ValueOf(m))
	if r.meta.created != "" {
		setTime(rv, r.meta.createdI, time.Now().UTC()) // D19：统一 UTC
	}
	if r.meta.updated != "" {
		setTime(rv, r.meta.updatedI, time.Now().UTC())
	}
	// uuidPK + 非 PG：客户端生成 UUID v4 随插入写入
	if r.meta.uuidPK && r.dialect != database.DialectPostgres {
		pkField := fieldByIndex(rv, r.meta.pkIndex)
		if pkField.String() == "" {
			pkField.SetString(newUUIDv4())
		}
	}
	cols, args := r.meta.insertValues(rv)

	if r.dialect != database.DialectPostgres {
		// MySQL/SQLite：? 占位符 + IDInsertExecer/客户端 UUID
		ie, ok := r.exec.(database.IDInsertExecer)
		if !ok {
			return errs.NewError("internal_error", "orm: 当前方言缺少 IDInsertExecer")
		}
		if r.meta.uuidPK {
			// 主键已客户端生成 → 并入插入列
			pkField := fieldByIndex(rv, r.meta.pkIndex)
			cols = append(cols, r.meta.pkCol)
			args = append(args, pkField.String())
		}
		ph := make([]string, len(cols))
		for i := range ph {
			ph[i] = "?"
		}
		sql := "INSERT INTO " + r.qIdent(r.meta.table) + " (" + joinColsDialect(cols, r.dialect) + ") VALUES (" + joinCols(ph) + ")"
		idStr, err := ie.ExecReturningID(ctx, sql, args...)
		if err != nil {
			return wrapDB(err)
		}
		if !r.meta.uuidPK {
			var id int64
			if _, err := fmt.Sscan(idStr, &id); err != nil {
				return wrapDB(err)
			}
			fieldByIndex(rv, r.meta.pkIndex).SetInt(id)
		}
		if r.hooks != nil {
			return r.hooks.run(ctx, m, r.hooks.afterCreate)
		}
		return nil
	}

	// PG：? → $n 改写 + RETURNING
	ph := make([]string, len(cols))
	for i := range ph {
		ph[i] = "$" + itoa(i+1)
	}
	sql := "INSERT INTO " + r.qIdent(r.meta.table) + " (" + joinColsDialect(cols, r.dialect) + ") VALUES (" + joinCols(ph) + ") RETURNING " + r.qIdent(r.meta.pkCol)
	rows, err := r.exec.Query(ctx, sql, args...)
	if err != nil {
		return wrapDB(err)
	}
	defer rows.Close()
	if !rows.Next() {
		if rows.Err() != nil {
			return wrapDB(rows.Err())
		}
		return errs.NewError("internal_error", "orm: INSERT RETURNING 未返回主键")
	}
	if r.meta.uuidPK {
		// ADR-011：UUID 主键（DB 端 gen_random_uuid() 生成，RETURNING 回填 string）
		var id string
		if err := rows.Scan(&id); err != nil {
			return wrapDB(err)
		}
		fieldByIndex(rv, r.meta.pkIndex).SetString(id)
	} else {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return wrapDB(err)
		}
		fieldByIndex(rv, r.meta.pkIndex).SetInt(id)
	}
	if r.hooks != nil {
		return r.hooks.run(ctx, m, r.hooks.afterCreate)
	}
	return nil
}

// Save 主键为零值 → 插入（Create 全语义含钩子）；否则全字段更新
// + updated_at 自动维护（文档 04 §5.3，语义必须在使用文档写明）。
// 更新 0 行视为资源不存在 → errs.ErrNotFound。
func (r *Repository[T]) Save(ctx context.Context, m *T) error {
	pkField := fieldByIndex(deref(reflect.ValueOf(m)), r.meta.pkIndex)
	var pkZero bool
	if r.meta.uuidPK {
		pkZero = pkField.String() == ""
	} else {
		pkZero = pkField.Int() == 0
	}
	if pkZero {
		return r.Create(ctx, m)
	}
	if r.hooks != nil {
		if err := r.hooks.run(ctx, m, r.hooks.beforeUpdate); err != nil {
			return err
		}
	}
	rv := deref(reflect.ValueOf(m))
	if r.meta.updated != "" {
		setTime(rv, r.meta.updatedI, time.Now().UTC())
	}
	cols, args := r.meta.insertValues(rv)
	// 修复（v1.2.0，真实 PG 环境暴露的 M4 潜伏缺陷）：updated_at 由下方
	// 统一分支赋值；created_at 不随 Save 更新——从 SET 列排除，避免重复赋值。
	filtered := make([]string, 0, len(cols))
	fargs := make([]any, 0, len(args))
	for i, c := range cols {
		if c == r.meta.updated || c == r.meta.created {
			continue
		}
		filtered = append(filtered, c)
		fargs = append(fargs, args[i])
	}
	cols, args = filtered, fargs
	sets := make([]string, 0, len(cols)+1)
	for i, c := range cols {
		sets = append(sets, r.qIdent(c)+" = "+r.ph(i+1))
	}
	argN := len(cols)
	if r.meta.updated != "" {
		argN++
		sets = append(sets, r.qIdent(r.meta.updated)+" = "+r.ph(argN))
		args = append(args, time.Now().UTC())
	}
	sql := "UPDATE " + r.qIdent(r.meta.table) + " SET " + joinCols(sets) + " WHERE " + r.qIdent(r.meta.pkCol) + " = " + r.ph(argN+1)
	if r.meta.uuidPK {
		args = append(args, pkField.String())
	} else {
		args = append(args, pkField.Int())
	}
	if r.meta.deleted != "" {
		sql += " AND " + r.qIdent(r.meta.deleted) + " IS NULL"
	}
	tag, err := r.exec.Exec(ctx, sql, args...)
	if err != nil {
		return wrapDB(err)
	}
	if tag.RowsAffected() == 0 {
		return errs.ErrNotFound
	}
	if r.hooks != nil {
		return r.hooks.run(ctx, m, r.hooks.afterUpdate)
	}
	return nil
}

// UpdateByID 按主键更新指定列 + updated_at 自动维护（批量更新也更新时间戳，
// 文档 04 §2.6）；0 行 → errs.ErrNotFound。
func (r *Repository[T]) UpdateByID(ctx context.Context, id any, data map[string]any) error {
	database.CheckGuard(ctx, r.exec)
	if len(data) == 0 {
		return errs.NewError("invalid_argument", "UpdateByID 数据不能为空")
	}
	sets := make([]string, 0, len(data)+1)
	args := make([]any, 0, len(data)+1)
	n := 0
	for col, v := range data {
		if _, ok := r.meta.colIndex[col]; !ok {
			return errs.NewError("invalid_argument", "orm: 未知列 "+col)
		}
		if col == r.meta.pkCol || col == r.meta.deleted {
			return errs.NewError("invalid_argument", "orm: 禁止更新主键/软删除列")
		}
		n++
		sets = append(sets, r.qIdent(col)+" = "+r.ph(n))
		args = append(args, v)
	}
	if r.meta.updated != "" {
		n++
		sets = append(sets, r.qIdent(r.meta.updated)+" = "+r.ph(n))
		args = append(args, time.Now().UTC())
	}
	sql := "UPDATE " + r.qIdent(r.meta.table) + " SET " + joinCols(sets) + " WHERE " + r.qIdent(r.meta.pkCol) + " = " + r.ph(n+1)
	args = append(args, id)
	if r.meta.deleted != "" {
		sql += " AND " + r.qIdent(r.meta.deleted) + " IS NULL"
	}
	tag, err := r.exec.Exec(ctx, sql, args...)
	if err != nil {
		return wrapDB(err)
	}
	if tag.RowsAffected() == 0 {
		return errs.ErrNotFound
	}
	return nil
}

// CreateAll 批量插入（v1.4.0 B2）：列集固定为 meta.cols 顺序（满足
// InsertAll 行键一致性），created_at/updated_at 为零值时自动填充
// （docs/04 §2.6）；不触发 Hooks；主键由 DB 默认/自增/uuidPK 默认值
// 填充（RETURNING 回填不适用——需回填请用事务内逐条 Create）。
// 空切片返回 (0, nil)；500 行分块由 database 层 InsertAll 负责。
func (r *Repository[T]) CreateAll(ctx context.Context, models []*T) (int64, error) {
	database.CheckGuard(ctx, r.exec)
	if len(models) == 0 {
		return 0, nil
	}
	now := time.Now().UTC()
	rows := make([]map[string]any, 0, len(models))
	for i, m := range models {
		if m == nil {
			return 0, errs.NewError("invalid_argument",
				fmt.Sprintf("CreateAll 不允许 nil 模型（第 %d 个）", i+1))
		}
		rv := deref(reflect.ValueOf(m))
		if r.meta.created != "" {
			setTimeIfZero(rv, r.meta.createdI, now)
		}
		if r.meta.updated != "" {
			setTimeIfZero(rv, r.meta.updatedI, now)
		}
		cols, args := r.meta.insertValues(rv)
		row := make(map[string]any, len(cols))
		for j, c := range cols {
			row[c] = args[j]
		}
		rows = append(rows, row)
	}
	qb := r.exec.Table(r.meta.table)
	return qb.InsertAll(ctx, rows)
}

// setTimeIfZero 时间戳字段为零值时填充（CreateAll 语义：不覆盖业务已设值）。
func setTimeIfZero(rv reflect.Value, idx []int, t time.Time) {
	if fieldByIndex(rv, idx).IsZero() {
		setTime(rv, idx, t)
	}
}

// updateSetsByIDs 构造批量 UPDATE 的 SET 子句与参数（updated_at 自动
// 维护，docs/04 §2.6）；列白名单/禁改列校验与 UpdateByID 同款。
func (r *Repository[T]) updateSetsByIDs(data map[string]any) (sets []string, args []any, n int, err error) {
	if len(data) == 0 {
		return nil, nil, 0, errs.NewError("invalid_argument", "UpdateByIDs 数据不能为空")
	}
	for col, v := range data {
		if _, ok := r.meta.colIndex[col]; !ok {
			return nil, nil, 0, errs.NewError("invalid_argument", "orm: 未知列 "+col)
		}
		if col == r.meta.pkCol || col == r.meta.deleted {
			return nil, nil, 0, errs.NewError("invalid_argument", "orm: 禁止更新主键/软删除列")
		}
		n++
		sets = append(sets, r.qIdent(col)+" = "+r.ph(n))
		args = append(args, v)
	}
	if r.meta.updated != "" {
		n++
		sets = append(sets, r.qIdent(r.meta.updated)+" = "+r.ph(n))
		args = append(args, time.Now().UTC())
	}
	return sets, args, n, nil
}

// UpdateByIDs 按主键集合批量更新指定列 + updated_at 自动维护（v1.4.0 B2）。
// **返回受影响行数**——部分命中（部分 ID 不存在/已软删）不报错，与
// UpdateByID 的 0 行 → ErrNotFound 语义刻意区分（ADR-017）；
// 不触发 Hooks。ids 为空 → (0, nil)。
func (r *Repository[T]) UpdateByIDs(ctx context.Context, ids []any, data map[string]any) (int64, error) {
	database.CheckGuard(ctx, r.exec)
	if len(ids) == 0 {
		return 0, nil
	}
	sets, args, n, err := r.updateSetsByIDs(data)
	if err != nil {
		return 0, err
	}
	in := make([]string, 0, len(ids))
	for i, id := range ids {
		in = append(in, r.ph(n+1+i))
		args = append(args, id)
	}
	sql := "UPDATE " + r.qIdent(r.meta.table) + " SET " + joinCols(sets) +
		" WHERE " + r.qIdent(r.meta.pkCol) + " IN (" + joinCols(in) + ")"
	if r.meta.deleted != "" {
		sql += " AND " + r.qIdent(r.meta.deleted) + " IS NULL"
	}
	tag, err := r.exec.Exec(ctx, sql, args...)
	if err != nil {
		return 0, wrapDB(err)
	}
	return tag.RowsAffected(), nil
}

// DeleteByIDs 按主键集合批量删除（v1.4.0 B2）：有软删除列 → UPDATE
// deleted_at；否则物理 DELETE。**返回受影响行数**（部分命中不报错，
// ADR-017）；不触发 Hooks。ids 为空 → (0, nil)。
func (r *Repository[T]) DeleteByIDs(ctx context.Context, ids []any) (int64, error) {
	database.CheckGuard(ctx, r.exec)
	if len(ids) == 0 {
		return 0, nil
	}
	var in []string
	// 占位符编号：软删除时 deleted_at 占 $1，IN 列表从 $2 起（防冲突——
	// 初版实现 IN 从 $1 起与 deleted_at 撞号，B2 实现期自测发现）
	start := 1
	if r.meta.deleted != "" {
		start = 2
	}
	args := make([]any, 0, len(ids)+1)
	for i, id := range ids {
		in = append(in, r.ph(start+i))
		args = append(args, id)
	}
	var sql string
	if r.meta.deleted != "" {
		args = append([]any{time.Now().UTC()}, args...)
		sql = "UPDATE " + r.qIdent(r.meta.table) + " SET " + r.qIdent(r.meta.deleted) + " = " + r.ph(1) +
			" WHERE " + r.qIdent(r.meta.pkCol) + " IN (" + joinCols(in) + ") AND " + r.qIdent(r.meta.deleted) + " IS NULL"
	} else {
		sql = "DELETE FROM " + r.qIdent(r.meta.table) + " WHERE " + r.qIdent(r.meta.pkCol) + " IN (" + joinCols(in) + ")"
	}
	tag, err := r.exec.Exec(ctx, sql, args...)
	if err != nil {
		return 0, wrapDB(err)
	}
	return tag.RowsAffected(), nil
}

// Delete 删除：有软删除列 → UPDATE deleted_at（软删除）；否则物理 DELETE。
// 含 Before/AfterDelete 钩子；0 行 → errs.ErrNotFound。
func (r *Repository[T]) Delete(ctx context.Context, id any) error {
	database.CheckGuard(ctx, r.exec)
	var hookTarget *T
	if r.hooks != nil {
		m, err := r.Find(ctx, id)
		if err != nil {
			return err
		}
		hookTarget = m
		if err := r.hooks.run(ctx, m, r.hooks.beforeDelete); err != nil {
			return err
		}
	}
	var sql string
	if r.meta.deleted != "" {
		sql = "UPDATE " + r.qIdent(r.meta.table) + " SET " + r.qIdent(r.meta.deleted) + " = " + r.ph(1) + " WHERE " + r.qIdent(r.meta.pkCol) + " = " + r.ph(2) + " AND " + r.qIdent(r.meta.deleted) + " IS NULL"
	} else {
		sql = "DELETE FROM " + r.qIdent(r.meta.table) + " WHERE " + r.qIdent(r.meta.pkCol) + " = " + r.ph(1)
	}
	args := []any{time.Now().UTC(), id}
	if r.meta.deleted == "" {
		args = args[1:]
	}
	tag, err := r.exec.Exec(ctx, sql, args...)
	if err != nil {
		return wrapDB(err)
	}
	if tag.RowsAffected() == 0 {
		return errs.ErrNotFound
	}
	if r.hooks != nil && hookTarget != nil {
		return r.hooks.run(ctx, hookTarget, r.hooks.afterDelete)
	}
	return nil
}

// Restore 恢复软删除行（文档 04 §5.5，v1.1）：deleted_at 置 NULL。
// 仅在模型有软删除列时可用；0 行 → errs.ErrNotFound。
// 含 Before/AfterRestore 钩子。
func (r *Repository[T]) Restore(ctx context.Context, id any) error {
	database.CheckGuard(ctx, r.exec)
	if r.meta.deleted == "" {
		return errs.NewError("invalid_argument", "orm: 模型无软删除列，Restore 不可用")
	}
	var hookTarget *T
	if r.hooks != nil {
		m, err := r.Query(ctx).Unscoped().Where(r.meta.pkCol, id).First(ctx)
		if err != nil {
			return err
		}
		hookTarget = m
		if err := r.hooks.run(ctx, m, r.hooks.beforeRestore); err != nil {
			return err
		}
	}
	sql := "UPDATE " + r.qIdent(r.meta.table) + " SET " + r.qIdent(r.meta.deleted) + " = NULL WHERE " + r.qIdent(r.meta.pkCol) + " = " + r.ph(1) + " AND " + r.qIdent(r.meta.deleted) + " IS NOT NULL"
	tag, err := r.exec.Exec(ctx, sql, id)
	if err != nil {
		return wrapDB(err)
	}
	if tag.RowsAffected() == 0 {
		return errs.ErrNotFound
	}
	if r.hooks != nil && hookTarget != nil {
		return r.hooks.run(ctx, hookTarget, r.hooks.afterRestore)
	}
	return nil
}

// ---- 映射（元数据缓存后零反射路径的唯一剩余反射为字段定位，均为索引直取） ----

func mapRows[T any](rows pgx.Rows, m *metaData) ([]T, error) {
	out := make([]T, 0, 8)
	fds := rows.FieldDescriptions()
	for rows.Next() {
		vals, err := rows.Values()
		if err != nil {
			return nil, err
		}
		var t T
		rv := deref(reflect.ValueOf(&t))
		for i, fd := range fds {
			idx, ok := m.colIndex[fd.Name]
			if !ok {
				continue
			}
			if err := setValue(fieldByIndex(rv, idx), vals[i]); err != nil {
				return nil, fmt.Errorf("orm: 列 %q 映射失败: %w", fd.Name, err)
			}
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// scannerOf 目标字段是否实现 sql.Scanner（mapRows 传入的值经
// fieldByIndex 取自可寻址切片元素，恒可寻址；防御性检查 CanAddr）。
func scannerOf(fv reflect.Value) (sql.Scanner, bool) {
	if !fv.CanAddr() {
		return nil, false
	}
	sc, ok := fv.Addr().Interface().(sql.Scanner)
	return sc, ok
}

func setValue(fv reflect.Value, v any) error {
	if v == nil {
		switch fv.Kind() {
		case reflect.Pointer, reflect.Interface, reflect.Slice, reflect.Map:
			fv.Set(reflect.Zero(fv.Type()))
		}
		return nil
	}
	if fv.Kind() == reflect.Pointer {
		elem := reflect.New(fv.Type().Elem())
		if err := setValue(elem.Elem(), v); err != nil {
			return err
		}
		fv.Set(elem)
		return nil
	}
	sv := reflect.ValueOf(v)
	if sv.Type() == fv.Type() {
		fv.Set(sv)
		return nil
	}
	// sql.Scanner 自定义类型（v1.4.0 B3）：非同型驱动值（如 MySQL/SQLite
	// DECIMAL 列返回 []byte → decimal.Decimal 字段）经 Scanner 装载。
	// 仅读路径——写入侧由 driver.Valuer（shopspring/decimal 已实现）与
	// pgx codec 既有机制覆盖。Scan 失败经 mapRows 包装列上下文。
	if sc, ok := scannerOf(fv); ok {
		if err := sc.Scan(v); err != nil {
			return fmt.Errorf("orm: Scanner 装载失败（驱动值 %T）: %w", v, err)
		}
		return nil
	}
	// 常见 pgx 驱动类型转换
	switch fv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		switch x := v.(type) {
		case int64:
			fv.SetInt(x)
			return nil
		case int32:
			fv.SetInt(int64(x))
			return nil
		case string:
			return scanFail(fv, v)
		}
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		if x, ok := v.(int64); ok {
			fv.SetUint(uint64(x))
			return nil
		}
	case reflect.String:
		switch x := v.(type) {
		case string:
			fv.SetString(x)
			return nil
		case []byte:
			fv.SetString(string(x))
			return nil
		}
	case reflect.Bool:
		if x, ok := v.(bool); ok {
			fv.SetBool(x)
			return nil
		}
	case reflect.Struct: // time.Time / pgtype.Numeric / decimal 等
		// SQLite：TEXT 列存时间字符串 → time.Time（ADR-010）
		if fv.Type() == reflect.TypeOf(time.Time{}) {
			if str, ok := v.(string); ok {
				for _, layout := range []string{
					time.RFC3339Nano,
					"2006-01-02 15:04:05.999999999-07:00",
					"2006-01-02 15:04:05.999999999",
					"2006-01-02 15:04:05",
					time.RFC3339,
					"2006-01-02 15:04:05.999999999 -0700 MST", // Go time.Time.String()
				} {
					if t, err := time.Parse(layout, str); err == nil {
						fv.Set(reflect.ValueOf(t.UTC()))
						return nil
					}
				}
			}
		}
		if sv.Type().ConvertibleTo(fv.Type()) && sv.Type() != reflect.TypeOf(pgtype.Numeric{}) {
			fv.Set(sv.Convert(fv.Type()))
			return nil
		}
	case reflect.Slice:
		if fv.Type().Elem().Kind() == reflect.Uint8 {
			switch x := v.(type) {
			case []byte:
				fv.SetBytes(x)
				return nil
			case string:
				fv.SetBytes([]byte(x))
				return nil
			}
		}
	}
	return scanFail(fv, v)
}

func scanFail(fv reflect.Value, v any) error {
	return errs.NewError("internal_error",
		fmt.Sprintf("orm: 无法从 %T(%q) 映射到 %s", v, v, fv.Type()))
}

func deref(v reflect.Value) reflect.Value {
	for v.Kind() == reflect.Pointer {
		v = v.Elem()
	}
	return v
}

func setTime(rv reflect.Value, idx []int, t time.Time) {
	f := fieldByIndex(rv, idx)
	if f.IsValid() && f.CanSet() && f.Type() == reflect.TypeOf(time.Time{}) {
		f.Set(reflect.ValueOf(t))
	}
}

func joinCols(cols []string) string {
	return strings.Join(cols, ", ")
}

// joinColsDialect 方言感知列名拼接（引号包裹）。
func joinColsDialect(cols []string, d database.Dialect) string {
	out := make([]string, len(cols))
	for i, c := range cols {
		q, err := database.QuoteIdent(c, d)
		if err != nil {
			panic(err)
		}
		out[i] = q
	}
	return strings.Join(out, ", ")
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [8]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

// sql.NullTime 兼容导入占位（软删除列经 *time.Time 表达，避免 NULL 扫描问题）
