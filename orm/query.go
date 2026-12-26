package orm

import (
	"context"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/paginate"
)

// ---- Builder（文档 04 §5.4：条件方法与 database 同名同义） ----

// Builder 类型化查询构造器；软删除过滤在构造时置入（首个 AND 条件），
// Unscoped() 移除之。
//
// 注意：Builder 是原地可变且只应使用一次的（Where/Field/Limit/Page/OrderBy 等
// 方法直接修改内部 QueryBuilder 并返回自身，且已绑定构造时的 ctx/租户）。
// 不要在多个分支/协程间复用同一个 Builder，例如：
//
//	base := repo.Query(ctx).Where("status", 1)
//	recent := base.Where("created_at", ">", since).Get() // 会影响后续复用
//	older := base.Where("created_at", "<=", since).Get()
//
// 需要分支条件时，请分别调用 repo.Query(ctx)，或用 orm.Scope[T] 组合可复用条件函数。
type Builder[T any] struct {
	repo             *Repository[T]
	qb               *database.QueryBuilder
	withs            []string
	preloads         []string
	autoMode         int8
	customProjection bool
	hasJoin          bool     // Join/LeftJoin/RightJoin 已添加（分页/分块须显式 Field，ADR-101）
	fieldCols        []string // Field 显式选列（未导出；游标分页校验键列是否入选）
	tenantID         string
	tenantErr        error
	buildErr         error       // 延迟构建错误（OnlyTrashed 无软删/互斥等）
	softMode         uint8       // 软删除模式：default / unscoped / onlyTrashed
	orders           []orderSpec // ORM 侧排序记录（Chunk 校验/keyset 用）
}

const (
	autoPreloadInherit int8 = iota
	autoPreloadOn
	autoPreloadOff
)

// maxPageSize 单页最大条数（Paginate/CursorPaginate 共用，防止大值拖慢数据库/耗尽内存）。
const maxPageSize = 100

// Query 开启类型化查询（自动追加 deleted_at IS NULL，文档 04 §2.5）。
func (r *Repository[T]) Query(ctx context.Context) *Builder[T] {
	database.CheckGuard(ctx, r.exec)
	qb := r.exec.Table(r.meta.table)
	switch r.queryLimitMode {
	case queryLimitRequire:
		qb.RequireQueryLimit()
	case queryLimitAllowMissing:
		qb.WithoutRequireQueryLimit() //nolint:staticcheck // 仓储选项内部委派到同名 Builder 逃生口，保留以兼容显式配置
	}
	if r.meta.deleted != "" {
		qb.ScopeWhere(r.meta.deleted, nil) // 受保护作用域：WhereOr/WhereOrGroup 无法绕过
	}
	tid, terr := r.bindTenantQuery(ctx, qb)
	return &Builder[T]{repo: r, qb: qb, tenantID: tid, tenantErr: terr}
}

// verifyTenant 终结前校验租户上下文（ADR-048）：构造期缺失/非法租户或
// 终结 ctx 与构造 ctx 租户不一致均 fail-closed，不执行 SQL。
func (b *Builder[T]) verifyTenant(ctx context.Context) error {
	if b.buildErr != nil {
		return b.buildErr
	}
	if b.tenantErr != nil {
		return b.tenantErr
	}
	if !b.repo.tenantScoped() {
		return nil
	}
	tid, err := b.repo.requireTenant(ctx)
	if err != nil {
		return err
	}
	if tid != b.tenantID {
		return errs.NewError("invalid_argument", "orm: 查询构造器租户与终结调用 ctx 租户不一致")
	}
	return nil
}

// Unscoped 关闭软删除过滤（文档 04 §2.5）。与 OnlyTrashed 互斥（延迟到终结前返回错误）。
func (b *Builder[T]) Unscoped() *Builder[T] {
	if b.buildErr != nil {
		return b
	}
	if b.softMode == softModeOnlyTrashed {
		b.buildErr = errs.NewError("invalid_argument", "orm: Unscoped 不能与 OnlyTrashed 同时使用")
		return b
	}
	b.softMode = softModeUnscoped
	if b.repo.meta.deleted != "" {
		b.qb.DropNullCond(b.repo.meta.deleted)
	}
	return b
}

func (b *Builder[T]) Where(col string, val any) *Builder[T]   { b.qb.Where(col, val); return b }
func (b *Builder[T]) WhereOr(col string, val any) *Builder[T] { b.qb.WhereOr(col, val); return b }

// ScopeWhere 添加强制作用域条件（与 database.QueryBuilder.ScopeWhere 同义）：
// 渲染在全部用户条件括号之外以 AND 组合，WhereOr 无法绕过；用于连接表等需要
// 额外租户隔离条件的场景（ADR-048）。主表租户列由 WithTenantColumn 自动注入。
func (b *Builder[T]) ScopeWhere(col string, val any) *Builder[T] {
	b.qb.ScopeWhere(col, val)
	return b
}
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
	b.orders = append(b.orders, orderSpec{col: col, dir: dir})
	return b
}
func (b *Builder[T]) Limit(n int) *Builder[T]     { b.qb.Limit(n); return b }
func (b *Builder[T]) Page(p, per int) *Builder[T] { b.qb.Page(p, per); return b }
func (b *Builder[T]) NoLimit() *Builder[T]        { b.qb.NoLimit(); return b }
func (b *Builder[T]) Field(cols ...string) *Builder[T] {
	b.customProjection = true
	b.fieldCols = append(b.fieldCols, cols...)
	b.qb.Field(cols...)
	return b
}

// R-13 条件分组/分组聚合/行锁透传（与 database.QueryBuilder 同名同义）。
func (b *Builder[T]) WhereGroup(fn func(*database.QueryBuilder)) *Builder[T] {
	b.qb.WhereGroup(fn)
	return b
}
func (b *Builder[T]) WhereOrGroup(fn func(*database.QueryBuilder)) *Builder[T] {
	b.qb.WhereOrGroup(fn)
	return b
}
func (b *Builder[T]) Distinct(cols ...string) *Builder[T] {
	b.customProjection = true
	b.qb.Distinct(cols...)
	return b
}
func (b *Builder[T]) GroupBy(cols ...string) *Builder[T] {
	b.customProjection = true
	b.qb.GroupBy(cols...)
	return b
}
func (b *Builder[T]) Having(col string, val any) *Builder[T] {
	b.customProjection = true
	b.qb.Having(col, val)
	return b
}
func (b *Builder[T]) HavingRaw(sql string, args ...any) *Builder[T] {
	b.customProjection = true
	b.qb.HavingRaw(sql, args...)
	return b
}
func (b *Builder[T]) ForUpdate() *Builder[T] { b.qb.ForUpdate(); return b }
func (b *Builder[T]) ForShare() *Builder[T]  { b.qb.ForShare(); return b }

// With 声明本次终结查询（Get/First/Paginate）后执行的命名预加载器（v1.7.15）。
// 名称须在 Repository 经 WithPreloader 注册；未注册名称在终结时返回 invalid_argument。
func (b *Builder[T]) With(names ...string) *Builder[T] {
	b.withs = append(b.withs, names...)
	return b
}

// Preload 选择本次终结查询要加载的声明式关系（ADR-046）；名称须经
// WithHasMany/WithHasOne/WithBelongsTo/WithManyToMany 注册。
func (b *Builder[T]) Preload(fields ...string) *Builder[T] {
	b.preloads = append(b.preloads, fields...)
	return b
}

// WithAutoPreload 为本次查询开启仓储已声明关系的自动预加载（覆盖仓储默认）。
func (b *Builder[T]) WithAutoPreload() *Builder[T] {
	b.autoMode = autoPreloadOn
	return b
}

// WithoutAutoPreload 为本次查询关闭自动关系预加载（覆盖仓储默认）。
func (b *Builder[T]) WithoutAutoPreload() *Builder[T] {
	b.autoMode = autoPreloadOff
	return b
}

// ---- 透传补齐（v1.4.0 B1，docs/04 §5.3「条件方法与 database 同名同义」）----

// Join/LeftJoin/RightJoin 连接（表名列名走 database 层标识符校验）。
// Join 后结果集多出的列由 mapRows 按列名匹配模型，未知列自动跳过——
// 不做隐式赋值（ADR-009 显式哲学）。
// 注意：Join 下 CursorPaginate/Chunk 必须显式 Field 指定主表列，否则返回
// invalid_argument（默认 SELECT * 的同名列会覆盖模型主键与游标；ADR-101）。
func (b *Builder[T]) Join(table string, ons ...database.JoinOn) *Builder[T] {
	b.customProjection = true
	b.hasJoin = true
	b.qb.Join(table, ons...)
	return b
}

func (b *Builder[T]) LeftJoin(table string, ons ...database.JoinOn) *Builder[T] {
	b.customProjection = true
	b.hasJoin = true
	b.qb.LeftJoin(table, ons...)
	return b
}

func (b *Builder[T]) RightJoin(table string, ons ...database.JoinOn) *Builder[T] {
	b.customProjection = true
	b.hasJoin = true
	b.qb.RightJoin(table, ons...)
	return b
}

// WhereRaw 原生条件：无占位符的纯静态片段允许空 args；含 ? 占位符时必须绑定且数量一致。
func (b *Builder[T]) WhereRaw(sql string, args ...any) *Builder[T] {
	b.qb.WhereRaw(sql, args...)
	return b
}

// JSON 路径/包含查询（SEC-001：path 白名单；PostgreSQL JSONB 语义）。
func (b *Builder[T]) WhereJSONPath(col, path, op string, val any) *Builder[T] {
	b.qb.WhereJSONPath(col, path, op, val)
	return b
}

// WhereJSONTextPath 与 WhereJSONPath 相同，但始终按文本比较（数字形态字符串按字典序）。
func (b *Builder[T]) WhereJSONTextPath(col, path, op, val string) *Builder[T] {
	b.qb.WhereJSONTextPath(col, path, op, val)
	return b
}

func (b *Builder[T]) OrJSONPath(col, path, op string, val any) *Builder[T] {
	b.qb.OrJSONPath(col, path, op, val)
	return b
}

// OrJSONTextPath WhereJSONTextPath 的 OR 变体。
func (b *Builder[T]) OrJSONTextPath(col, path, op, val string) *Builder[T] {
	b.qb.OrJSONTextPath(col, path, op, val)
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

// R-13/ADR-045：子查询条件与 CTE 透传（与 database.QueryBuilder 同名同义）。
func (b *Builder[T]) WhereInSubquery(col string, sub *database.QueryBuilder) *Builder[T] {
	b.qb.WhereInSubquery(col, sub)
	return b
}
func (b *Builder[T]) WhereNotInSubquery(col string, sub *database.QueryBuilder) *Builder[T] {
	b.qb.WhereNotInSubquery(col, sub)
	return b
}
func (b *Builder[T]) WhereExists(sub *database.QueryBuilder) *Builder[T] {
	b.qb.WhereExists(sub)
	return b
}
func (b *Builder[T]) WhereNotExists(sub *database.QueryBuilder) *Builder[T] {
	b.qb.WhereNotExists(sub)
	return b
}
func (b *Builder[T]) WhereColumn(col, op, otherCol string) *Builder[T] {
	b.qb.WhereColumn(col, op, otherCol)
	return b
}
func (b *Builder[T]) WithCTE(name string, sub *database.QueryBuilder) *Builder[T] {
	b.qb.With(name, sub)
	return b
}

// Upsert 写终结（database 层：PostgreSQL ON CONFLICT）。
// 列校验（updateCols ⊆ data）由 database 层负责；主键/软删列由调用方自律。
// Builder.Upsert 不触发模型事件钩子（与 ADR-037 锁定的 1.x 覆盖矩阵一致）。
// 部分唯一索引（如软删除唯一索引 deleted_at IS NULL）请使用 Builder.UpsertWithOptions
// 并经 database.WithConflictWhere 显式传入谓词（ADR-100）。
func (b *Builder[T]) Upsert(ctx context.Context, data map[string]any, conflictCols, updateCols []string) (int64, error) {
	return b.UpsertWithOptions(ctx, data, conflictCols, updateCols)
}

// UpsertWithOptions 与 Upsert 相同，透传 database 层 Upsert 选项（如
// database.WithConflictWhere("deleted_at IS NULL")）。ADR-100。
func (b *Builder[T]) UpsertWithOptions(ctx context.Context, data map[string]any, conflictCols, updateCols []string, opts ...database.UpsertOption) (int64, error) {
	if err := b.verifyTenant(ctx); err != nil {
		return 0, err
	}
	if b.repo.versionScoped() {
		return 0, errs.NewError("invalid_argument", "orm: 版本化仓储不支持 Builder.Upsert，请使用 UpdatePatch/UpdateChanged 或显式 database 层")
	}
	if b.repo.tenantScoped() {
		tid := b.tenantID
		col := b.repo.tenantCol
		hasTenantConflict := false
		for _, c := range conflictCols {
			if c == col {
				hasTenantConflict = true
				break
			}
		}
		if !hasTenantConflict {
			return 0, errs.NewError("invalid_argument",
				"orm: 租户隔离仓储 Upsert 的 conflictCols 必须包含租户列 "+col)
		}
		for _, c := range updateCols {
			if c == col {
				return 0, errs.NewError("invalid_argument", "orm: 禁止更新租户列 "+col)
			}
		}
		cp := make(map[string]any, len(data)+1)
		for k, v := range data {
			cp[k] = v
		}
		if v, ok := cp[col]; !ok || v == nil || v == "" {
			cp[col] = tid
		} else {
			s, ok := tenantValueString(v)
			if !ok || s != tid {
				return 0, tenantMismatchErr(col)
			}
			cp[col] = tid
		}
		data = cp
	}
	// Upsert 无 WHERE 子句：移除软删除默认 scope（保持既有 Upsert 语义），
	// 租户等显式 ScopeWhere 仍由 database 层 validateUpsertScopes 强校验。
	uq := b.qb.Clone()
	if b.repo.meta.deleted != "" {
		uq.DropNullCond(b.repo.meta.deleted)
	}
	return uq.UpsertWithOptions(ctx, data, conflictCols, updateCols, opts...)
}

// Increment/Decrement 原子增减（amount>0；空条件 panic——database 层守卫）。
// 注意：类型化层不校验列白名单（跨表 Join/聚合列场景），表级方法请自律。
func (b *Builder[T]) Increment(ctx context.Context, col string, amount int64) (int64, error) {
	if err := b.verifyTenant(ctx); err != nil {
		return 0, err
	}
	if b.repo.versionScoped() {
		return 0, errs.NewError("invalid_argument", "orm: 版本化仓储不支持 Builder.Increment，请使用带 ExpectVersion 的更新 API")
	}
	if b.repo.tenantScoped() && col == b.repo.tenantCol {
		return 0, errs.NewError("invalid_argument", "orm: 禁止调整租户列 "+b.repo.tenantCol)
	}
	return b.qb.Increment(ctx, col, amount)
}

func (b *Builder[T]) Decrement(ctx context.Context, col string, amount int64) (int64, error) {
	if err := b.verifyTenant(ctx); err != nil {
		return 0, err
	}
	if b.repo.versionScoped() {
		return 0, errs.NewError("invalid_argument", "orm: 版本化仓储不支持 Builder.Decrement，请使用带 ExpectVersion 的更新 API")
	}
	if b.repo.tenantScoped() && col == b.repo.tenantCol {
		return 0, errs.NewError("invalid_argument", "orm: 禁止调整租户列 "+b.repo.tenantCol)
	}
	return b.qb.Decrement(ctx, col, amount)
}

// Get 取多行。
func (b *Builder[T]) Get(ctx context.Context) ([]T, error) {
	if err := b.verifyTenant(ctx); err != nil {
		return nil, err
	}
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
		return nil, wrapDB(err)
	}
	plan, err := b.prepareLoadPlan()
	if err != nil {
		return nil, err
	}
	if err := b.executeLoadPlan(ctx, list, plan); err != nil {
		return nil, err
	}
	return list, nil
}

// First 取单行；未命中返回 errs.ErrNotFound。
func (b *Builder[T]) First(ctx context.Context) (*T, error) {
	if err := b.verifyTenant(ctx); err != nil {
		return nil, err
	}
	// 终结语义：单行。克隆后在副本上清历史分页并 Limit(1)，不污染原 Builder。
	qb := b.qb.Clone()
	qb.NoLimit()
	qb.Limit(1)
	sql, args, err := qb.SQL()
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
		// wrapDB 对已是 *errs.Error 的映射错误幂等透传（不吞上下文）
		return nil, wrapDB(err)
	}
	plan, err := b.prepareLoadPlan()
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, errs.ErrNotFound
	}
	if err := b.executeLoadPlan(ctx, list, plan); err != nil {
		return nil, err
	}
	return &list[0], nil
}

// Count 计数（忽略排序与分页）。
func (b *Builder[T]) Count(ctx context.Context) (int64, error) {
	if err := b.verifyTenant(ctx); err != nil {
		return 0, err
	}
	return b.qb.Count(ctx)
}

// Paginate 分页：count + data 两条 SQL，不保证同一快照强一致（文档 04 §6）。
// perPage 允许 1..100；超过上限返回 invalid_argument。
func (b *Builder[T]) Paginate(ctx context.Context, page, perPage int) (*paginate.Result[T], error) {
	if err := b.verifyTenant(ctx); err != nil {
		return nil, err
	}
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
	// 在克隆 Builder 上设置分页，不污染原 Builder。
	pb := b.clone()
	data, err := pb.Page(page, perPage).Get(ctx)
	if err != nil {
		return nil, err
	}
	return &paginate.Result[T]{Items: data, Total: total, Page: page, PerPage: perPage}, nil
}
