package session

import (
	"errors"
	"strings"
	"testing"

	"github.com/baibanser/risego/errs"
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
	}
	for _, tc := range cases {
		if err := tc.cfg.WithDefaults().Validate(); !errors.Is(err, errs.ErrInvalid) {
			t.Fatalf("%s 应被拒绝, got %v", tc.name, err)
		}
	}
}

func TestConfigValidateLocalHTTP(t *testing.T) {
	// 本地 HTTP 开发：显式非 __Host- 名称 + 关闭 Secure，必须可用。
	c := Config{CookieName: "session", Secure: false, SameSite: "Lax"}.WithDefaults()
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
