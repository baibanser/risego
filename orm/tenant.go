package orm

import (
	"context"
	"reflect"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/tenant"
)

// WithTenantColumn 声明仓储按租户列行级隔离（ADR-048）：col 为模型字段列名
// （string 或 tenant.ID 字段），读写自动绑定当前 ctx 租户；缺失/非法租户
// fail-closed 返回 unauthorized，跨租户写入/修改返回 forbidden。
func WithTenantColumn[T any](col string) RepositoryOption[T] {
	return func(o *modelOpts[T]) { o.tenantCol = col; o.tenantSet = true }
}

// WithTenant 等价于 WithTenantColumn[T](col)：不传 col 时使用默认租户列名 tenant_id；
// 传入多个列名时仅使用第一个（便捷选项，与 WithTenantColumn 等价）。
func WithTenant[T any](cols ...string) RepositoryOption[T] {
	col := "tenant_id"
	if len(cols) > 0 {
		col = cols[0]
	}
	return WithTenantColumn[T](col)
}

// WithTenantExempt 显式声明模型为全局/共享表（无租户隔离）；仅用于父仓储启用租户时
// 允许关系显式指向全局子表，不能与 WithTenantColumn 同时声明。
func WithTenantExempt[T any]() RepositoryOption[T] {
	return func(o *modelOpts[T]) { o.tenantExempt = true }
}

func resolveTenantColumn(m *metaData, col string) ([]int, error) {
	if col == "" {
		return nil, errs.NewError("invalid_argument", "orm: 租户列名不能为空")
	}
	if !validColumnIdent(col) {
		return nil, errs.NewError("invalid_argument", "orm: 租户列名非法: "+col)
	}
	idx, ok := m.colIndex[col]
	if !ok {
		return nil, errs.NewError("invalid_argument", "orm: 租户列 "+col+" 不存在于模型 "+m.typ.String())
	}
	if col == m.pkCol || col == m.deleted || col == m.created || col == m.updated {
		return nil, errs.NewError("invalid_argument", "orm: 租户列不能使用主键/软删除/时间戳列 "+col)
	}
	fv := fieldByIndex(reflect.New(m.typ).Elem(), idx)
	if !fv.IsValid() || fv.Kind() != reflect.String {
		return nil, errs.NewError("invalid_argument", "orm: 租户列 "+col+" 对应字段必须为 string 或 tenant.ID")
	}
	return idx, nil
}

func (r *Repository[T]) tenantScoped() bool { return r.tenantCol != "" }

func (r *Repository[T]) requireTenant(ctx context.Context) (string, error) {
	if !r.tenantScoped() {
		return "", nil
	}
	id, err := tenant.Require(ctx)
	if err != nil {
		return "", err
	}
	return string(id), nil
}

func tenantMismatchErr(col string) error {
	return errs.NewError("forbidden", "orm: 租户列 "+col+" 与当前租户不匹配", errs.WithStatus(403))
}

// bindTenantValue 把模型租户值绑定到当前租户：空值自动填充，非空不一致返回 forbidden。
func (r *Repository[T]) bindTenantValue(rv reflect.Value, tid string) error {
	f := fieldByIndex(rv, r.tenantIdx)
	if !f.IsValid() || !f.CanSet() || f.Kind() != reflect.String {
		return errs.NewError("internal_error", "orm: 租户列 "+r.tenantCol+" 字段不可写")
	}
	cur := f.String()
	if cur == "" {
		f.SetString(tid)
		return nil
	}
	if cur != tid {
		return tenantMismatchErr(r.tenantCol)
	}
	return nil
}

// verifyTenantValue 校验模型租户值严格等于当前租户（钩子执行后复验）。
func (r *Repository[T]) verifyTenantValue(rv reflect.Value, tid string) error {
	f := fieldByIndex(rv, r.tenantIdx)
	if !f.IsValid() || f.Kind() != reflect.String || f.String() != tid {
		return tenantMismatchErr(r.tenantCol)
	}
	return nil
}

func (r *Repository[T]) bindTenantQuery(ctx context.Context, qb *database.QueryBuilder) (string, error) {
	tid, err := r.requireTenant(ctx)
	if err != nil {
		return "", err
	}
	if r.tenantScoped() {
		// 限定主表名：连接多张含同名租户列的表时避免列名歧义（ADR-048）。
		qb.ScopeWhere(r.meta.table+"."+r.tenantCol, tid)
	}
	return tid, nil
}

// normalizeTenantArg 将 tenant.ID 命名类型参数归一为 string（pgx 文本编码兼容）。
func (r *Repository[T]) normalizeTenantArg(col string, v any) any {
	if r.tenantScoped() && col == r.tenantCol {
		if id, ok := v.(tenant.ID); ok {
			return string(id)
		}
	}
	return v
}

func tenantValueString(v any) (string, bool) {
	switch x := v.(type) {
	case string:
		return x, true
	case tenant.ID:
		return string(x), true
	case []byte:
		return string(x), true
	default:
		return "", false
	}
}
