package orm

import (
	"context"
	"runtime"
	"sync"
	"weak"

	"github.com/baibanser/risego/errs"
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
		o.preloaders[name] = fn
	}
}

// 预加载注册表与 With 待执行列表存于包内 weak map，保持 Repository/Builder 既有
// 结构体布局不变（1.x API 冻结；外部不可构造含未导出字段的结构体）。
type preloaderSet[T any] struct {
	m map[string]Preloader[T]
}

var preloadersByRepo sync.Map // 键：weak.Pointer[Repository[T]]；值：*preloaderSet[T]

func attachPreloaders[T any](r *Repository[T], m map[string]Preloader[T]) {
	wp := weak.Make(r)
	preloadersByRepo.Store(wp, &preloaderSet[T]{m: m})
	runtime.AddCleanup(r, func(p weak.Pointer[Repository[T]]) {
		preloadersByRepo.Delete(p)
	}, wp)
}

func preloaderOf[T any](r *Repository[T]) map[string]Preloader[T] {
	v, ok := preloadersByRepo.Load(weak.Make(r))
	if !ok {
		return nil
	}
	set, _ := v.(*preloaderSet[T])
	if set == nil {
		return nil
	}
	return set.m
}

type builderWithHolder struct {
	names []string
}

var builderWiths sync.Map

func addBuilderWith[T any](b *Builder[T], names ...string) {
	if b == nil || len(names) == 0 {
		return
	}
	wp := weak.Make(b)
	if v, ok := builderWiths.Load(wp); ok {
		h := v.(*builderWithHolder) //nolint:errcheck // 同键仅存 *builderWithHolder
		h.names = append(h.names, names...)
		return
	}
	h := &builderWithHolder{names: append([]string(nil), names...)}
	builderWiths.Store(wp, h)
	runtime.AddCleanup(b, func(p weak.Pointer[Builder[T]]) {
		builderWiths.Delete(p)
	}, wp)
}

func builderWithNames[T any](b *Builder[T]) []string {
	v, ok := builderWiths.Load(weak.Make(b))
	if !ok {
		return nil
	}
	h, _ := v.(*builderWithHolder)
	if h == nil {
		return nil
	}
	return h.names
}

// runPreloads 按 Builder.With 声明顺序执行预加载器（重复名称只执行一次）。
func (b *Builder[T]) runPreloads(ctx context.Context, list []T) error {
	names := builderWithNames(b)
	if len(names) == 0 {
		return nil
	}
	reg := preloaderOf(b.repo)
	seen := make(map[string]bool, len(names))
	ordered := make([]string, 0, len(names))
	// 先校验全部名称再执行，避免部分预加载器产生副作用后才报错（空结果也校验）。
	for _, name := range names {
		if seen[name] {
			continue
		}
		seen[name] = true
		if reg[name] == nil {
			return errs.NewError("invalid_argument", "orm: 未注册的预加载器 "+name)
		}
		ordered = append(ordered, name)
	}
	if len(list) == 0 {
		return nil
	}
	for _, name := range ordered {
		if err := reg[name](ctx, b.repo, list); err != nil {
			return err
		}
	}
	return nil
}
