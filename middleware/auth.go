package middleware

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/auth"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/tenant"
)

// TokenAuth JWT API Token 认证中间件（S07）：
// Authorization: Bearer <token> → Parse → 装配 ctx.User()。
// 仅用于 API/移动端；Web 默认认证是 Cookie + Session（总纲 §10）。
func TokenAuth(issuer *auth.TokenIssuer) risego.Middleware {
	return TokenAuthWithEnrich(issuer, nil)
}

// TokenAuthWithEnrich 认证中间件可注入主体装配扩展（v1.3.0）：
// enrich 在 Principal 装配后、next 前调用（如 rbac.Middleware 查表装配 Permissions）。
// 失败向上返回（不静默）。
func TokenAuthWithEnrich(issuer *auth.TokenIssuer, enrich func(c *risego.Context, p *auth.Principal) error) risego.Middleware {
	return func(next risego.Handler) risego.Handler {
		return func(c *risego.Context) error {
			p, err := parseBearer(c, issuer)
			if err != nil {
				return err
			}
			if enrich != nil {
				if err := enrich(c, p); err != nil {
					return err
				}
			}
			applyUser(c, p)
			c.SetContext(context.WithValue(c.Context, tokenAuthVerifiedKey{}, true))
			return next(c)
		}
	}
}

// parseBearer 解析 Authorization 头并构造 Principal（sub 纯数字时填 ID）。
func parseBearer(c *risego.Context, issuer *auth.TokenIssuer) (*auth.Principal, error) {
	h := c.Header("Authorization")
	if !strings.HasPrefix(strings.ToLower(h), "bearer ") {
		return nil, errs.ErrUnauthorized
	}
	token := strings.TrimSpace(h[7:])
	claims, err := issuer.Parse(token)
	if err != nil {
		return nil, err
	}
	p := &auth.Principal{Username: claims.Subject}
	if id, err := strconv.ParseInt(claims.Subject, 10, 64); err == nil {
		p.ID = id
	}
	if len(claims.Extra) > 0 {
		p.Extra = make(map[string]any, len(claims.Extra))
		for k, v := range claims.Extra {
			p.Extra[k] = v
		}
	}
	return p, nil
}

// TenantFromClaim 在认证中间件之后从 Principal.Extra 的指定 claim 提取租户
// （ADR-048）：仅接受 string，经 tenant.Validate 校验后同时写入 c.TenantID() 与
// 标准 context.Context（tenant.WithID）；缺失/非字符串/非法返回 unauthorized(401)。
// 不使用 X-Tenant-ID 等请求头或 query 参数作为租户来源。
func TenantFromClaim(claim string) risego.Middleware {
	return func(next risego.Handler) risego.Handler {
		return func(c *risego.Context) error {
			if claim == "" {
				return errs.NewError("invalid_argument", "middleware: TenantFromClaim claim 不能为空")
			}
			p, _ := c.User().(*auth.Principal)
			if p == nil {
				p = auth.CurrentUser(c.Context)
			}
			if p == nil {
				return errs.NewError("unauthorized", "tenant: 未认证或缺少主体", errs.WithStatus(401))
			}
			raw, ok := p.Extra[claim]
			if !ok {
				return errs.NewError("unauthorized", "tenant: 缺少租户声明", errs.WithStatus(401))
			}
			s, ok := raw.(string)
			if !ok {
				return errs.NewError("unauthorized", "tenant: 租户声明必须为字符串", errs.WithStatus(401))
			}
			id := tenant.ID(s)
			if err := tenant.Validate(id); err != nil {
				return errs.NewError("unauthorized", "tenant: 租户声明非法", errs.WithStatus(401))
			}
			c.SetTenantID(id)
			return next(c)
		}
	}
}

// RequireTenant 校验当前请求标准 context 中存在合法租户（供 Cookie/Session/自定义
// 认证路径使用；缺失/非法返回 unauthorized 401 fail-closed）。
func RequireTenant() risego.Middleware {
	return func(next risego.Handler) risego.Handler {
		return func(c *risego.Context) error {
			id, err := tenant.Require(c.Context)
			if err != nil {
				return err
			}
			c.SetTenantID(id)
			return next(c)
		}
	}
}

// RequirePermission 授权中间件（总纲 §10 授权 v1 只有 Policy）：
// auth.Can(ctx, action) 不过 → 403 forbidden。
// ctx 取 c.Context（TokenAuth 已将主体装配于此），非 Request().Context()。
// Deprecated: 使用 RequirePermissionWithPolicy 显式注入实例级策略（v1.7.0，ADR-025）；
// 本函数回退全局 auth.Can，多 App 共进程存在策略串扰（ADR-103）。
func RequirePermission(action string) risego.Middleware {
	return RequirePermissionWithPolicy(nil, action)
}

// RequirePermissionWithPolicy 授权中间件（v1.7.0，ADR-025）：显式注入实例级
// auth.Policy，多 App/多测试环境互不共享策略状态；policy 为 nil 时回退全局 auth.Can
// （仅兼容旧调用，多 App 共进程 MUST 显式传入 Policy，ADR-103）。
func RequirePermissionWithPolicy(policy auth.Policy, action string) risego.Middleware {
	return func(next risego.Handler) risego.Handler {
		return func(c *risego.Context) error {
			allowed := false
			if policy != nil {
				allowed = policy.Can(c, action)
			} else {
				allowed = auth.Can(c, action)
			}
			if !allowed {
				return errs.ErrForbidden
			}
			return next(c)
		}
	}
}

// LoginRateLimit 登录限流（总纲 §10/S14）：键 = IP + 用户名占位，
// 组合 M2 的 RateLimitKey 语义，防撞库与单账号爆破。
// usernameKeyFn 为可选的自定义键来源（如从 body 提取用户名）。
func LoginRateLimit(n int, window time.Duration, usernameKeyFn func(c *risego.Context) string) risego.Middleware {
	return RateLimitKey(n, window, func(c *risego.Context) string {
		key := c.ClientIP() // Q2a：与 RateLimit 同一 IP 语义（去端口 + 受信代理）
		if usernameKeyFn != nil {
			if u := usernameKeyFn(c); u != "" {
				key += "|" + u
			}
		}
		return key
	})
}

// LoginRateLimitDual 登录双层限流（v1.7.3 S-02，ADR-028）：
// 同时执行「IP+账号」桶（perAccount）与「纯 IP」桶（perIP），阻止变换用户名
// 绕过单 IP 尝试上限的密码喷洒/撞库。usernameKeyFn 同 LoginRateLimit。
func LoginRateLimitDual(perAccount, perIP int, window time.Duration, usernameKeyFn func(c *risego.Context) string) risego.Middleware {
	if perAccount <= 0 || perIP <= 0 || window <= 0 {
		panic("middleware: LoginRateLimitDual 参数必须 > 0")
	}
	ipMW := RateLimitKey(perIP, window, func(c *risego.Context) string {
		return "login:ip:" + c.ClientIP()
	})
	acctMW := RateLimitKey(perAccount, window, func(c *risego.Context) string {
		u := ""
		if usernameKeyFn != nil {
			u = usernameKeyFn(c)
		}
		return "login:acct:" + c.ClientIP() + "|" + u
	})
	return func(next risego.Handler) risego.Handler {
		return ipMW(acctMW(next))
	}
}

// applyUser 装配主体：同时挂接 ctx.User() 与 context.Context（auth.Can 查找源）。
func applyUser(c *risego.Context, p *auth.Principal) {
	c.SetUser(p) // 同步写入 c.Context（auth.WithUser）
}

// tokenAuthVerifiedKey 私有 context key：只有 TokenAuthWithEnrich 解析并验证
// 成功后写入，CSRF 据此跳过；业务 SetUser 不产生该标记（v1.7.7 P1-05）。
type tokenAuthVerifiedKey struct{}

func tokenAuthVerified(c *risego.Context) bool {
	return c.Context != nil && c.Value(tokenAuthVerifiedKey{}) == true
}
