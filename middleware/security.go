package middleware

import (
	"net/http"
	"strings"

	"github.com/baibanser/risego/v2"
)

// SecurityHeadersOptions 安全头配置（S16；v1.7.3 可配置默认安全值）。
// 字段为空使用安全默认值；显式 "-" 表示不发送该头。
type SecurityHeadersOptions struct {
	CSP               string // 默认 "default-src 'self'"；"-" 不发送
	HSTS              string // 默认 "max-age=31536000; includeSubDomains"；"-" 不发送
	PermissionsPolicy string // 默认 "camera=(), microphone=(), geolocation=()"；"-" 不发送
	FrameOptions      string // 默认 "DENY"；"-" 不发送
}

func headerValue(v, def string) string {
	if v == "-" {
		return ""
	}
	if v == "" {
		return def
	}
	return v
}

// SecurityHeaders 设置 S16 要求的安全响应头（默认含 HSTS/Permissions-Policy/CSP）。
func SecurityHeaders(opts ...SecurityHeadersOptions) risego.Middleware {
	var o SecurityHeadersOptions
	if len(opts) > 0 {
		o = opts[0]
	}
	csp := headerValue(o.CSP, "default-src 'self'")
	hsts := headerValue(o.HSTS, "max-age=31536000; includeSubDomains")
	perms := headerValue(o.PermissionsPolicy, "camera=(), microphone=(), geolocation=()")
	frame := headerValue(o.FrameOptions, "DENY")
	return func(next risego.Handler) risego.Handler {
		return func(c *risego.Context) error {
			h := c.Response().Header()
			h.Set("X-Content-Type-Options", "nosniff")
			if frame != "" {
				h.Set("X-Frame-Options", frame)
			}
			h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
			if csp != "" {
				h.Set("Content-Security-Policy", csp)
			}
			if hsts != "" {
				h.Set("Strict-Transport-Security", hsts)
			}
			if perms != "" {
				h.Set("Permissions-Policy", perms)
			}
			return next(c)
		}
	}
}

// CORSOptions 跨域配置（总纲 §6.5/S14 相邻）。
type CORSOptions struct {
	AllowOrigins     []string // 空 = 不放行跨域；含 "*" = 全放行
	AllowMethods     []string // 默认 GET/POST/PUT/PATCH/DELETE
	AllowHeaders     []string // 预检允许的请求头白名单；空 = 回显请求头（需文档说明）
	ExposeHeaders    []string // 实际响应 Access-Control-Expose-Headers（v1.7.3）
	AllowCredentials bool
	MaxAge           int // 预检缓存秒数，默认 600
}

// CORS 跨域中间件：OPTIONS 预检自动响应（文档 03 §7.2.8）。
func CORS(opts CORSOptions) risego.Middleware {
	methods := opts.AllowMethods
	if len(methods) == 0 {
		methods = []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete}
	}
	maxAge := opts.MaxAge
	if maxAge == 0 {
		maxAge = 600
	}
	return func(next risego.Handler) risego.Handler {
		return func(c *risego.Context) error {
			origin := c.Request().Header.Get("Origin")
			if origin == "" {
				return next(c) // 非跨域请求直接放行
			}
			allowed := allowOrigin(opts.AllowOrigins, origin, opts.AllowCredentials)
			h := c.Response().Header()
			if allowed == "" {
				// 不匹配的 Origin：不写 Allow-Origin，浏览器将拒绝
				if c.Request().Method == http.MethodOptions {
					c.Response().Header().Set("Vary", "Origin")
					return c.NoContent()
				}
				return next(c)
			}
			h.Set("Access-Control-Allow-Origin", allowed)
			h.Add("Vary", "Origin")
			if opts.AllowCredentials {
				h.Set("Access-Control-Allow-Credentials", "true")
			}
			if len(opts.ExposeHeaders) > 0 {
				h.Set("Access-Control-Expose-Headers", strings.Join(opts.ExposeHeaders, ", "))
			}
			if c.Request().Method == http.MethodOptions {
				reqMethod := c.Request().Header.Get("Access-Control-Request-Method")
				if reqMethod != "" && !containsFold(methods, reqMethod) {
					return c.NoContent() // 非白名单方法：无放行头，浏览器拒绝
				}
				reqHeaders := c.Request().Header.Get("Access-Control-Request-Headers")
				if reqHeaders != "" {
					if len(opts.AllowHeaders) == 0 {
						h.Set("Access-Control-Allow-Headers", reqHeaders) // 未配置：回显请求头（文档说明）
					} else {
						var allowedHeaders []string
						for _, rh := range strings.Split(reqHeaders, ",") {
							rh = strings.TrimSpace(rh)
							if rh == "" {
								continue
							}
							if containsFold(opts.AllowHeaders, "*") || containsFold(opts.AllowHeaders, rh) {
								allowedHeaders = append(allowedHeaders, rh)
							}
						}
						if len(allowedHeaders) > 0 {
							h.Set("Access-Control-Allow-Headers", strings.Join(allowedHeaders, ", "))
						}
					}
				}
				h.Set("Access-Control-Allow-Methods", strings.Join(methods, ", "))
				h.Set("Access-Control-Max-Age", itoa(maxAge))
				return c.NoContent()
			}
			return next(c)
		}
	}
}

func allowOrigin(list []string, origin string, credentialed bool) string {
	for _, o := range list {
		if o == "*" {
			if credentialed {
				return "" // 凭证模式禁止通配（S03/S04）
			}
			return "*"
		}
		if o == origin {
			return origin
		}
	}
	return ""
}

func containsFold(list []string, v string) bool {
	for _, s := range list {
		if strings.EqualFold(s, v) {
			return true
		}
	}
	return false
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	neg := n < 0
	if neg {
		n = -n
	}
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}
