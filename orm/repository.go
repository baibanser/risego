package orm

import (
	"context"
	"strings"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
)

// 查询范围覆盖模式（ADR-086）：默认继承底层 Builder（库默认严格）；
// 仓储选项后传入者生效。
const (
	queryLimitInherit int8 = iota
	queryLimitRequire
	queryLimitAllowMissing
)

type modelOpts[T any] struct {
	meta                  metaOptions
	hooks                 *Hooks[T]
	preloaders            map[string]Preloader[T]
	preloadersDup         string
	autoPreload           bool
	relationSpecs         []relationPreparer[T]
	tenantCol             string
	tenantSet             bool
	tenantExempt          bool
	versionCol            string
	versionSet            bool
	queryLimitMode        int8
	tp51Timestamps        bool // WithTP51Timestamps 已传入（ADR-078）
	timestampColsExplicit bool // WithTimestampColumns 已传入
	deletedColExplicit    bool // WithDeletedAtColumn 已传入
}

// RepositoryOption 仓储选项（ADR-004 列名覆盖、钩子注册）。
type RepositoryOption[T any] func(*modelOpts[T])

// WithTimestampColumns 覆盖默认 created_at/updated_at（ADR-004：TP 迁移场景）。
// 不能与 WithTP51Timestamps 在同一个 orm.New 中混用（构造期 panic，ADR-078）。
func WithTimestampColumns[T any](created, updated string) RepositoryOption[T] {
	return func(o *modelOpts[T]) {
		o.meta.createdCol, o.meta.updatedCol = created, updated
		o.timestampColsExplicit = true
	}
}

// WithDeletedAtColumn 覆盖默认 deleted_at（ADR-004）。
// 不能与 WithTP51Timestamps 在同一个 orm.New 中混用（构造期 panic，ADR-078）。
func WithDeletedAtColumn[T any](col string) RepositoryOption[T] {
	return func(o *modelOpts[T]) {
		o.meta.deletedCol = col
		o.deletedColExplicit = true
	}
}

// WithTP51Timestamps 是 TP5.1 时间戳列显式预设（ADR-078）：
// 等价于同时 WithTimestampColumns("create_time", "update_time") 与
// WithDeletedAtColumn("delete_time")；默认列名仍为 created_at/updated_at/deleted_at，
// 无全局配置。事务内重绑同一仓储用 repo.WithExecutor(tx)（自动继承全部选项，无需重复传参）；
// 关联 Preload 时，未显式指定列名的子仓储会继承父仓储的非默认时间戳/软删除列名（子仓储已显式
// 指定的列名保持不变）；与显式 WithTimestampColumns/WithDeletedAtColumn 混用在构造期 panic
// （列出冲突选项）；重复传入本预设幂等。
func WithTP51Timestamps[T any]() RepositoryOption[T] {
	return func(o *modelOpts[T]) {
		o.tp51Timestamps = true
		o.meta.createdCol = "create_time"
		o.meta.updatedCol = "update_time"
		o.meta.deletedCol = "delete_time"
	}
}

// WithHooks 注册模型事件钩子。
func WithHooks[T any](h *Hooks[T]) RepositoryOption[T] {
	return func(o *modelOpts[T]) { o.hooks = h }
}

// WithUUIDPK 声明模型主键为 UUID 字符串（ADR-011，v1.1.2）：
// 模型须内嵌 orm.UUIDModel（ID string）；DB 端 DEFAULT gen_random_uuid() 生成。
// CursorPaginate 与关联加载需使用 UUID/string 键语义（见 ADR-011/ADR-046）。
func WithUUIDPK[T any]() RepositoryOption[T] {
	return func(o *modelOpts[T]) { o.meta.uuidPK = true }
}

// WithRequireQueryLimit 显式要求仓储查询严格范围模式（ADR-058/086，默认行为）：
// 未显式声明 Limit/Page/NoLimit 的读查询在 SQL 构建期返回 invalid_argument。
// 可覆盖同一 orm.New 中先传入的 WithoutRequireQueryLimit；同选项后传入者生效。
func WithRequireQueryLimit[T any]() RepositoryOption[T] {
	return func(o *modelOpts[T]) { o.queryLimitMode = queryLimitRequire }
}

// WithoutRequireQueryLimit 兼容逃生口（ADR-086）：该仓储的顶层读查询未声明
// Limit/Page/NoLimit 时恢复 1.x 的 LIMIT 0 安全空集（不生成无 LIMIT 查询；
// 明确不限行数请用 NoLimit()）。嵌入子查询/CTE/UNION 分支不放宽；与
// WithRequireQueryLimit 在同一个 orm.New 中按传入顺序后写者生效。
//
// Deprecated: 名称易被误读为“取消行数限制”，实际只恢复 LIMIT 0 空集；显式不限行请使用 Builder.NoLimit()，常规查询请使用 Limit/Page（严格范围默认已启用）。
func WithoutRequireQueryLimit[T any]() RepositoryOption[T] {
	return func(o *modelOpts[T]) { o.queryLimitMode = queryLimitAllowMissing }
}

// Asc/Desc 排序方向（委托 database 枚举，禁止字符串拼接）。
var (
	Asc  = database.Asc
	Desc = database.Desc
)

// Repository 泛型仓储（文档 04 §5）：绑定 Executor，传 tx 即走事务（D10）。
type Repository[T any] struct {
	exec           database.Executor
	meta           *metaData
	hooks          *Hooks[T]
	preloaders     map[string]Preloader[T]
	autoPreload    bool
	relations      []*relation[T]
	relationByName map[string]*relation[T]
	tenantCol      string
	tenantIdx      []int
	tenantExempt   bool
	versionCol     string
	versionIdx     []int
	queryLimitMode int8

	// opts 与显式列标记供 WithExecutor 与关联时间戳列继承使用（只读，构造后不变）。
	opts                  []RepositoryOption[T]
	timestampColsExplicit bool
	deletedColExplicit    bool
	tp51Timestamps        bool
}

// New 构造仓储。模型元数据首次解析并缓存（D06：反射仅此处）。
// 主键缺失/float 字段（D18）在构造期 panic——程序员错误尽早暴露。
func New[T any](exec database.Executor, opts ...RepositoryOption[T]) *Repository[T] {
	o := modelOpts[T]{}
	for _, f := range opts {
		f(&o)
	}
	if o.tp51Timestamps && (o.timestampColsExplicit || o.deletedColExplicit) {
		var conflicts []string
		if o.timestampColsExplicit {
			conflicts = append(conflicts, "WithTimestampColumns")
		}
		if o.deletedColExplicit {
			conflicts = append(conflicts, "WithDeletedAtColumn")
		}
		panic(errs.NewError("invalid_argument",
			"orm: 配置冲突：WithTP51Timestamps 不能与 "+strings.Join(conflicts, "、")+" 同时使用"))
	}
	meta, err := parseMeta[T](o.meta)
	if err != nil {
		panic(err)
	}
	hooks := o.hooks
	if hooks == nil {
		hooks = &Hooks[T]{}
	}
	if o.preloadersDup != "" {
		panic(errs.NewError("invalid_argument", "orm: WithPreloader 名称重复注册: "+o.preloadersDup))
	}
	for name, fn := range o.preloaders {
		if name == "" || fn == nil {
			panic(errs.NewError("invalid_argument", "orm: WithPreloader 需要非空名称与非 nil 函数"))
		}
	}
	if o.tenantSet && o.tenantExempt {
		panic(errs.NewError("invalid_argument", "orm: WithTenantColumn 与 WithTenantExempt 不能同时声明"))
	}
	var tenantIdx []int
	if o.tenantSet {
		idx, terr := resolveTenantColumn(meta, o.tenantCol)
		if terr != nil {
			panic(terr)
		}
		tenantIdx = idx
	}
	var versionIdx []int
	if o.versionSet {
		idx, verr := resolveVersionColumn(meta, o.versionCol, o.tenantCol)
		if verr != nil {
			panic(verr)
		}
		versionIdx = idx
	}
	repo := &Repository[T]{
		exec: exec, meta: meta, hooks: hooks, preloaders: o.preloaders,
		autoPreload: o.autoPreload, relationByName: map[string]*relation[T]{},
		tenantCol: o.tenantCol, tenantIdx: tenantIdx, tenantExempt: o.tenantExempt,
		versionCol: o.versionCol, versionIdx: versionIdx,
		queryLimitMode:        o.queryLimitMode,
		opts:                  append([]RepositoryOption[T](nil), opts...),
		timestampColsExplicit: o.timestampColsExplicit,
		deletedColExplicit:    o.deletedColExplicit,
		tp51Timestamps:        o.tp51Timestamps,
	}
	for _, prep := range o.relationSpecs {
		rel, rerr := prep(repo)
		if rerr != nil {
			panic(rerr)
		}
		if _, dup := repo.relationByName[rel.field]; dup {
			panic(errs.NewError("invalid_argument", "orm: 关系字段重复注册: "+rel.field))
		}
		repo.relations = append(repo.relations, rel)
		repo.relationByName[rel.field] = rel
	}
	return repo
}

// Table 模型表名（D20）。
func (r *Repository[T]) Table() string { return r.meta.table }

// WithExecutor 在保留当前仓储全部 RepositoryOption（含 WithTP51Timestamps、
// WithTimestampColumns、WithUUIDPK、租户、版本列、Hooks、关联声明等）的前提下，
// 返回绑定到新 Executor（如事务 *database.Tx）的仓储实例，避免事务内用 orm.New
// 重建时漏传列名/主键等选项。原仓储实例不被修改，仍可在事务外继续使用。
// 新实例与原实例共享同一 Hooks 容器，因此构造后通过 repo.Hooks() 运行时注册的
// 钩子在事务实例上同样生效。
func (r *Repository[T]) WithExecutor(exec database.Executor) *Repository[T] {
	if r == nil {
		return nil
	}
	nr := New[T](exec, r.opts...)
	// 复用原实例的 Hooks 容器：WithHooks 选项已由 opts 重放，且运行时经
	// repo.Hooks().BeforeCreate(...) 等方式注册的钩子只存在于 r.hooks。
	// Hooks 内部加锁，允许事务实例与原实例并发读取共享。
	nr.hooks = r.hooks
	return nr
}

// Hooks 返回钩子容器（注册方法内部加锁，支持启动期与运行期安全注册）。
func (r *Repository[T]) Hooks() *Hooks[T] {
	return r.hooks
}

// qIdent 标识符引号（PostgreSQL 双引号）。
// 说明（ADR-052）：模型/选项标识符在 orm.New 构造期已完成白名单校验，
// 此处的 panic 仅属于绕过构造校验的不可达程序员错误边界，不改为运行时 error。
func (r *Repository[T]) qIdent(name string) string {
	q, err := database.QuoteIdent(name)
	if err != nil {
		// 白名单校验失败的标识符属程序员错误（表名/列名来自模型定义）
		panic(err)
	}
	return q
}

// ph PostgreSQL 占位符（$n）。
func (r *Repository[T]) ph(n int) string {
	return "$" + itoa(n)
}

// qualifiedColumn 返回主表限定列名（table.column；schema.table 时为 schema.table.column），
// 用于 Join 场景下消除主键列歧义（与租户 scope 的限定方式一致）。
func (r *Repository[T]) qualifiedColumn(col string) string {
	if r.meta.table == "" {
		return col
	}
	return r.meta.table + "." + col
}

// queryRows / execSQL 统一执行入口（v1.7.5）：对实现 database.ObservedExecutor
// 的 *database.DB/*database.Tx 走观测路径（DB 指标 + 慢 SQL 日志），否则回退通用 Executor。
func (r *Repository[T]) queryRows(ctx context.Context, sqlStr string, args ...any) (database.Rows, error) {
	if t := nplusOneFromContext(ctx); t != nil {
		t.recordQuery(r.meta.table, sqlStr, len(args))
	}
	if oe, ok := r.exec.(database.ObservedExecutor); ok {
		return oe.QueryObserved(ctx, r.meta.table, sqlStr, args...)
	}
	return r.exec.Query(ctx, sqlStr, args...)
}

// queryNoAuto 内部批量加载用：绕过子仓储自动关系预加载，避免递归/级联。
func (r *Repository[T]) queryNoAuto(ctx context.Context) *Builder[T] {
	b := r.Query(ctx)
	b.autoMode = autoPreloadOff
	return b
}

// withExecDisabledAuto 为关系加载复制子仓储并重绑到父执行器（同一 tx/DB），
// 同时禁用其自动关系与已声明关系以避免递归加载。
func (r *Repository[T]) withExecDisabledAuto(exec database.Executor) *Repository[T] {
	if r == nil {
		return nil
	}
	cp := *r
	cp.exec = exec
	cp.autoPreload = false
	cp.relations = nil
	cp.relationByName = nil
	return &cp
}

func (r *Repository[T]) execSQL(ctx context.Context, sqlStr string, args ...any) (database.Result, error) {
	if oe, ok := r.exec.(database.ObservedExecutor); ok {
		return oe.ExecObserved(ctx, r.meta.table, sqlStr, args...)
	}
	return r.exec.Exec(ctx, sqlStr, args...)
}

// Find 主键查询；未命中返回 errs.ErrNotFound（文档 04 §5.2，ADR-001）。
func (r *Repository[T]) Find(ctx context.Context, id any) (*T, error) {
	return r.Query(ctx).Where(r.meta.pkCol, id).First(ctx)
}
