package upload

import (
	"strings"
	"testing"
)

// FuzzValidate 确保任意扩展名/Content-Type/白名单组合的校验不 panic，
// 且未配置白名单时危险扩展名始终被拒绝。
func FuzzValidate(f *testing.F) {
	f.Add(".png", "image/png", "")
	f.Add(".html", "text/html", "")
	f.Add(".txt", "text/plain", ".txt,.pdf")
	f.Add(".php", "application/x-httpd-php", ".php")
	f.Fuzz(func(t *testing.T, ext, ctype, allow string) {
		if len(ext) > 64 || len(ctype) > 256 || len(allow) > 1024 {
			t.Skip()
		}
		var allowed []string
		if allow != "" {
			allowed = strings.Split(allow, ",")
		}
		err := Validate(ext, ctype, allowed)
		if len(allowed) == 0 && dangerousExt[strings.ToLower(ext)] && err == nil {
			t.Fatalf("危险扩展名 %q 不应跳过校验", ext)
		}
		_ = SniffAllowed(ctype, ext)
	})
}
