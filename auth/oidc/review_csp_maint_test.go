package oidc_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/auth/oidc"
)

// SEC-01：TokenEndpoint 307 跨源重定向不得把 client_secret/code_verifier 发送给第三方 origin。
func TestReviewCSPOIDCExchangeDoesNotFollowRedirectWithCredentials(t *testing.T) {
	const secret = "super-confidential-client-secret-0123456789"
	const verifier = "pkce-code-verifier-abcdef0123456789abcdef"
	leaked := make(chan string, 1)
	dst := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		leaked <- string(b)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"a","token_type":"Bearer","id_token":"x.y.z"}`))
	}))
	defer dst.Close()
	var src *httptest.Server
	src = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/.well-known/openid-configuration"):
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"issuer":%q,"authorization_endpoint":%q,"token_endpoint":%q,"jwks_uri":%q}`,
				src.URL, src.URL+"/auth", src.URL+"/token", src.URL+"/jwks")
		case r.URL.Path == "/token":
			w.Header().Set("Location", dst.URL+"/token")
			w.WriteHeader(http.StatusTemporaryRedirect)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer src.Close()
	p, err := oidc.New(context.Background(), oidc.Config{
		IssuerURL: src.URL, ClientID: "my-client", ClientSecret: secret,
		RedirectURL: "https://app.example.com/callback", AllowInsecureHTTP: true,
		HTTPClient: src.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Exchange(context.Background(), "auth-code", verifier); err == nil {
		t.Fatal("307 重定向的令牌端点响应不得被当作成功")
	}
	select {
	case body := <-leaked:
		t.Fatalf("跨源 307 重定向泄露凭据给第三方 origin: %s", body)
	case <-time.After(time.Second):
	}
}
