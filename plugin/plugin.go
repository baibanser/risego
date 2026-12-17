// Package plugin 定义 RiseGo 的插件契约（ADR-021，v1.5.0 实验性）。
//
// 插件 = 普通 Go module + 显式注册：应用在 bootstrap 中列出插件，按顺序
// 调用 Register；无全局注册表、无反射发现、无运行时加载。Register 阶段
// 只做装配（路由/中间件/关闭钩子/驱动注入），MUST NOT 发起网络请求。
//
// 注册失败语义：Register 返回错误后 bootstrap MUST 立即停止，不再调用后续
// 插件；当前 App 实例视为不可启动并整体丢弃，调用方不得继续 Run。框架不
// 承诺回滚此前插件已发生的外部副作用，不提供插件级注册事务/回滚系统。
//
// 依赖方向：plugin → risego（根包），不得反向；插件自身实现仍走独立
// module，核心 require 不引入其依赖。
package plugin

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime"
	"strings"
	"sync"
	"weak"

	"github.com/baibanser/risego"
	"github.com/baibanser/risego/cache"
	"github.com/baibanser/risego/database"
	"github.com/baibanser/risego/errs"
	"github.com/baibanser/risego/queue"
)

// Plugin 插件契约。
type Plugin interface {
	// Name 唯一标识（如 "storage-s3"）；重复注册在 Register 阶段报错。
	Name() string
	// Version 插件自身版本（SemVer）。
	Version() string
	// Register 装配插件；只注册能力，不发起网络请求。
	Register(app *risego.App, deps Deps) error
}

// Dependent 可选接口：声明依赖的其它插件 Name（v1.7.15）。依赖须在同次 Register
// 列表中且先于本插件注册；缺失依赖或循环依赖返回 invalid_argument。
type Dependent interface {
	Dependencies() []string
}

// orderPlugins 依赖拓扑排序（稳定：无依赖约束时保持声明顺序；依赖先于依赖方）。
func orderPlugins(plugins []Plugin) ([]Plugin, error) {
	byName := make(map[string]int, len(plugins))
	for i, p := range plugins {
		byName[p.Name()] = i
	}
	const (
		unvisited = iota
		visiting
		done
	)
	state := make([]int, len(plugins))
	out := make([]Plugin, 0, len(plugins))
	var visit func(i int, stack []string) error
	visit = func(i int, stack []string) error {
		switch state[i] {
		case done:
			return nil
		case visiting:
			return errs.NewError("invalid_argument",
				fmt.Sprintf("plugin: 循环依赖: %s -> %s", strings.Join(stack, " -> "), plugins[i].Name()))
		}
		state[i] = visiting
		name := plugins[i].Name()
		if d, ok := plugins[i].(Dependent); ok {
			for _, dep := range d.Dependencies() {
				if strings.TrimSpace(dep) == "" {
					return errs.NewError("invalid_argument",
						fmt.Sprintf("plugin: %q 声明了空依赖名", name))
				}
				j, exists := byName[dep]
				if !exists {
					return errs.NewError("invalid_argument",
						fmt.Sprintf("plugin: %q 依赖未注册的插件 %q", name, dep))
				}
				if err := visit(j, append(stack, name)); err != nil {
					return err
				}
			}
		}
		state[i] = done
		out = append(out, plugins[i])
		return nil
	}
	for i := range plugins {
		if err := visit(i, nil); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Database 插件可用的最小数据库能力接口（v1.7.0，ADR-025）：
// 统一 Deps 字段类型并避免插件依赖具体驱动实现；*database.DB 实现该接口。
type Database interface {
	database.Executor
	Raw(ctx context.Context, sql string, args ...any) (int64, error)
	QueryRaw(ctx context.Context, sql string, args ...any) ([]map[string]any, error)
	Transaction(ctx context.Context, fn func(context.Context, *database.Tx) error, opts ...database.TxOption) error
	Ping(ctx context.Context) error
	Close()
}

var _ Database = (*database.DB)(nil)

// Deps 应用级依赖（请求级 Context 不进插件注册）。
// 字段均可为 nil；Logger 为 nil 时由 Register 注入 slog.Default。
// v1.7.0（ADR-025）：DB 字段类型收紧为最小接口 Database。
type Deps struct {
	DB     Database
	Cache  cache.Store
	Queue  queue.Backend
	Logger *slog.Logger
}

// Func 函数式插件（无需定义类型）。
func Func(name, version string, fn func(app *risego.App, deps Deps) error) Plugin {
	return funcPlugin{name: name, version: version, fn: fn}
}

type funcPlugin struct {
	name    string
	version string
	fn      func(app *risego.App, deps Deps) error
}

func (p funcPlugin) Name() string    { return p.name }
func (p funcPlugin) Version() string { return p.version }

func (p funcPlugin) Register(app *risego.App, deps Deps) error {
	if p.fn == nil {
		return errs.NewError("invalid_argument", "plugin: 注册函数不能为空")
	}
	return p.fn(app, deps)
}

// Register 按顺序装配插件：Name 为空/重复、插件为 nil、注册失败均返回错误
// （快速失败；已注册的插件不回滚）。失败后调用方 MUST 丢弃当前 App，不再继续
// 后续插件注册，也不得对当前 App 调用 Run。
// v1.7.0（ADR-025）：单次调用契约——同一 App 实例只允许成功进入一次 Register，
// 重复调用返回 invalid_argument（失败时该 App 同样应丢弃）。
func Register(app *risego.App, deps Deps, plugins ...Plugin) error {
	if app == nil {
		return errs.NewError("invalid_argument", "plugin: app 不能为 nil")
	}
	if deps.Logger == nil {
		deps.Logger = slog.Default()
	}
	seen := make(map[string]struct{}, len(plugins))
	for _, p := range plugins {
		if p == nil {
			return errs.NewError("invalid_argument", "plugin: 插件不能为 nil")
		}
		name := p.Name()
		if name == "" {
			return errs.NewError("invalid_argument", "plugin: 插件 Name 不能为空")
		}
		if _, dup := seen[name]; dup {
			return errs.NewError("invalid_argument", fmt.Sprintf("plugin: 插件 %q 重复注册", name))
		}
		seen[name] = struct{}{}
	}
	wp := weak.Make(app)
	pluginAppMu.Lock()
	if _, used := pluginApps[wp]; used {
		pluginAppMu.Unlock()
		return errs.NewError("invalid_argument", "plugin: 同一 App 只能调用一次 Register")
	}
	pluginApps[wp] = struct{}{}
	pluginAppMu.Unlock()
	// App 回收后清理 per-App 注册状态（弱引用键不阻止 App GC；v1.7.1 ADR-026）。
	runtime.AddCleanup(app, func(p weak.Pointer[risego.App]) {
		pluginAppMu.Lock()
		delete(pluginApps, p)
		pluginAppMu.Unlock()
	}, wp)

	ordered, oerr := orderPlugins(plugins)
	if oerr != nil {
		return oerr
	}
	for _, p := range ordered {
		if err := p.Register(app, deps); err != nil {
			// 插件已给出业务错误码（invalid_argument 等）时保留，不降级为
			// internal_error；仅未知错误补插件名上下文。
			var e *errs.Error
			if errors.As(err, &e) {
				return e
			}
			return errs.Wrap(err, "internal_error", fmt.Sprintf("plugin: %q 注册失败", p.Name()))
		}
	}
	return nil
}

var (
	pluginAppMu sync.Mutex
	// pluginApps 以 weak.Pointer 为键记录已注册 App，避免长期持有 App 指针；
	// runtime.AddCleanup 在 App 回收后删除表项（v1.7.1，ADR-026）。
	pluginApps = map[weak.Pointer[risego.App]]struct{}{}
)
