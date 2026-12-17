package orm

import (
	"context"
	"reflect"

	"github.com/baibanser/risego/database"
	"github.com/baibanser/risego/errs"
	"github.com/baibanser/risego/paginate"
)

// ---- Builder（文档 04 §5.4：条件方法与 database 同名同义） ----

// Builder 类型化查询构造器；软删除过滤在构造时置入（首个 AND 条件），
// Unscoped() 移除之。
type Builder[T any] struct {
	repo *Repository[T]
	qb   *database.QueryBuilder
}

// maxPageSize 单页最大条数（Paginate/CursorPaginate 共用，防止大值拖慢数据库/耗尽内存）。
const maxPageSize = 100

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

// With 声明本次终结查询（Get/First/Paginate）后执行的命名预加载器（v1.7.15）。
// 名称须在 Repository 经 WithPreloader 注册；未注册名称在终结时返回 invalid_argument。
func (b *Builder[T]) With(names ...string) *Builder[T] {
	addBuilderWith(b, names...)
	return b
}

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

// JSON 路径/包含查询（SEC-001：path 白名单；PostgreSQL JSONB 语义）。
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

// Upsert 写终结（database 层：PostgreSQL ON CONFLICT）。
// 列校验（updateCols ⊆ data）由 database 层负责；主键/软删列由调用方自律。
// v1.7.15：若 Repository 注册 Create/Update 钩子，从 data 构造模型并执行
// BeforeCreate+BeforeUpdate；SQL 经 RETURNING (xmax = 0) 判定插入/更新后
// 执行对应 AfterCreate/AfterUpdate（DO NOTHING 冲突未写入不触发 After）。
func (b *Builder[T]) Upsert(ctx context.Context, data map[string]any, conflictCols, updateCols []string) (int64, error) {
	h := b.repo.hooks
	if !h.has(hookBeforeCreate) && !h.has(hookAfterCreate) &&
		!h.has(hookBeforeUpdate) && !h.has(hookAfterUpdate) {
		return b.qb.Upsert(ctx, data, conflictCols, updateCols)
	}
	m := new(T)
	rv := deref(reflect.ValueOf(m))
	for col, v := range data {
		idx, ok := b.repo.meta.colIndex[col]
		if !ok {
			continue
		}
		fv := fieldByIndex(rv, idx)
		if v == nil {
			if fv.CanSet() {
				fv.Set(reflect.Zero(fv.Type()))
			}
			continue
		}
		if err := setValue(fv, v); err != nil {
			return 0, err
		}
	}
	if h.has(hookBeforeCreate) {
		if err := h.run(ctx, m, hookBeforeCreate); err != nil {
			return 0, err
		}
	}
	if h.has(hookBeforeUpdate) {
		if err := h.run(ctx, m, hookBeforeUpdate); err != nil {
			return 0, err
		}
	}
	inserted, n, err := b.qb.UpsertReturning(ctx, data, conflictCols, updateCols)
	if err != nil {
		return 0, err
	}
	if n == 0 {
		return 0, nil
	}
	if inserted {
		if h.has(hookAfterCreate) {
			return n, h.run(ctx, m, hookAfterCreate)
		}
		return n, nil
	}
	if h.has(hookAfterUpdate) {
		return n, h.run(ctx, m, hookAfterUpdate)
	}
	return n, nil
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
	rows, err := b.repo.queryRows(ctx, sql, args...)
	if err != nil {
		return nil, wrapDB(err)
	}
	defer rows.Close()
	list, err := mapRows[T](rows, b.repo.meta)
	if err != nil {
		return nil, err
	}
	if err := b.runPreloads(ctx, list); err != nil {
		return nil, err
	}
	return list, nil
}

// First 取单行；未命中返回 errs.ErrNotFound。
func (b *Builder[T]) First(ctx context.Context) (*T, error) {
	b.qb.Limit(1) // 终结语义：单行（覆盖 Build 的默认 LIMIT 0，此前会生成 "LIMIT 0 LIMIT 1"）
	sql, args, err := b.qb.SQL()
	if err != nil {
		return nil, err
	}
	rows, err := b.repo.queryRows(ctx, sql, args...)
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
	if err := b.runPreloads(ctx, list); err != nil {
		return nil, err
	}
	return &list[0], nil
}

// Count 计数（忽略排序与分页）。
func (b *Builder[T]) Count(ctx context.Context) (int64, error) {
	return b.qb.Count(ctx)
}

// Paginate 分页：count + data 两条 SQL，不保证同一快照强一致（文档 04 §6）。
// perPage 允许 1..100；超过上限返回 invalid_argument。
func (b *Builder[T]) Paginate(ctx context.Context, page, perPage int) (*paginate.Result[T], error) {
	if page < 1 || perPage < 1 {
		return nil, errs.ErrInvalid.WithMeta("reason", "Paginate 参数必须 >= 1")
	}
	if perPage > maxPageSize {
		return nil, errs.ErrInvalid.WithMeta("reason", "Paginate perPage 不能超过 100")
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
