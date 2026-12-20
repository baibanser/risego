package auth_test

import (
	"strings"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/auth"
)

// FuzzTokenParse 确保 JWT 解析对任意字节串不 panic（错误模型返回 error）。
func FuzzTokenParse(f *testing.F) {
	iss, err := auth.NewHS256([]byte(strings.Repeat("k", 32)), "api")
	if err != nil {
		f.Fatal(err)
	}
	tok, err := iss.Issue("42", time.Hour)
	if err != nil {
		f.Fatal(err)
	}
	f.Add(tok)
	f.Add("")
	f.Add("a.b.c")
	f.Add("eyJhbGciOiJub25lIn0.e30.")
	f.Fuzz(func(t *testing.T, raw string) {
		if len(raw) > 8192 {
			t.Skip()
		}
		_, _ = iss.Parse(raw)
	})
}

// FuzzClaimsJSON 确保任意 Claims JSON 解析/序列化不 panic。
func FuzzClaimsJSON(f *testing.F) {
	f.Add([]byte(`{"sub":"1","exp":1893456000,"iat":1700000000,"aud":["a","b"],"extra":{"x":1}}`))
	f.Add([]byte(`{}`))
	f.Add([]byte(`invalid`))
	f.Fuzz(func(t *testing.T, raw []byte) {
		if len(raw) > 8192 {
			t.Skip()
		}
		var c auth.Claims
		if err := c.UnmarshalJSON(raw); err != nil {
			return
		}
		_, _ = c.MarshalJSON()
	})
}
