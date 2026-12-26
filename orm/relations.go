package orm

import (
	"context"
	"fmt"
	"reflect"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
)

type relationKind int

const (
	relationHasMany relationKind = iota
	relationHasOne
	relationBelongsTo
	relationManyToMany
)

// relationPreparer 在 orm.New 中把选项声明转换为已校验的仓储关系。
type relationPreparer[T any] func(*Repository[T]) (*relation[T], error)

// relation 构造期校验并解析字段索引后的声明式关系加载器。
type relation[T any] struct {
	field    string
	fieldIdx []int
	load     func(ctx context.Context, parents []T) error
}

// WithHasMany 声明 HasMany 关系（R-13/ADR-046）：
// field 为父模型导出字段（必须 db:"-" 且精确类型 []C），parentKeyField 为父模型键字段
// （有符号整数或 string），childFKCol 为子模型外键列，child 为子仓储。
// 子查询在加载时重绑父执行器（同一事务），无匹配时字段设为空非 nil 切片。
func WithHasMany[T, C any](field, parentKeyField, childFKCol string, child *Repository[C]) RepositoryOption[T] {
	return func(o *modelOpts[T]) {
		o.relationSpecs = append(o.relationSpecs, func(repo *Repository[T]) (*relation[T], error) {
			return prepareHasMany[T, C](repo, field, parentKeyField, childFKCol, child)
		})
	}
}

// WithHasOne 声明 HasOne 关系（父持相关键，查询形态与 BelongsTo 相同，取首条）。
// field 精确类型 *C；parentFKField 为父模型字段（有符号整数或 string），
// relatedKeyCol 为子模型列名。
func WithHasOne[T, C any](field, parentFKField, relatedKeyCol string, related *Repository[C]) RepositoryOption[T] {
	return func(o *modelOpts[T]) {
		o.relationSpecs = append(o.relationSpecs, func(repo *Repository[T]) (*relation[T], error) {
			return preparePointerRelation[T, C](repo, relationHasOne, field, parentFKField, relatedKeyCol, related)
		})
	}
}

// WithBelongsTo 声明 BelongsTo 关系（父持外键，子表按 relatedKeyCol 批量查询）。
// field 精确类型 *C；parentFKField 为父模型外键字段（有符号整数或 string），
// relatedKeyCol 为子模型列名。
func WithBelongsTo[T, C any](field, parentFKField, relatedKeyCol string, related *Repository[C]) RepositoryOption[T] {
	return func(o *modelOpts[T]) {
		o.relationSpecs = append(o.relationSpecs, func(repo *Repository[T]) (*relation[T], error) {
			return preparePointerRelation[T, C](repo, relationBelongsTo, field, parentFKField, relatedKeyCol, related)
		})
	}
}

// manyToManyConfig 收集多对多关系的显式中间表租户策略。
type manyToManyConfig struct {
	joinTenantCol string
	joinTenantSet bool
	globalJoin    bool
}

func registerManyToMany[T, C any](field, parentKeyField, joinTable, joinParentCol, joinChildCol string, child *Repository[C], cfg manyToManyConfig) RepositoryOption[T] {
	return func(o *modelOpts[T]) {
		o.relationSpecs = append(o.relationSpecs, func(repo *Repository[T]) (*relation[T], error) {
			return prepareManyToMany[T, C](repo, field, parentKeyField, joinTable, joinParentCol, joinChildCol, child, cfg)
		})
	}
}

// WithManyToMany 声明 ManyToMany 关系（经中间表批量加载，按子表主键查询并去重）。
// field 精确类型 []C；parentKeyField 为父模型键字段；joinTable/joinParentCol/joinChildCol
// 为中间表及列名；child 为子仓储（主键列作为子键）。
// 父仓储启用租户时必须改用 WithTenantManyToMany（声明中间表租户列）或
// WithGlobalManyToMany（显式全局关联表），否则构造期 fail-closed，见 ADR-059。
func WithManyToMany[T, C any](field, parentKeyField, joinTable, joinParentCol, joinChildCol string, child *Repository[C]) RepositoryOption[T] {
	return registerManyToMany[T, C](field, parentKeyField, joinTable, joinParentCol, joinChildCol, child, manyToManyConfig{})
}

// WithTenantManyToMany 声明带中间表租户过滤的 ManyToMany 关系（ADR-059）：
// joinTenantCol 为中间表租户列，加载时按当前租户过滤关联链接；其余参数同 WithManyToMany。
func WithTenantManyToMany[T, C any](field, parentKeyField, joinTable, joinParentCol, joinChildCol, joinTenantCol string, child *Repository[C]) RepositoryOption[T] {
	return registerManyToMany[T, C](field, parentKeyField, joinTable, joinParentCol, joinChildCol, child,
		manyToManyConfig{joinTenantCol: joinTenantCol, joinTenantSet: true})
}

// WithGlobalManyToMany 声明中间表为跨租户全局关联表的 ManyToMany 关系（ADR-059）；
// 仅在业务确认中间表不含租户边界时显式使用，其余参数同 WithManyToMany。
func WithGlobalManyToMany[T, C any](field, parentKeyField, joinTable, joinParentCol, joinChildCol string, child *Repository[C]) RepositoryOption[T] {
	return registerManyToMany[T, C](field, parentKeyField, joinTable, joinParentCol, joinChildCol, child,
		manyToManyConfig{globalJoin: true})
}

// WithAutoPreload 开启仓储级自动关系预加载（默认关闭）；仍可被
// Builder.WithoutAutoPreload 覆盖。自动预加载仅执行声明的直接关系一层。
func WithAutoPreload[T any]() RepositoryOption[T] {
	return func(o *modelOpts[T]) { o.autoPreload = true }
}

func relationErr(field, msg string) error {
	return errs.NewError("invalid_argument", fmt.Sprintf("orm: 关系字段 %q %s", field, msg))
}

// validateRelationTenant 构造期 fail-closed：父仓储启用租户列时，子仓储必须显式启用
// 租户列或声明 WithTenantExempt 全局表例外，避免关系加载静默绕过租户边界（ADR-059）。
func validateRelationTenant[T, C any](repo *Repository[T], field string, child *Repository[C]) error {
	if !repo.tenantScoped() || child.tenantScoped() || child.tenantExempt {
		return nil
	}
	return relationErr(field, "父仓储已启用租户列，子仓储必须使用 WithTenantColumn 或显式 WithTenantExempt")
}

func validateRelationModel[T, C any](repo *Repository[T], field string, child *Repository[C], parentKey string, many bool) (idx []int, useString bool, err error) {
	if repo == nil || repo.meta == nil {
		return nil, false, relationErr(field, "父仓储未初始化")
	}
	if child == nil || child.meta == nil {
		return nil, false, relationErr(field, "子仓储不能为 nil")
	}
	if field == "" {
		return nil, false, errs.NewError("invalid_argument", "orm: 关系字段名不能为空")
	}
	pt := reflect.TypeOf(*new(T))
	sf, ok := pt.FieldByName(field)
	if !ok || !sf.IsExported() {
		return nil, false, relationErr(field, "不存在或未导出")
	}
	if sf.Tag.Get("db") != "-" {
		return nil, false, relationErr(field, `必须标记 db:"-"（避免被当作数据库列映射）`)
	}
	ct := reflect.TypeOf(*new(C))
	want := reflect.PointerTo(ct)
	if many {
		want = reflect.SliceOf(ct)
	}
	if sf.Type != want {
		return nil, false, relationErr(field, fmt.Sprintf("类型应为 %s（实际 %s）", want, sf.Type))
	}
	useString, err = validateRelationKey[T](parentKey)
	if err != nil {
		return nil, false, err
	}
	return sf.Index, useString, nil
}

func validateRelationKey[T any](name string) (bool, error) {
	if name == "" {
		return false, errs.NewError("invalid_argument", "orm: 关系父键字段不能为空")
	}
	t := reflect.TypeOf(*new(T))
	sf, ok := t.FieldByName(name)
	if !ok || !sf.IsExported() {
		return false, errs.NewError("invalid_argument", fmt.Sprintf("orm: 关系父键字段 %q 不存在或未导出", name))
	}
	switch sf.Type.Kind() {
	case reflect.String:
		return true, nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return false, nil
	default:
		return false, errs.NewError("invalid_argument",
			fmt.Sprintf("orm: 关系父键字段 %q 类型 %s 不受支持（仅支持有符号整数或 string）", name, sf.Type))
	}
}

func validateChildColumn[C any](child *Repository[C], col, role string) error {
	if col == "" {
		return errs.NewError("invalid_argument", "orm: 关系"+role+"列名不能为空")
	}
	if child == nil || child.meta == nil {
		return errs.NewError("invalid_argument", "orm: 关系子仓储不能为 nil")
	}
	if _, ok := child.meta.colIndex[col]; !ok {
		return errs.NewError("invalid_argument",
			fmt.Sprintf("orm: 关系子模型 %s 缺少%s列 %q 的字段映射", child.meta.typ, role, col))
	}
	return nil
}

func prepareHasMany[T, C any](repo *Repository[T], field, parentKey, childFK string, child *Repository[C]) (*relation[T], error) {
	idx, useString, err := validateRelationModel[T, C](repo, field, child, parentKey, true)
	if err != nil {
		return nil, err
	}
	if err := validateRelationTenant(repo, field, child); err != nil {
		return nil, err
	}
	if err := validateChildColumn(child, childFK, "外键"); err != nil {
		return nil, err
	}
	load := func(ctx context.Context, parents []T) error {
		if len(parents) == 0 {
			return nil
		}
		cc := inheritRelationTimestamps(repo, child.withExecDisabledAuto(repo.exec))
		if useString {
			many, err := LoadHasManyStr[T, C](ctx, cc, parents, parentKey, childFK)
			if err != nil {
				return err
			}
			parentIdx, pErr := parentKeyIndex[T](parentKey, "HasMany 父键")
			if pErr != nil {
				return pErr
			}
			for i := range parents {
				k, kerr := keyAt[string](fieldByIndex(deref(reflect.ValueOf(&parents[i])), parentIdx), parentKey, "HasMany 父键")
				if kerr != nil {
					return kerr
				}
				list := many[k]
				if list == nil {
					list = []C{}
				}
				if err := setRelationSlice[T, C](parents, i, idx, list); err != nil {
					return err
				}
			}
			return nil
		}
		many, err := LoadHasMany[T, C](ctx, cc, parents, parentKey, childFK)
		if err != nil {
			return err
		}
		parentIdx, pErr := parentKeyIndex[T](parentKey, "HasMany 父键")
		if pErr != nil {
			return pErr
		}
		for i := range parents {
			k, kerr := keyAt[int64](fieldByIndex(deref(reflect.ValueOf(&parents[i])), parentIdx), parentKey, "HasMany 父键")
			if kerr != nil {
				return kerr
			}
			list := many[k]
			if list == nil {
				list = []C{}
			}
			if err := setRelationSlice[T, C](parents, i, idx, list); err != nil {
				return err
			}
		}
		return nil
	}
	return &relation[T]{field: field, fieldIdx: idx, load: load}, nil
}

func preparePointerRelation[T, C any](repo *Repository[T], kind relationKind, field, parentFK, relatedKey string, child *Repository[C]) (*relation[T], error) {
	idx, useString, err := validateRelationModel[T, C](repo, field, child, parentFK, false)
	if err != nil {
		return nil, err
	}
	if err := validateRelationTenant(repo, field, child); err != nil {
		return nil, err
	}
	if err := validateChildColumn(child, relatedKey, "关联键"); err != nil {
		return nil, err
	}
	load := func(ctx context.Context, parents []T) error {
		if len(parents) == 0 {
			return nil
		}
		cc := inheritRelationTimestamps(repo, child.withExecDisabledAuto(repo.exec))
		if useString {
			var many map[string]*C
			var err error
			if kind == relationHasOne {
				many, err = LoadHasOneStr[T, C](ctx, cc, parents, parentFK, relatedKey)
			} else {
				many, err = LoadBelongsToStr[T, C](ctx, cc, parents, parentFK, relatedKey)
			}
			if err != nil {
				return err
			}
			parentIdx, pErr := parentKeyIndex[T](parentFK, "关联父键")
			if pErr != nil {
				return pErr
			}
			for i := range parents {
				k, kerr := keyAt[string](fieldByIndex(deref(reflect.ValueOf(&parents[i])), parentIdx), parentFK, "关联父键")
				if kerr != nil {
					return kerr
				}
				if err := setRelationPtr[T, C](parents, i, idx, many[k]); err != nil {
					return err
				}
			}
			return nil
		}
		var many map[int64]*C
		var err error
		if kind == relationHasOne {
			many, err = LoadHasOne[T, C](ctx, cc, parents, parentFK, relatedKey)
		} else {
			many, err = LoadBelongsTo[T, C](ctx, cc, parents, parentFK, relatedKey)
		}
		if err != nil {
			return err
		}
		parentIdx, pErr := parentKeyIndex[T](parentFK, "关联父键")
		if pErr != nil {
			return pErr
		}
		for i := range parents {
			k, kerr := keyAt[int64](fieldByIndex(deref(reflect.ValueOf(&parents[i])), parentIdx), parentFK, "关联父键")
			if kerr != nil {
				return kerr
			}
			if err := setRelationPtr[T, C](parents, i, idx, many[k]); err != nil {
				return err
			}
		}
		return nil
	}
	return &relation[T]{field: field, fieldIdx: idx, load: load}, nil
}

func prepareManyToMany[T, C any](repo *Repository[T], field, parentKey, joinTable, joinParentCol, joinChildCol string, child *Repository[C], cfg manyToManyConfig) (*relation[T], error) {
	idx, useString, err := validateRelationModel[T, C](repo, field, child, parentKey, true)
	if err != nil {
		return nil, err
	}
	if err := validateRelationTenant(repo, field, child); err != nil {
		return nil, err
	}
	if child.meta.pkCol == "" {
		return nil, relationErr(field, "子模型缺少主键列")
	}
	if !validTableIdent(joinTable) {
		return nil, errs.NewError("invalid_argument",
			fmt.Sprintf("orm: 多对多中间表 %q 非法（须为单段或 schema.table）", joinTable))
	}
	for _, ident := range []string{joinParentCol, joinChildCol} {
		if ident == "" {
			return nil, relationErr(field, "中间表/列名不能为空")
		}
		if _, err := database.QuoteIdent(ident); err != nil {
			return nil, relationErr(field, fmt.Sprintf("中间表/列名 %q 非法: %v", ident, err))
		}
	}
	if cfg.joinTenantSet && cfg.globalJoin {
		return nil, relationErr(field, "不能同时声明中间表租户列与全局关联表")
	}
	if cfg.joinTenantSet {
		if cfg.joinTenantCol == "" {
			return nil, relationErr(field, "WithJoinTenantColumn 租户列名不能为空")
		}
		if _, err := database.QuoteIdent(cfg.joinTenantCol); err != nil {
			return nil, relationErr(field, fmt.Sprintf("中间表租户列 %q 非法: %v", cfg.joinTenantCol, err))
		}
		if !repo.tenantScoped() && !child.tenantScoped() {
			return nil, relationErr(field, "声明中间表租户列需要父或子仓储启用租户列")
		}
	}
	if repo.tenantScoped() && !cfg.joinTenantSet && !cfg.globalJoin {
		return nil, relationErr(field, "父仓储已启用租户列，ManyToMany 必须声明 WithJoinTenantColumn 或显式 WithGlobalJoinTable")
	}
	load := func(ctx context.Context, parents []T) error {
		if len(parents) == 0 {
			return nil
		}
		var joinScope *m2mJoinScope
		if cfg.joinTenantSet {
			var tid string
			var terr error
			if repo.tenantScoped() {
				tid, terr = repo.requireTenant(ctx)
			} else {
				tid, terr = child.requireTenant(ctx)
			}
			if terr != nil {
				return terr
			}
			joinScope = &m2mJoinScope{tenantCol: cfg.joinTenantCol, tenantID: tid}
		}
		cc := inheritRelationTimestamps(repo, child.withExecDisabledAuto(repo.exec))
		if useString {
			many, err := loadManyToMany[T, C, string](ctx, cc, parents, joinTable, joinParentCol, joinChildCol, parentKey, joinScope)
			if err != nil {
				return err
			}
			parentIdx, pErr := parentKeyIndex[T](parentKey, "ManyToMany 父键")
			if pErr != nil {
				return pErr
			}
			for i := range parents {
				k, kerr := keyAt[string](fieldByIndex(deref(reflect.ValueOf(&parents[i])), parentIdx), parentKey, "ManyToMany 父键")
				if kerr != nil {
					return kerr
				}
				list := many[k]
				if list == nil {
					list = []C{}
				}
				if err := setRelationSlice[T, C](parents, i, idx, list); err != nil {
					return err
				}
			}
			return nil
		}
		many, err := loadManyToMany[T, C, int64](ctx, cc, parents, joinTable, joinParentCol, joinChildCol, parentKey, joinScope)
		if err != nil {
			return err
		}
		parentIdx, pErr := parentKeyIndex[T](parentKey, "ManyToMany 父键")
		if pErr != nil {
			return pErr
		}
		for i := range parents {
			k, kerr := keyAt[int64](fieldByIndex(deref(reflect.ValueOf(&parents[i])), parentIdx), parentKey, "ManyToMany 父键")
			if kerr != nil {
				return kerr
			}
			list := many[k]
			if list == nil {
				list = []C{}
			}
			if err := setRelationSlice[T, C](parents, i, idx, list); err != nil {
				return err
			}
		}
		return nil
	}
	return &relation[T]{field: field, fieldIdx: idx, load: load}, nil
}

func relationFieldValue[T any](parents []T, i int, idx []int) (reflect.Value, error) {
	pv := deref(reflect.ValueOf(&parents[i]))
	fv := fieldByIndex(pv, idx)
	if !fv.IsValid() || !fv.CanSet() {
		return reflect.Value{}, errs.NewError("internal_error", "orm: 关系字段不可写入")
	}
	return fv, nil
}

func setRelationSlice[T, C any](parents []T, i int, idx []int, list []C) error {
	fv, err := relationFieldValue(parents, i, idx)
	if err != nil {
		return err
	}
	if list == nil {
		list = []C{}
	}
	fv.Set(reflect.ValueOf(list))
	return nil
}

func setRelationPtr[T, C any](parents []T, i int, idx []int, p *C) error {
	fv, err := relationFieldValue(parents, i, idx)
	if err != nil {
		return err
	}
	if p == nil {
		fv.Set(reflect.Zero(fv.Type()))
		return nil
	}
	fv.Set(reflect.ValueOf(p))
	return nil
}

// inheritRelationTimestamps 让未显式指定列名的子仓储继承父仓储非默认的时间戳/软删除列名
// （典型场景：父模型开启 WithTP51Timestamps 而子模型表同为 create_time/update_time/delete_time）。
// 子仓储显式指定的列名优先；子模型缺少对应时间字段（meta.created/updated/deleted 为空）时不强行覆盖；
// 若继承后产生列冲突（如子模型另有独立同名列），回退子仓储原有列映射，保证向后兼容。
func inheritRelationTimestamps[T, C any](parent *Repository[T], child *Repository[C]) *Repository[C] {
	if parent == nil || child == nil || parent.meta == nil || child.meta == nil {
		return child
	}
	if !parent.tp51Timestamps && !parent.timestampColsExplicit && !parent.deletedColExplicit {
		return child
	}
	opt := metaOptions{uuidPK: child.meta.uuidPK}
	childTSExplicit := child.timestampColsExplicit || child.tp51Timestamps
	if childTSExplicit {
		if child.meta.created != "" {
			opt.createdCol = child.meta.created
		}
		if child.meta.updated != "" {
			opt.updatedCol = child.meta.updated
		}
	} else {
		if child.meta.created != "" {
			opt.createdCol = parent.meta.created
		}
		if child.meta.updated != "" {
			opt.updatedCol = parent.meta.updated
		}
	}
	if child.deletedColExplicit {
		if child.meta.deleted != "" {
			opt.deletedCol = child.meta.deleted
		}
	} else if child.meta.deleted != "" {
		opt.deletedCol = parent.meta.deleted
	}
	if opt.createdCol == child.meta.created && opt.updatedCol == child.meta.updated && opt.deletedCol == child.meta.deleted {
		return child
	}
	m, err := parseMeta[C](opt)
	if err != nil {
		return child
	}
	child.meta = m
	return child
}
