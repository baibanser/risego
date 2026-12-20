package risego

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/baibanser/risego/v2/errs"
)

// RouteOption 路由级选项（ADR-074）：Use 路由级中间件、RouteName 命名路由、
// Where 参数约束（ServeMux 命中后校验，不改变匹配优先级）。
type RouteOption func(*routeOptions)

type routeWhere struct {
	param string
	re    *regexp.Regexp
}

type routeOptions struct {
	mws    []Middleware
	name   string
	wheres []routeWhere
}

// Use 为单条路由追加中间件（执行位置：全局 → 父分组 → 子分组 → 路由选项 → Handler）。
func Use(mw ...Middleware) RouteOption {
	list := append([]Middleware(nil), mw...)
	return func(o *routeOptions) {
		o.mws = append(o.mws, list...)
	}
}

// RouteName 为路由登记名称（与 Named 共用名称表，支持 App.RouteURL/Router.URL 反向生成）；
// 重复名称在注册期 panic；Resource 不支持 RouteName。
func RouteName(name string) RouteOption {
	return func(o *routeOptions) {
		if strings.TrimSpace(name) == "" {
			panic("router: RouteName 名称不能为空")
		}
		if o.name != "" {
			panic(fmt.Sprintf("router: 同一路由重复设置 RouteName: %q / %q", o.name, name))
		}
		o.name = name
	}
}

// Where 约束路由参数在 ServeMux 命中后必须完整匹配给定正则；不匹配返回 404 包络且
// 不执行实际 Handler（全局/分组/路由中间件仍会执行到校验点）；不参与 ServeMux 匹配/
// 优先级；非法正则在注册期 panic。
func Where(param, pattern string) RouteOption {
	return func(o *routeOptions) {
		if strings.TrimSpace(param) == "" {
			panic("router: Where 参数名不能为空")
		}
		re, err := regexp.Compile("^(?:" + pattern + ")$")
		if err != nil {
			panic(fmt.Sprintf("router: Where(%q, %q) 正则非法: %v", param, pattern, err))
		}
		o.wheres = append(o.wheres, routeWhere{param: param, re: re})
	}
}

func parseRouteOptions(opts []RouteOption) routeOptions {
	var o routeOptions
	for _, opt := range opts {
		if opt != nil {
			opt(&o)
		}
	}
	return o
}

func patternHasParam(pattern, param string) bool {
	return strings.Contains(pattern, "{"+param+"}") || strings.Contains(pattern, "{"+param+"...}")
}

func (a *App) whereGuard(wheres []routeWhere, next Handler) Handler {
	return func(c *Context) error {
		for _, w := range wheres {
			if !w.re.MatchString(c.Param(w.param)) {
				return errs.NewError("not_found", "路由不存在", errs.WithStatus(404))
			}
		}
		return next(c)
	}
}

func validateFallbackOptions(ro routeOptions) {
	if ro.name != "" {
		panic("router: Fallback 不支持 RouteName 选项")
	}
	if len(ro.wheres) > 0 {
		panic("router: Fallback 不支持 Where 选项")
	}
}
