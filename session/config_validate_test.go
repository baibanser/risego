package session

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/errs"
)

// SEC-002：Cookie 安全配置边界测试。
func TestConfigValidateDefault(t *testing.T) {
	if err := (Config{}).WithDefaults().Validate(); err != nil {
		t.Fatalf("默认配置应通过校验: %v", err)
	}
}

func TestConfigValidateHostPrefix(t *testing.T) {
	cases := []struct {
		name string
		cfg  Config
	}{
		{"__Host- 缺 Secure", Config{CookieName: "__Host-session", Secure: false, SameSite: "Lax"}},
		{"__Host- 非法 Path", Config{Secure: true, SameSite: "Lax", Path: "/app"}},
		{"__Host- 带 Domain", Config{Secure: true, SameSite: "Lax", Domain: "example.com"}},
		{"非法 SameSite", Config{Secure: true, SameSite: "none; Domain=x"}},
		{"小写 SameSite", Config{Secure: true, SameSite: "lax"}},
		{"None 缺 Secure", Config{CookieName: "sid", Secure: false, SameSite: "None"}},
		{"非 __Host- 关闭 Secure 未声明 AllowInsecure", Config{CookieName: "sid", Secure: false, SameSite: "Lax"}},
	}
	for _, tc := range cases {
		if err := tc.cfg.WithDefaults().Validate(); !errors.Is(err, errs.ErrInvalid) {
			t.Fatalf("%s 应被拒绝, got %v", tc.name, err)
		}
	}
}

func TestConfigValidateLocalHTTP(t *testing.T) {
	// 本地 HTTP 开发：显式非 __Host- 名称 + 关闭 Secure，必须可用。
	c := Config{CookieName: "session", Secure: false, SameSite: "Lax", AllowInsecure: true}.WithDefaults()
	if err := c.Validate(); err != nil {
		t.Fatalf("本地 HTTP 配置应可用: %v", err)
	}
	h := c.SetCookieHeader("abc", 60)
	for _, bad := range []string{"Secure", "Domain="} {
		if strings.Contains(h, bad) {
			t.Fatalf("本地 HTTP Set-Cookie 不应含 %q: %q", bad, h)
		}
	}
	if !strings.Contains(h, "HttpOnly") || !strings.Contains(h, "SameSite=Lax") {
		t.Fatalf("本地 HTTP Set-Cookie 属性缺失: %q", h)
	}
}

func TestConfigValidateNoneSecureOK(t *testing.T) {
	c := Config{CookieName: "sid", Secure: true, SameSite: "None"}.WithDefaults()
	if err := c.Validate(); err != nil {
		t.Fatalf("SameSite=None + Secure 应通过: %v", err)
	}
}

// SES-01：Set 与 Delete 的作用域/安全属性一致（含 Domain）。
func TestCookieHeadersShareAttributes(t *testing.T) {
	cases := []struct {
		name   string
		cfg    Config
		domain string
		path   string
	}{
		{
			name: "默认配置",
			cfg:  Config{}.WithDefaults(),
		},
		{
			name:   "设置 Domain",
			cfg:    Config{CookieName: "sid", Secure: true, SameSite: "Lax", Domain: "example.com"}.WithDefaults(),
			domain: "example.com",
			path:   "/",
		},
		{
			name:   "自定义子路径与 Strict",
			cfg:    Config{CookieName: "sid", Secure: true, SameSite: "Strict", Domain: "example.com", Path: "/app"}.WithDefaults(),
			domain: "example.com",
			path:   "/app",
		},
		{
			name: "本地 HTTP 无 Domain",
			cfg:  Config{CookieName: "session", Secure: false, SameSite: "Lax", AllowInsecure: true}.WithDefaults(),
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.cfg.Validate(); err != nil {
				t.Fatalf("配置应合法: %v", err)
			}
			set := tc.cfg.SetCookieHeader("abc", 3600)
			del := tc.cfg.DeleteCookieHeader()
			attrs := []string{"Path=" + tc.cfg.Path, "HttpOnly", "SameSite=" + tc.cfg.SameSite}
			if tc.cfg.Secure {
				attrs = append(attrs, "Secure")
			}
			if tc.domain != "" {
				attrs = append(attrs, "Domain="+tc.domain)
			}
			for _, attr := range attrs {
				if !strings.Contains(set, attr) {
					t.Fatalf("Set-Cookie 缺少 %q: %q", attr, set)
				}
				if !strings.Contains(del, attr) {
					t.Fatalf("Delete-Cookie 缺少 %q: %q", attr, del)
				}
			}
			if strings.Contains(del, "Secure") && !tc.cfg.Secure {
				t.Fatalf("Delete-Cookie 不应出现 Secure: %q", del)
			}
			if tc.domain == "" && strings.Contains(set, "Domain=") || tc.domain == "" && strings.Contains(del, "Domain=") {
				t.Fatalf("空 Domain 时不应输出 Domain: set=%q del=%q", set, del)
			}
			if !strings.Contains(del, "Max-Age=0") || !strings.Contains(del, "Expires=Thu, 01 Jan 1970 00:00:00 GMT") {
				t.Fatalf("Delete-Cookie 应清理过期: %q", del)
			}
		})
	}
}

// __Host- 前缀 + Domain 仍必须被 Validate 拒绝（不放松 S04/SEC-002 约束）。
func TestHostPrefixDomainStillRejected(t *testing.T) {
	c := Config{CookieName: "__Host-sid", Secure: true, SameSite: "Lax", Domain: "example.com"}.WithDefaults()
	if err := c.Validate(); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("__Host- + Domain 应被拒绝: %v", err)
	}
}

// 回归 B-03：超长 AbsoluteTimeout（> 99,999,999s）不得触发定宽 itoa 越界 panic；
// 零值与负值保持既有输出语义。
func TestSetCookieHeaderLongTTL(t *testing.T) {
	cfg := Config{}.WithDefaults()
	h := cfg.SetCookieHeader("id", 10*365*24*time.Hour)
	if !strings.Contains(h, "Max-Age=315360000") {
		t.Fatalf("10 年会话 Max-Age 应为 315360000: %q", h)
	}
	if h := cfg.SetCookieHeader("id", 0); !strings.Contains(h, "Max-Age=0") {
		t.Fatalf("0 时长 Max-Age 应为 0: %q", h)
	}
	if h := cfg.SetCookieHeader("id", -time.Second); !strings.Contains(h, "Max-Age=;") {
		t.Fatalf("负时长应保留空 Max-Age 语义: %q", h)
	}
	// 极大 Duration（约 292 年）也必须安全格式化。
	type result struct {
		h string
	}
	done := make(chan result, 1)
	go func() {
		done <- result{h: cfg.SetCookieHeader("id", time.Duration(1<<62))}
	}()
	select {
	case r := <-done:
		if !strings.Contains(r.h, "Max-Age=4611686018") {
			t.Fatalf("极大 Duration Max-Age 异常: %q", r.h)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("SetCookieHeader 超长 Duration 卡死")
	}
}
