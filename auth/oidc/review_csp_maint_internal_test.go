package oidc

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"net/http"
	"net/url"
	"testing"
)

// SEC-01：重定向策略拒绝跨源跃迁（即使仍为 HTTPS）。
func TestReviewCSPRedirectPolicyRejectsCrossOrigin(t *testing.T) {
	policy := safeRedirectPolicy(false)
	req := func(raw string) *http.Request {
		u, _ := url.Parse(raw)
		return &http.Request{URL: u}
	}
	via := []*http.Request{req("https://idp.example.com/token")}
	if err := policy(req("https://evil.example.com/token"), via); err == nil {
		t.Fatal("跨主机重定向应拒绝")
	}
	if err := policy(req("https://idp.example.com:8443/token"), via); err == nil {
		t.Fatal("跨端口重定向应拒绝")
	}
	if err := policy(req("https://idp.example.com:443/next"), via); err != nil {
		t.Fatalf("默认端口等价同源应允许: %v", err)
	}
	if sameOriginURL(req("http://a.example/x").URL, req("https://a.example/x").URL) {
		t.Fatal("scheme 不同不算同源")
	}
}

// SEC P3：ES* 算法必须匹配对应曲线（ES256=P-256 / ES384=P-384 / ES512=P-521）。
func TestReviewCSPVerifySignatureCurveMatch(t *testing.T) {
	k384, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if err := verifySignature("ES256", &k384.PublicKey, []byte("x"), make([]byte, 64)); err == nil {
		t.Fatal("ES256 使用 P-384 公钥应拒绝")
	}
	k256, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if err := verifySignature("ES512", &k256.PublicKey, []byte("x"), make([]byte, 64)); err == nil {
		t.Fatal("ES512 使用 P-256 公钥应拒绝")
	}
}

// SEC P3：matchKey 单密钥兜底分支同样应用 Use/Alg 过滤。
func TestReviewCSPMatchKeyFallbackFilters(t *testing.T) {
	if _, ok := matchKey([]jwk{{Kty: "RSA", Kid: "k1", Use: "enc", Alg: "RS256"}}, "", "RS256"); ok {
		t.Fatal("Use=enc 的密钥不得参与签名校验")
	}
	if _, ok := matchKey([]jwk{{Kty: "RSA", Kid: "k1", Use: "sig", Alg: "RS512"}}, "", "RS256"); ok {
		t.Fatal("Alg 不匹配的密钥不得参与签名校验")
	}
}
