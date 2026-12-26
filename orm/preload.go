package orm

import (
	"context"

	"github.com/baibanser/risego/v2/errs"
)

// Preloader 关联预加载回调（v1.7.15）：对本次查询已加载的父行批量填充关联字段
// （如通过 LoadHasMany / LoadManyToMany 一次查询加载），避免逐行 N+1。
// parents 与查询结果共享底层数组，按下标修改 parents[i] 的字段即可影响返回结果。
type Preloader[T any] func(ctx context.Context, r *Repository[T], parents []T) error

// WithPreloader 注册命名预加载器（RepositoryOption）。名称空或 fn 为 nil 在
// orm.New 构造期 panic（与元数据错误一致的编程错误语义）。
func WithPreloader[T any](name string, fn Preloader[T]) RepositoryOption[T] {
	return func(o *modelOpts[T]) {
		if o.preloaders == nil {
			o.preloaders = map[string]Preloader[T]{}
		}
		if _, exists := o.preloaders[name]; exists && o.preloadersDup == "" {
			o.preloadersDup = name
		}
		o.preloaders[name] = fn
	}
}

type loadPlan[T any] struct {
	relations  []*relation[T]
	preloaders []Preloader[T]
}

func (b *Builder[T]) autoPreloadEnabled() bool {
	switch b.autoMode {
	case autoPreloadOn:
		return true
	case autoPreloadOff:
		return false
	default:
		return b.repo.autoPreload
	}
}

// prepareLoadPlan 校验并组装本次终结查询的加载计划（ADR-046）：
// 自动关系（声明顺序）→ 显式 Preload（调用顺序，去重）→ 命名 With 预加载器。
// 任何未声明/未注册名称都在执行任何加载器前返回 invalid_argument（空结果也校验）。
func (b *Builder[T]) prepareLoadPlan() (*loadPlan[T], error) {
	plan := &loadPlan[T]{}
	seenRel := map[string]bool{}
	addRelation := func(name string) error {
		if seenRel[name] {
			return nil
		}
		rel := b.repo.relationByName[name]
		if rel == nil {
			return errs.NewError("invalid_argument", "orm: 未声明的关联字段 "+name)
		}
		seenRel[name] = true
		plan.relations = append(plan.relations, rel)
		return nil
	}
	if b.autoPreloadEnabled() {
		for _, rel := range b.repo.relations {
			if err := addRelation(rel.field); err != nil {
				return nil, err
			}
		}
	}
	for _, name := range b.preloads {
		if err := addRelation(name); err != nil {
			return nil, err
		}
	}
	if len(plan.relations) > 0 && b.customProjection {
		return nil, errs.NewError("invalid_argument",
			"orm: 关系预加载不支持自定义投影（Field/Distinct/Join/GroupBy/Having）")
	}
	seenPre := map[string]bool{}
	for _, name := range b.withs {
		if seenPre[name] {
			continue
		}
		seenPre[name] = true
		fn := b.repo.preloaders[name]
		if fn == nil {
			return nil, errs.NewError("invalid_argument", "orm: 未注册的预加载器 "+name)
		}
		plan.preloaders = append(plan.preloaders, fn)
	}
	return plan, nil
}

func (b *Builder[T]) executeLoadPlan(ctx context.Context, list []T, plan *loadPlan[T]) error {
	if len(list) == 0 || plan == nil {
		return nil
	}
	for _, rel := range plan.relations {
		if err := rel.load(ctx, list); err != nil {
			return err
		}
	}
	for _, fn := range plan.preloaders {
		if err := fn(ctx, b.repo, list); err != nil {
			return err
		}
	}
	return nil
}
