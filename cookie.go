package risego

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/baibanser/risego/v2/errs"
)

// cookieOptions 是 SetCookie/ClearCookie 的实例选项（每次调用独立，无全局配置）。
type cookieOptions struct {
	path      string
	domain    string
	maxAge    time.Duration
	maxAgeSet bool
	secure    bool
	httpOnly  bool
	sameSite  http.SameSite
}

// CookieOption 配置 Context.SetCookie/ClearCookie 的 Cookie 属性。
// 默认安全属性：HttpOnly=true、SameSite=Lax、Path=/、Secure=true；
// 本地 HTTP 开发仅显式 WithInsecure/WithSecure(false)（仍有 __Host-/SameSite=None 校验）。
type CookieOption func(*cookieOptions)

// WithMaxAge 设置 Cookie 有效期（秒级取整；<=0 生成过期 Cookie）。
func WithMaxAge(d time.Duration) CookieOption {
	return func(o *cookieOptions) {
		o.maxAge = d
		o.maxAgeSet = true
	}
}

// WithPath 覆盖 Cookie Path（默认 "/"；非空时须以 "/" 开头且不含非法字符）。
func WithPath(path string) CookieOption {
	return func(o *cookieOptions) { o.path = path }
}

// WithDomain 设置 Cookie Domain（__Host- 前缀 Cookie 禁止设置）。
func WithDomain(domain string) CookieOption {
	return func(o *cookieOptions) { o.domain = domain }
}

// WithSecure 显式设置 Secure 属性（默认 true；关闭仅用于本地开发并须在文档警告）。
func WithSecure(secure bool) CookieOption {
	return func(o *cookieOptions) { o.secure = secure }
}

// WithHttpOnly 显式设置 HttpOnly 属性（默认 true）。
func WithHttpOnly(httpOnly bool) CookieOption {
	return func(o *cookieOptions) { o.httpOnly = httpOnly }
}

// WithSameSite 设置 SameSite 属性：仅支持 Lax（默认）/ Strict / None；
// SameSite=None 必须同时 Secure=true。
func WithSameSite(mode http.SameSite) CookieOption {
	return func(o *cookieOptions) { o.sameSite = mode }
}

// WithInsecure 关闭 Secure（仅本地 HTTP 开发显式逃生口；禁止用于生产）。
// __Host-/__Secure- 前缀 Cookie 即使显式 WithInsecure 仍被拒绝（浏览器硬性规则）。
func WithInsecure() CookieOption {
	return func(o *cookieOptions) { o.secure = false }
}

func defaultCookieOptions() cookieOptions {
	return cookieOptions{
		path:     "/",
		secure:   true,
		httpOnly: true,
		sameSite: http.SameSiteLaxMode,
	}
}

func renderCookie(name, value string, opts []CookieOption, clear bool) string {
	o := defaultCookieOptions()
	for _, opt := range opts {
		if opt == nil {
			panic(errs.NewError("invalid_argument", "cookie: CookieOption 不能为 nil"))
		}
		opt(&o)
	}
	switch o.sameSite {
	case http.SameSiteLaxMode, http.SameSiteStrictMode, http.SameSiteNoneMode:
	default:
		panic(errs.NewError("invalid_argument",
			fmt.Sprintf("cookie: 非法 SameSite 值 %d（仅支持 Lax/Strict/None）", int(o.sameSite))))
	}
	if o.path == "" || !strings.HasPrefix(o.path, "/") {
		panic(errs.NewError("invalid_argument",
			fmt.Sprintf("cookie: Path %q 非法（须以 / 开头）", o.path)))
	}
	cookie := &http.Cookie{ //nolint:gosec // Secure/HttpOnly/SameSite 由安全默认值与显式选项设置并经 Valid/__Host- 校验
		Name:     name,
		Value:    value,
		Path:     o.path,
		Domain:   o.domain,
		Secure:   o.secure,
		HttpOnly: o.httpOnly,
		SameSite: o.sameSite,
	}
	if clear {
		cookie.MaxAge = -1
		cookie.Expires = time.Unix(0, 0).UTC()
	} else if o.maxAgeSet {
		if o.maxAge <= 0 {
			cookie.MaxAge = -1
			cookie.Expires = time.Unix(0, 0).UTC()
		} else {
			// 向上取整到秒，避免正数不足 1s 被截断为 0 而变成会话 Cookie。
			sec := int64((o.maxAge + time.Second - 1) / time.Second)
			cookie.MaxAge = int(sec)
		}
	}
	if err := cookie.Valid(); err != nil {
		panic(errs.NewError("invalid_argument", "cookie: "+err.Error()))
	}
	if strings.HasPrefix(name, "__Host-") {
		if !o.secure {
			panic(errs.NewError("invalid_argument", "cookie: __Host- 前缀 Cookie 必须开启 Secure"))
		}
		if o.path != "/" {
			panic(errs.NewError("invalid_argument", "cookie: __Host- 前缀 Cookie 必须 Path=/"))
		}
		if o.domain != "" {
			panic(errs.NewError("invalid_argument", "cookie: __Host- 前缀 Cookie 不能设置 Domain"))
		}
	}
	if strings.HasPrefix(name, "__Secure-") && !o.secure {
		panic(errs.NewError("invalid_argument", "cookie: __Secure- 前缀 Cookie 必须开启 Secure"))
	}
	if o.sameSite == http.SameSiteNoneMode && !o.secure {
		panic(errs.NewError("invalid_argument", "cookie: SameSite=None 必须开启 Secure（浏览器规则）"))
	}
	serialized := cookie.String()
	if serialized == "" {
		panic(errs.NewError("invalid_argument", "cookie: 无法序列化 Cookie"))
	}
	return serialized
}

// SetCookie 写入单个 Set-Cookie 到缓冲响应头（Header.Add，支持多 Cookie 顺序写出）。
// 默认属性 HttpOnly=true、SameSite=Lax、Path=/、Secure=true；非法名称/值/属性/
// 前缀规则在写入前 panic（明确错误，不静默写出危险 Cookie）。
// 流式响应已 commit 后调用不写头（仅忽略，缓冲语义不变）；错误响应保留已写入头。
func (c *Context) SetCookie(name, value string, opts ...CookieOption) {
	serialized := renderCookie(name, value, opts, false)
	if c == nil || c.resp == nil || c.resp.committed {
		return
	}
	c.resp.header.Add("Set-Cookie", serialized)
}

// ClearCookie 写入过期 Set-Cookie（Max-Age=0 + Expires=1970-01-01），沿用同次选项
// 的 Path/Domain/Secure/HttpOnly/SameSite；同样通过缓冲响应头写出并受安全校验约束。
func (c *Context) ClearCookie(name string, opts ...CookieOption) {
	serialized := renderCookie(name, "", opts, true)
	if c == nil || c.resp == nil || c.resp.committed {
		return
	}
	c.resp.header.Add("Set-Cookie", serialized)
}
