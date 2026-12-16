package oidc

import (
	"net/http"
	"net/url"
	"testing"
	"time"
)

// v1.7.9：OIDC 端点校验与重定向策略的边界覆盖。
func TestValidateEndpointURL(t *testing.T) {
	cases := []struct {
		raw           string
		allowInsecure bool
		ok            bool
	}{
		{"https://idp.example.com/.well-known/openid-configuration", false, true},
		{"http://idp.example.com", false, false},
		{"http://127.0.0.1:8080", true, true},
		{"ftp://idp.example.com", false, false},
		{"", false, false},
		{"https://user:pass@idp.example.com", false, false},
		{"https:///path-no-host", false, false},
	}
	for _, tc := range cases {
		err := validateEndpointURL(tc.raw, tc.allowInsecure)
		if (err == nil) != tc.ok {
			t.Fatalf("validateEndpointURL(%q, %v)=%v, want ok=%v", tc.raw, tc.allowInsecure, err, tc.ok)
		}
	}
}

func TestSafeRedirectPolicy(t *testing.T) {
	policy := safeRedirectPolicy(false)
	req := func(raw string) *http.Request {
		u, _ := url.Parse(raw)
		return &http.Request{URL: u}
	}
	if err := policy(req("https://idp.example.com/next"), []*http.Request{req("https://idp.example.com/a")}); err != nil {
		t.Fatalf("HTTPS 重定向应允许: %v", err)
	}
	if err := policy(req("http://idp.example.com/next"), []*http.Request{req("https://idp.example.com/a")}); err == nil {
		t.Fatal("降级 HTTP 重定向应拒绝")
	}
	via := []*http.Request{req("https://a"), req("https://b"), req("https://c")}
	if err := policy(req("https://d"), via); err == nil {
		t.Fatal("超过 3 次重定向应拒绝")
	}
	allow := safeRedirectPolicy(true)
	if err := allow(req("http://127.0.0.1:8080/cb"), []*http.Request{req("http://127.0.0.1:8080/a")}); err != nil {
		t.Fatalf("显式 AllowInsecureHTTP 应允许本地 HTTP 重定向: %v", err)
	}
}

// v1.7.9：JWKS Cache-Control max-age 解析与安全边界夹取。
func TestJWKSTTLFromHeader(t *testing.T) {
	cases := []struct {
		header string
		want   time.Duration
	}{
		{"", jwksCacheTTL},
		{"public, max-age=300", 5 * time.Minute},
		{"max-age=10", jwksMinTTL},
		{"max-age=7200", jwksMaxTTL},
		{"no-store", jwksMinTTL},
		{"no-cache", jwksMinTTL},
		{"max-age=invalid", jwksCacheTTL},
		{"max-age=-1", jwksCacheTTL},
	}
	for _, tc := range cases {
		if got := jwksTTLFromHeader(tc.header); got != tc.want {
			t.Fatalf("jwksTTLFromHeader(%q)=%v, want %v", tc.header, got, tc.want)
		}
	}
}

// FuzzParseClaims 确保任意 JSON payload/nonce 的声明解析不 panic 且成功结果满足核心不变量。
func FuzzParseClaims(f *testing.F) {
	fixedNow := time.Unix(1700000000, 0).UTC()
	p := &Provider{cfg: Config{
		IssuerURL: "https://idp.example.com",
		ClientID:  "client",
		ClockSkew: time.Minute,
		Now:       func() time.Time { return fixedNow },
	}}
	f.Add([]byte(`{"iss":"https://idp.example.com","sub":"42","aud":["client"],"exp":1893456000,"iat":1700000000,"nonce":"n"}`), "n")
	f.Add([]byte(`{"iss":"https://idp.example.com","sub":"42","aud":["other","client"],"azp":"client","exp":1893456000}`), "")
	f.Add([]byte(`{}`), "")
	f.Add([]byte(`invalid`), "")
	f.Fuzz(func(t *testing.T, payload []byte, nonce string) {
		if len(payload) > 8192 || len(nonce) > 256 {
			t.Skip()
		}
		claims, err := p.parseClaims(payload, nonce)
		if err != nil {
			return
		}
		if claims == nil || claims.Subject == "" {
			t.Fatalf("成功解析应含 sub: %+v", claims)
		}
		found := false
		for _, aud := range claims.Audience {
			if aud == p.cfg.ClientID {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("成功解析的 aud 应包含 ClientID: %+v", claims.Audience)
		}
	})
}
