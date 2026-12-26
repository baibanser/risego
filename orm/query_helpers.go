package orm

import (
	"context"
	"fmt"
	"reflect"
	"strings"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
)

const (
	softModeDefault uint8 = iota
	softModeUnscoped
	softModeOnlyTrashed
)

type orderSpec struct {
	col string
	dir database.Direction
}

// clone 返回 Builder 的独立副本（深拷贝 QueryBuilder 与可追加切片），供 Chunk/终结方法复用。
func (b *Builder[T]) clone() *Builder[T] {
	if b == nil {
		return nil
	}
	nb := *b
	if b.qb != nil {
		nb.qb = b.qb.Clone()
	}
	nb.withs = append([]string(nil), b.withs...)
	nb.preloads = append([]string(nil), b.preloads...)
	nb.fieldCols = append([]string(nil), b.fieldCols...)
	nb.orders = append([]orderSpec(nil), b.orders...)
	return &nb
}

// Scope 是可复用的类型化查询范围函数（普通 Go 函数，无反射/标签扫描；ADR-077）。
type Scope[T any] func(*Builder[T])

// Scope 按传入顺序应用查询范围函数；nil scope 忽略（不破坏其他 scope）。
// scope 添加的条件仍受租户/软删除约束保护，不改变 Builder 既有语义。
func (b *Builder[T]) Scope(scopes ...Scope[T]) *Builder[T] {
	for _, s := range scopes {
		if s == nil {
			continue
		}
		s(b)
	}
	return b
}

// OnlyTrashed 将默认软删除过滤 deleted_at IS NULL 替换为 deleted_at IS NOT NULL（受保护
// scope 层，WhereOr 无法绕过）；仅软删除模型有效，且与 Unscoped 互斥（终结前返回 invalid_argument）。
func (b *Builder[T]) OnlyTrashed() *Builder[T] {
	if b.buildErr != nil {
		return b
	}
	if b.repo.meta.deleted == "" {
		b.buildErr = errs.NewError("invalid_argument", "orm: 模型无软删除列，OnlyTrashed 不可用")
		return b
	}
	if b.softMode == softModeUnscoped {
		b.buildErr = errs.NewError("invalid_argument", "orm: OnlyTrashed 不能与 Unscoped 同时使用")
		return b
	}
	if b.softMode == softModeOnlyTrashed {
		return b
	}
	b.qb.DropNullCond(b.repo.meta.deleted)
	b.qb.ScopeWhereCompare(b.repo.meta.deleted, "<>", nil)
	b.softMode = softModeOnlyTrashed
	return b
}

// Value 取首行单列；未命中返回 errs.ErrNotFound；严格范围按 First 同样放行（仅取 1 行）。
// 不能与显式 Field 投影混用（二者语义不同：Field 是选列 SQL，Value/Column 是提取单列结果）。
func (b *Builder[T]) Value(ctx context.Context, col string) (any, error) {
	if err := b.verifyTenant(ctx); err != nil {
		return nil, err
	}
	if len(b.fieldCols) > 0 {
		return nil, errs.NewError("invalid_argument", "orm: Value 不能与 Field 显式选列混用")
	}
	qb := b.qb.Clone()
	qb.Field(col)
	qb.NoLimit()
	qb.Limit(1)
	sqlStr, args, err := qb.SQL()
	if err != nil {
		return nil, err
	}
	rows, err := b.repo.queryRows(ctx, sqlStr, args...)
	if err != nil {
		return nil, wrapDB(err)
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return nil, wrapDB(err)
		}
		return nil, errs.ErrNotFound
	}
	vals, err := rows.Values()
	if err != nil {
		return nil, wrapDB(err)
	}
	if len(vals) == 0 {
		return nil, errs.ErrNotFound
	}
	return vals[0], nil
}

// Column 取多行单列；默认严格范围下必须显式声明 Limit/Page/NoLimit，缺失时由
// 数据库层返回 invalid_argument（0 SQL）；仅显式兼容逃生口（WithoutRequireQueryLimit）
// 下才恢复默认 LIMIT 0 安全空集；空结果返回非 nil 空切片。
// 不能与显式 Field 投影混用。
func (b *Builder[T]) Column(ctx context.Context, col string) ([]any, error) {
	if err := b.verifyTenant(ctx); err != nil {
		return nil, err
	}
	if len(b.fieldCols) > 0 {
		return nil, errs.NewError("invalid_argument", "orm: Column 不能与 Field 显式选列混用")
	}
	qb := b.qb.Clone()
	qb.Field(col)
	sqlStr, args, err := qb.SQL()
	if err != nil {
		return nil, err
	}
	rows, err := b.repo.queryRows(ctx, sqlStr, args...)
	if err != nil {
		return nil, wrapDB(err)
	}
	defer rows.Close()
	out := make([]any, 0)
	for rows.Next() {
		vals, err := rows.Values()
		if err != nil {
			return nil, wrapDB(err)
		}
		if len(vals) == 0 {
			return nil, errs.NewError("internal_error", "orm: Column 行结果为空")
		}
		out = append(out, vals[0])
	}
	if err := rows.Err(); err != nil {
		return nil, wrapDB(err)
	}
	return out, nil
}

// Chunk 按主键 keyset 分块读取（显式起始查询提供范围，严格模式可用；不得与 Limit/Page/NoLimit
// 混用）。默认主键升序，显式排序初版仅允许主键单列 Asc/Desc；fn 返回错误立即停止并传播。
// Join 下必须显式 Field 指定主表列（避免 SELECT * 同名列覆盖主键与游标），否则 invalid_argument；
// 不承诺跨块事务快照一致；每块执行既有映射与预加载计划。
func (b *Builder[T]) Chunk(ctx context.Context, size int, fn func([]T) error) error {
	if err := b.verifyTenant(ctx); err != nil {
		return err
	}
	if size <= 0 {
		return errs.NewError("invalid_argument", "orm: Chunk size 必须 > 0")
	}
	if fn == nil {
		return errs.NewError("invalid_argument", "orm: Chunk fn 不能为 nil")
	}
	if b.qb.HasExplicitLimit() {
		return errs.NewError("invalid_argument", "orm: Chunk 不能与 Limit/Page/NoLimit 混用")
	}
	if b.hasJoin && len(b.fieldCols) == 0 {
		return errs.NewError("invalid_argument",
			"orm: Join 下 Chunk 必须显式 Field 主表列（避免 SELECT * 同名列覆盖主键与游标）")
	}
	pkCol := b.repo.meta.pkCol
	if len(b.fieldCols) > 0 && !b.fieldIncludes(pkCol) {
		return errs.NewError("invalid_argument", "orm: Chunk 的 Field 选列必须包含主键列 "+pkCol)
	}
	dir := database.Asc
	if len(b.orders) > 0 {
		if len(b.orders) != 1 {
			return errs.NewError("invalid_argument", "orm: Chunk 显式排序只允许主键单列")
		}
		o := b.orders[0]
		if lastPathSegment(o.col) != pkCol {
			return errs.NewError("invalid_argument", "orm: Chunk 显式排序仅支持主键列 "+pkCol+"，得到 "+o.col)
		}
		if o.dir != database.Asc && o.dir != database.Desc {
			return errs.NewError("invalid_argument", "orm: Chunk 排序方向仅允许 Asc/Desc")
		}
		dir = o.dir
	}
	plan, err := b.prepareLoadPlan()
	if err != nil {
		return err
	}
	pkRef := b.repo.qualifiedColumn(pkCol)
	var lastPK any
	haveLast := false
	for {
		qb := b.qb.Clone()
		qb.ResetOrderBy()
		qb.OrderBy(pkRef, dir)
		if haveLast {
			op := ">"
			if dir == database.Desc {
				op = "<"
			}
			qb.ScopeWhereCompare(pkRef, op, lastPK)
		}
		qb.NoLimit()
		qb.Limit(size)
		sqlStr, args, err := qb.SQL()
		if err != nil {
			return err
		}
		rows, err := b.repo.queryRows(ctx, sqlStr, args...)
		if err != nil {
			return wrapDB(err)
		}
		chunk, mapErr := func() ([]T, error) {
			defer rows.Close()
			return mapRows[T](rows, b.repo.meta)
		}()
		if mapErr != nil {
			return mapErr
		}
		if len(chunk) == 0 {
			return nil
		}
		lastPK, err = b.chunkLastPK(chunk)
		if err != nil {
			return err
		}
		if err := b.executeLoadPlan(ctx, chunk, plan); err != nil {
			return err
		}
		if err := fn(chunk); err != nil {
			return err
		}
		if len(chunk) < size {
			return nil
		}
		haveLast = true
	}
}

// idLookupKey 将主键值/查询参数归一为 map 键（与 SQL 值比较一致的常见标量形态）：
// []byte 转字符串；UUID 主键统一小写（PostgreSQL uuid 比较大小写无关；ADR-101）。
func (r *Repository[T]) idLookupKey(v any) string {
	if v == nil {
		return "<nil>"
	}
	if b, ok := v.([]byte); ok {
		v = string(b)
	}
	key := fmt.Sprint(v)
	if r != nil && r.meta.uuidPK {
		key = strings.ToLower(key)
	}
	return key
}

// prefetchByIDs 批量加载存在的主键行（WhereIn 分块），用于钩子批量更新/删除
// 将 N 次逐行 SELECT 合并为按主键批量读取（保留非事务部分写入语义）。
func (r *Repository[T]) prefetchByIDs(ctx context.Context, ids []any) (map[string]*T, error) {
	out := make(map[string]*T, len(ids))
	const chunkSize = maxBatchIDs
	for start := 0; start < len(ids); start += chunkSize {
		end := min(start+chunkSize, len(ids))
		chunk := ids[start:end]
		items, err := r.Query(ctx).WhereIn(r.meta.pkCol, chunk...).NoLimit().Get(ctx)
		if err != nil {
			return nil, err
		}
		for i := range items {
			lv := deref(reflect.ValueOf(&items[i]))
			f := fieldByIndex(lv, r.meta.pkIndex)
			if !f.IsValid() {
				continue
			}
			out[r.idLookupKey(f.Interface())] = &items[i]
		}
	}
	return out, nil
}

func (b *Builder[T]) fieldIncludes(col string) bool {
	for _, spec := range b.fieldCols {
		if lastPathSegment(spec) == col {
			return true
		}
	}
	return false
}

func lastPathSegment(col string) string {
	col = strings.TrimSpace(col)
	if i := strings.LastIndexByte(col, '.'); i >= 0 {
		return strings.TrimSpace(col[i+1:])
	}
	return col
}

func (b *Builder[T]) chunkLastPK(chunk []T) (any, error) {
	if len(chunk) == 0 {
		return nil, errs.NewError("internal_error", "orm: Chunk 空块无主键")
	}
	lv := deref(reflect.ValueOf(&chunk[len(chunk)-1]))
	f := fieldByIndex(lv, b.repo.meta.pkIndex)
	if !f.IsValid() || !f.CanInterface() {
		return nil, errs.NewError("internal_error", "orm: 无法读取 Chunk 主键")
	}
	return f.Interface(), nil
}
