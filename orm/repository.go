package orm

import (
	"context"
	"crypto/rand"
	"fmt"
	"github.com/baibanser/risego/database"
	"github.com/baibanser/risego/errs"
)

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
	hooks := o.hooks
	if hooks == nil {
		hooks = &Hooks[T]{}
	}
	d := database.DialectPostgres
	if dl, ok := exec.(database.Dialecter); ok {
		d = dl.Dialect()
	}
	return &Repository[T]{exec: exec, meta: meta, hooks: hooks, dialect: d}
}

// Table 模型表名（D20）。
func (r *Repository[T]) Table() string { return r.meta.table }

// Hooks 返回钩子容器（注册方法内部加锁，支持启动期与运行期安全注册）。
func (r *Repository[T]) Hooks() *Hooks[T] {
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

// queryRows / execSQL 统一执行入口（v1.7.5）：对实现 database.ObservedExecutor
// 的 *database.DB/*database.Tx 走观测路径（DB 指标 + 慢 SQL 日志），否则回退通用 Executor。
func (r *Repository[T]) queryRows(ctx context.Context, sqlStr string, args ...any) (database.Rows, error) {
	if oe, ok := r.exec.(database.ObservedExecutor); ok {
		return oe.QueryObserved(ctx, r.meta.table, sqlStr, args...)
	}
	return r.exec.Query(ctx, sqlStr, args...)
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
